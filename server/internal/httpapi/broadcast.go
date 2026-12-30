package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"p2pcalls/server/internal/turnserver"
	"strings"
	"time"

	"github.com/pion/webrtc/v4"

	"p2pcalls/server/internal/admin"
	"p2pcalls/server/internal/broadcast"
)

func (s *Server) registerBroadcast(mux *http.ServeMux) {
	config := func() ([]webrtc.ICEServer, error) {
		if s.cfg.TURNLocalHost == "" {
			return nil, nil
		}
		servers, err := s.buildICEServers(turnserver.ServerMediaLabel)
		for _, server := range servers {
			if server.Username != "" {
				return []webrtc.ICEServer{{
					URLs:     []string{"turn:" + s.cfg.TURNLocalHost},
					Username: server.Username, Credential: server.Credential,
				}}, nil
			}
		}
		return nil, err
	}
	s.obs = broadcast.New(s.hub.BroadcastRole, config, s.hub.BroadcastLimit, s.cfg.CookieSecure)
	s.registerConferenceMedia(mux, config)
	mux.HandleFunc("GET /api/conferences/{room}/broadcast", s.requireAuth(s.broadcastStatus))
	mux.HandleFunc("POST /api/conferences/{room}/broadcast/key", s.requireAuth(s.issueBroadcastKey))
	mux.HandleFunc("DELETE /api/conferences/{room}/broadcast", s.requireAuth(s.stopBroadcast))
	mux.HandleFunc("POST /api/conferences/{room}/broadcast/watch", s.requireAuth(s.watchBroadcast))
	mux.HandleFunc("DELETE /api/conferences/{room}/broadcast/watch/{id}", s.requireAuth(s.stopWatching))
	mux.HandleFunc("OPTIONS /whip/{room}", whipOptions)
	mux.HandleFunc("POST /whip/{room}", s.whipPublish)
	mux.HandleFunc("PATCH /whip/{room}/{id}", s.whipTrickle)
	mux.HandleFunc("DELETE /whip/{room}/{id}", s.whipStop)
}

func (s *Server) broadcastStatus(w http.ResponseWriter, r *http.Request) {
	code, username := r.PathValue("room"), userFromContext(r).Username
	if present, _ := s.hub.BroadcastRole(code, username, sessionBinding(r)); !present {
		writeError(w, http.StatusForbidden, "Войдите в конференцию")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	status := s.obs.Status(code, username, sessionBinding(r))
	// The egress cap decides which quality profiles are offerable; publish it
	// so the UI can grey out profiles the server cannot sustain.
	status.EgressMbps = admin.BroadcastEgressMbps(s.auth.GetAppSetting)
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) issueBroadcastKey(w http.ResponseWriter, r *http.Request) {
	code, username := r.PathValue("room"), userFromContext(r).Username
	if _, host := s.hub.BroadcastRole(code, username, sessionBinding(r)); !host {
		writeError(w, http.StatusForbidden, "У вас нет разрешения запускать трансляцию")
		return
	}
	key, err := s.obs.Key(code, username, sessionBinding(r))
	if err != nil {
		writeBroadcastError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]string{"key": key, "path": "/whip/" + code})
}

func (s *Server) stopBroadcast(w http.ResponseWriter, r *http.Request) {
	code, username := r.PathValue("room"), userFromContext(r).Username
	if _, host := s.hub.BroadcastRole(code, username, sessionBinding(r)); !host {
		writeError(w, http.StatusForbidden, "У вас нет разрешения управлять трансляцией")
		return
	}
	s.obs.Stop(code, username, sessionBinding(r))
	w.WriteHeader(http.StatusNoContent)
}

func acceptPayload(w http.ResponseWriter, r *http.Request, wanted string) (string, bool) {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != wanted {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return "", false
	}
	controller := http.NewResponseController(w)
	if err := controller.SetReadDeadline(time.Now().Add(10 * time.Second)); err == nil {
		defer controller.SetReadDeadline(time.Time{})
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		return "", false
	}
	return string(data), true
}

func (s *Server) watchBroadcast(w http.ResponseWriter, r *http.Request) {
	code, username := r.PathValue("room"), userFromContext(r).Username
	if present, _ := s.hub.BroadcastRole(code, username, sessionBinding(r)); !present {
		writeError(w, http.StatusForbidden, "Войдите в конференцию")
		return
	}
	offer, ok := acceptPayload(w, r, "application/sdp")
	if !ok {
		return
	}
	id, answer, err := s.obs.Watch(r.Context(), code, username, sessionBinding(r), r.URL.Query().Get("publication"), offer)
	if err != nil {
		writeBroadcastError(w, err)
		return
	}
	writeSDP(w, "/api/conferences/"+code+"/broadcast/watch/"+id, answer, "")
}

func (s *Server) stopWatching(w http.ResponseWriter, r *http.Request) {
	s.obs.StopWatching(r.PathValue("room"), sessionBinding(r), r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func whipOptions(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Allow", "OPTIONS, POST")
	w.Header().Set("Accept-Post", "application/sdp")
	w.WriteHeader(http.StatusNoContent)
}

func whipToken(r *http.Request) string {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return token
}

func (s *Server) whipPublish(w http.ResponseWriter, r *http.Request) {
	code, token := r.PathValue("room"), whipToken(r)
	if !s.obs.HasPublishKey(code, token) {
		writeBroadcastError(w, broadcast.ErrToken)
		return
	}
	offer, ok := acceptPayload(w, r, "application/sdp")
	if !ok {
		return
	}
	started := time.Now()
	id, answer, err := s.obs.Publish(r.Context(), code, token, offer)
	duration := time.Since(started)
	if err != nil {
		reason := "negotiation"
		switch {
		case errors.Is(err, context.Canceled):
			reason = "client_disconnected"
		case errors.Is(err, broadcast.ErrICECandidates):
			reason = "no_ice_candidates"
		case errors.Is(err, broadcast.ErrToken):
			reason = "invalid_key"
		case errors.Is(err, broadcast.ErrBusy):
			reason = "already_publishing"
		case errors.Is(err, broadcast.ErrStreamLimit):
			reason = "broadcast_limit"
		case errors.Is(err, broadcast.ErrUnavailable):
			reason = "conference_unavailable"
		}
		slog.Warn("WHIP publication rejected", "reason", reason, "elapsed", duration)
		writeBroadcastError(w, err)
		return
	}
	relay := false
	for line := range strings.SplitSeq(answer, "\n") {
		if strings.HasPrefix(line, "a=candidate:") && strings.Contains(line, " typ relay") {
			relay = true
			break
		}
	}
	slog.Info("WHIP answer ready", "elapsed", duration, "relay", relay)
	w.Header().Set("Accept-Patch", "application/trickle-ice-sdpfrag")
	writeSDP(w, "/whip/"+code+"/"+id, answer, id)
}

func writeSDP(w http.ResponseWriter, location, answer, id string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/sdp")
	w.Header().Set("Location", location)
	if id != "" {
		w.Header().Set("ETag", `"`+id+`"`)
	}
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, answer)
}

func (s *Server) whipTrickle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	peer, ok := s.obs.Publisher(r.PathValue("room"), whipToken(r), id)
	if !ok {
		writeBroadcastError(w, broadcast.ErrToken)
		return
	}
	match := r.Header.Get("If-Match")
	if match == "*" {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	if match != `"`+id+`"` {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	body, ok := acceptPayload(w, r, "application/trickle-ice-sdpfrag")
	if !ok {
		return
	}
	var mediaID *string
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimSpace(line)
		if mid, found := strings.CutPrefix(line, "a=mid:"); found {
			mediaID = &mid
		}
		if candidate, found := strings.CutPrefix(line, "a=candidate:"); found {
			if err := peer.AddICECandidate(webrtc.ICECandidateInit{Candidate: "candidate:" + candidate, SDPMid: mediaID}); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) whipStop(w http.ResponseWriter, r *http.Request) {
	code, id := r.PathValue("room"), r.PathValue("id")
	if _, ok := s.obs.Publisher(code, whipToken(r), id); !ok {
		writeBroadcastError(w, broadcast.ErrToken)
		return
	}
	s.obs.StopSession(code, id)
	w.WriteHeader(http.StatusNoContent)
}

func writeBroadcastError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, broadcast.ErrToken):
		w.Header().Set("WWW-Authenticate", `Bearer realm="WHIP"`)
		writeError(w, http.StatusUnauthorized, "Ключ трансляции недействителен или истёк")
	case errors.Is(err, broadcast.ErrBusy):
		writeError(w, http.StatusConflict, "Трансляция уже идёт")
	case errors.Is(err, broadcast.ErrUnavailable):
		writeError(w, http.StatusNotFound, "Трансляция недоступна")
	case errors.Is(err, broadcast.ErrICECandidates):
		writeError(w, http.StatusGatewayTimeout, "Сервер не получил адрес для медиасоединения")
	case errors.Is(err, broadcast.ErrStreamLimit):
		writeError(w, http.StatusConflict, "Достигнут лимит одновременных трансляций")
	case errors.Is(err, broadcast.ErrCapacity):
		writeError(w, http.StatusServiceUnavailable, "Достигнут лимит зрителей")
	default:
		writeError(w, http.StatusBadRequest, "Не удалось согласовать медиасоединение")
	}
}

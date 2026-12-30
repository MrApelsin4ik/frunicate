package httpapi

import (
	"errors"
	"net/http"

	"p2pcalls/server/internal/broadcast"
	"p2pcalls/server/internal/conference"
)

func (s *Server) registerConferenceMedia(mux *http.ServeMux, config broadcast.Config) {
	s.conferenceMedia = broadcast.NewConferenceMedia(
		func(room, participant string) (bool, string) {
			session, _, _, _ := s.hub.MediaPolicy(room, participant)
			return session != "", session
		},
		func(source broadcast.MediaSource) bool {
			session, rights, limited, suppressVideo := s.hub.MediaPolicy(source.Room, source.Participant)
			if session == "" {
				return false
			}
			switch source.Role {
			case "audio":
				return limited && rights&conference.Microphone != 0
			case "camera":
				return limited && rights&conference.Camera != 0 && (!suppressVideo || !s.obs.Active(source.Room))
			case "screen":
				return rights&conference.Screen != 0 && (!suppressVideo || !s.obs.Active(source.Room))
			default:
				return false
			}
		}, config, s.cfg.CookieSecure,
	)
	mux.HandleFunc("GET /api/conferences/{room}/media/{participant}", s.requireAuth(s.conferenceMediaStatus))
	mux.HandleFunc("POST /api/conferences/{room}/media/{participant}/{role}", s.requireAuth(s.publishConferenceMedia))
	mux.HandleFunc("DELETE /api/conferences/{room}/media/{participant}/{role}/{session}", s.requireAuth(s.stopConferenceMedia))
	mux.HandleFunc("POST /api/conferences/{room}/media/{participant}/watch/{source}/{role}/{session}", s.requireAuth(s.watchConferenceMedia))
	mux.HandleFunc("DELETE /api/conferences/{room}/media/watch/{watcher}", s.requireAuth(s.stopConferenceMediaWatch))
}

func (s *Server) allowConferenceMedia(w http.ResponseWriter, r *http.Request) bool {
	session, _, _, _ := s.hub.MediaPolicy(r.PathValue("room"), r.PathValue("participant"))
	if session == "" || session != sessionBinding(r) {
		writeError(w, http.StatusForbidden, "Войдите в конференцию")
		return false
	}
	return true
}

func (s *Server) conferenceMediaStatus(w http.ResponseWriter, r *http.Request) {
	if !s.allowConferenceMedia(w, r) {
		return
	}
	room, participant := r.PathValue("room"), r.PathValue("participant")
	_, _, _, suppressVideo := s.hub.MediaPolicy(room, participant)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"feeds":           s.conferenceMedia.Status(room),
		"videoSuppressed": suppressVideo && s.obs.Active(room),
	})
}

func publicationFromRequest(r *http.Request) broadcast.MediaSource {
	return broadcast.MediaSource{Room: r.PathValue("room"), Participant: r.PathValue("participant"), Role: r.PathValue("role")}
}

func (s *Server) publishConferenceMedia(w http.ResponseWriter, r *http.Request) {
	if !s.allowConferenceMedia(w, r) {
		return
	}
	offer, ok := acceptPayload(w, r, "application/sdp")
	if !ok {
		return
	}
	source := publicationFromRequest(r)
	id, answer, err := s.conferenceMedia.Publish(r.Context(), source, offer)
	if err != nil {
		if errors.Is(err, broadcast.ErrUnavailable) {
			writeError(w, http.StatusForbidden, "Источник недоступен")
		} else {
			writeBroadcastError(w, err)
		}
		return
	}
	writeSDP(w, "/api/conferences/"+source.Room+"/media/"+source.Participant+"/"+source.Role+"/"+id, answer, "")
}

func (s *Server) stopConferenceMedia(w http.ResponseWriter, r *http.Request) {
	if !s.allowConferenceMedia(w, r) {
		return
	}
	s.conferenceMedia.Stop(publicationFromRequest(r), r.PathValue("session"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) watchConferenceMedia(w http.ResponseWriter, r *http.Request) {
	if !s.allowConferenceMedia(w, r) {
		return
	}
	offer, ok := acceptPayload(w, r, "application/sdp")
	if !ok {
		return
	}
	source := broadcast.MediaSource{Room: r.PathValue("room"), Participant: r.PathValue("source"), Role: r.PathValue("role")}
	id, answer, err := s.conferenceMedia.Watch(r.Context(), source, r.PathValue("session"), r.PathValue("participant"), offer)
	if err != nil {
		writeBroadcastError(w, err)
		return
	}
	writeSDP(w, "/api/conferences/"+source.Room+"/media/watch/"+id, answer, "")
}

func (s *Server) stopConferenceMediaWatch(w http.ResponseWriter, r *http.Request) {
	s.conferenceMedia.StopWatching(r.PathValue("room"), sessionBinding(r), r.PathValue("watcher"))
	w.WriteHeader(http.StatusNoContent)
}

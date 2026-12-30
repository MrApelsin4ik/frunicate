package conference

import (
	"database/sql"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"p2pcalls/server/internal/httpjson"
	"p2pcalls/server/internal/storagequota"
)

type Identity func(*http.Request) (userID int64, username string)
type RoomScope func(room, username, session string, use func(RecordingScope) error) error

func (s *Service) Register(mux *http.ServeMux, auth func(http.HandlerFunc) http.HandlerFunc, self Identity, inRoom RoomScope, secureCookie bool, sessionBinding func(*http.Request) string) {
	private := func(route string, h func(http.ResponseWriter, *http.Request, int64, string)) {
		mux.HandleFunc(route, auth(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			id, name := self(r)
			h(w, r, id, name)
		}))
	}
	public := func(route string, h http.HandlerFunc) {
		mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			h(w, r)
		})
	}
	// Android 0.1.6 treats a non-200 response as an unavailable catalogue
	// and continues downloading chat attachments.
	private("GET /api/android-conference-media", func(w http.ResponseWriter, _ *http.Request, _ int64, _ string) {
		w.WriteHeader(http.StatusGone)
	})
	private("GET /api/conference-history", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		result, err := s.History(id)
		reply(w, result, err)
	})
	private("PUT /api/conference-history/{room}/name", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		var req struct {
			Name   string
			Common bool
		}
		if !decode(w, r, &req) {
			return
		}
		reply(w, nil, s.Rename(r.PathValue("room"), id, req.Name, req.Common))
	})
	private("POST /api/conference-history/{room}/invite", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		var req struct {
			Password string
			Lifetime int64
		}
		if !decode(w, r, &req) {
			return
		}
		link, err := s.Invite(r.PathValue("room"), id, req.Password, req.Lifetime)
		reply(w, link, err)
	})
	private("POST /api/conference-invites/open", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		var req struct {
			Token    string
			Password *string
		}
		if !decode(w, r, &req) {
			return
		}
		admission, err := s.OpenInvite(req.Token, req.Password, id)
		reply(w, admission, err)
	})
	private("GET /api/conferences/{room}/recording", func(w http.ResponseWriter, r *http.Request, id int64, username string) {
		room := r.PathValue("room")
		creator := sessionBinding(r)
		var result recordingStatus
		err := inRoom(room, username, creator, func(scope RecordingScope) error {
			scope.CreatorSession = creator
			var err error
			result, err = s.status(room, id, scope)
			return err
		})
		reply(w, result, err)
	})
	private("POST /api/conferences/{room}/recording/import", func(w http.ResponseWriter, r *http.Request, id int64, username string) {
		room := r.PathValue("room")
		var req struct {
			Title           string `json:"title"`
			SourceStartedAt int64  `json:"sourceStartedAt"`
		}
		if !decode(w, r, &req) {
			return
		}
		creator := sessionBinding(r)
		var result Recording
		// Membership is required (the room must exist and the caller must have
		// attended), but the policy check for local recording happens on the
		// device at capture time -- by import time the room may already be over.
		err := inRoom(room, username, creator, func(scope RecordingScope) error {
			scope.CreatorSession = creator
			var err error
			result, err = s.ImportLocal(room, id, creator, req.Title, req.SourceStartedAt)
			return err
		})
		reply(w, result, err)
	})
	private("POST /api/conferences/{room}/recording", func(w http.ResponseWriter, r *http.Request, id int64, username string) {
		room := r.PathValue("room")
		creator := sessionBinding(r)
		var result Recording
		err := inRoom(room, username, creator, func(scope RecordingScope) error {
			if scope.Rights&StartRecording == 0 {
				return errForbidden
			}
			scope.CreatorSession = creator
			var err error
			result, err = s.Start(room, id, scope)
			return err
		})
		reply(w, result, err)
	})
	private("POST /api/conferences/{room}/recording/stop", func(w http.ResponseWriter, r *http.Request, _ int64, username string) {
		room := r.PathValue("room")
		err := inRoom(room, username, sessionBinding(r), func(scope RecordingScope) error {
			if scope.Rights&StopRecording == 0 {
				return errForbidden
			}
			return s.requestStop(room, scope.Session)
		})
		reply(w, nil, err)
	})
	private("PUT /api/conference-recordings/{recording}/tracks/{track}", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		query := r.URL.Query()
		offset, err := strconv.ParseInt(query.Get("offsetMs"), 10, 64)
		duration, durationErr := strconv.ParseInt(query.Get("durationMs"), 10, 64)
		seq, seqErr := strconv.ParseInt(query.Get("seq"), 10, 64)
		contentType, _, mimeErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || durationErr != nil || seqErr != nil || mimeErr != nil || r.ContentLength > MaxChunkSize {
			fail(w, errInvalid)
			return
		}
		t := Track{ID: r.PathValue("track"), Username: query.Get("username"), Kind: query.Get("kind"), OffsetMS: offset, DurationMS: duration, MIME: contentType}
		reply(w, nil, s.Upload(r.PathValue("recording"), id, sessionBinding(r), t, seq, r.Body, r.ContentLength))
	})
	private("POST /api/conference-recordings/{recording}/finish", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		var req struct{ DurationMS int64 }
		if !decode(w, r, &req) {
			return
		}
		reply(w, nil, s.Finish(r.PathValue("recording"), id, sessionBinding(r), req.DurationMS))
	})
	private("POST /api/conference-recordings/{recording}/heartbeat", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		reply(w, nil, s.Heartbeat(r.PathValue("recording"), id, sessionBinding(r)))
	})
	private("DELETE /api/conference-recordings/{recording}", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		reply(w, nil, s.Cancel(r.PathValue("recording"), id, sessionBinding(r)))
	})
	private("DELETE /api/conference-recordings/{recording}/saved", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		reply(w, nil, s.DeleteSaved(r.PathValue("recording"), id))
	})
	private("GET /api/conference-recordings/{recording}", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		s.sendRecording(w, r.PathValue("recording"), id, "")
	})
	private("GET /api/conference-recordings/{recording}/tracks/{track}", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		s.sendTrack(w, r, r.PathValue("recording"), id)
	})
	// Server-side mix: one request produces a single downloadable file without
	// replaying the recording in real time. Cached per layout+voices+chat.
	private("GET /api/conference-recordings/{recording}/mix", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		query := r.URL.Query()
		req := MixRequest{Layout: Layout(query.Get("layout"))}
		if voices := query.Get("voices"); voices != "" {
			for _, name := range strings.Split(voices, ",") {
				if name = strings.TrimSpace(name); name != "" {
					req.Voices = append(req.Voices, name)
				}
			}
		}
		s.sendMix(w, r, id, req)
	})
	// POST variant: the chat transcript can be long, so it travels in the body
	// rather than a query string, and it is already decrypted on the client.
	private("POST /api/conference-recordings/{recording}/mix", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		req, ok := decodeMixRequest(w, r)
		if !ok {
			return
		}
		s.serveMix(w, r, r.PathValue("recording"), id, req)
	})
	private("POST /api/conference-recordings/{recording}/links", func(w http.ResponseWriter, r *http.Request, id int64, _ string) {
		var req struct {
			Password string
			Lifetime int64
		}
		if !decode(w, r, &req) {
			return
		}
		result, err := s.Share(r.PathValue("recording"), id, req.Password, req.Lifetime)
		reply(w, result, err)
	})
	public("POST /api/public/recordings/open", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Token    string
			Password *string
		}
		if !decode(w, r, &req) {
			return
		}
		password := ""
		if req.Password != nil {
			password = *req.Password
		} else if _, err := s.Resolve(req.Token, ""); err != nil {
			fail(w, err)
			return
		}
		id, grant, expiresAt, err := s.PublicGrant(req.Token, password)
		if err != nil {
			fail(w, err)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: "frunicate_recording", Value: grant, Path: "/api/public/recording-media/" + id + "/",
			Expires: time.Unix(expiresAt, 0), HttpOnly: true, Secure: secureCookie, SameSite: http.SameSiteStrictMode,
		})
		s.sendRecording(w, id, 0, "")
	})
	public("GET /api/public/recording-media/{id}/tracks/{track}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := publicGrantID(w, r, s)
		if !ok {
			return
		}
		s.sendTrack(w, r, id, 0)
	})
	// The shared-link viewer offers the same download as the owner's; without
	// this route its "download" button would only ever get a 401.
	public("POST /api/public/recording-media/{id}/mix", func(w http.ResponseWriter, r *http.Request) {
		id, ok := publicGrantID(w, r, s)
		if !ok {
			return
		}
		req, ok := decodeMixRequest(w, r)
		if !ok {
			return
		}
		s.serveMix(w, r, id, 0, req)
	})
	public("GET /api/public/recordings/{token}", func(w http.ResponseWriter, r *http.Request) {
		id, err := s.Resolve(r.PathValue("token"), "")
		if err != nil {
			fail(w, err)
			return
		}
		s.sendRecording(w, id, 0, "")
	})
	public("POST /api/public/recordings/{token}", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Password string }
		if !decode(w, r, &req) {
			return
		}
		id, access, err := s.Unlock(r.PathValue("token"), req.Password)
		if err != nil {
			fail(w, err)
			return
		}
		s.sendRecording(w, id, 0, access)
	})
	public("GET /api/public/recordings/{token}/tracks/{track}", func(w http.ResponseWriter, r *http.Request) {
		id, err := s.Resolve(r.PathValue("token"), r.URL.Query().Get("access"))
		if err != nil {
			fail(w, err)
			return
		}
		s.sendTrack(w, r, id, 0)
	})
}

func decode(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := httpjson.Decode(r, out); err != nil {
		fail(w, errInvalid)
		return false
	}
	return true
}

func (s *Service) sendMix(w http.ResponseWriter, r *http.Request, userID int64, req MixRequest) {
	s.serveMix(w, r, r.PathValue("recording"), userID, req)
}

// decodeMixRequest reads the POST /mix body shared by the private and the
// public route.
func decodeMixRequest(w http.ResponseWriter, r *http.Request) (MixRequest, bool) {
	var req struct {
		Layout Layout           `json:"layout"`
		Voices []string         `json:"voices"`
		Chat   []MixChatMessage `json:"chat"`
	}
	if !decode(w, r, &req) {
		return MixRequest{}, false
	}
	return MixRequest{Layout: req.Layout, Voices: req.Voices, Chat: req.Chat}, true
}

// publicGrantID authorises a request that carries the share-link cookie and
// checks that the grant is for the recording the path names.
func publicGrantID(w http.ResponseWriter, r *http.Request, s *Service) (string, bool) {
	cookie, err := r.Cookie("frunicate_recording")
	if err != nil {
		fail(w, errForbidden)
		return "", false
	}
	id, err := s.ResolvePublicGrant(cookie.Value)
	if err != nil {
		fail(w, err)
		return "", false
	}
	if id != r.PathValue("id") {
		fail(w, errForbidden)
		return "", false
	}
	return id, true
}

func (s *Service) serveMix(w http.ResponseWriter, r *http.Request, recordingID string, userID int64, req MixRequest) {
	path, err := s.Mix(r.Context(), recordingID, userID, req)
	if err != nil {
		fail(w, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `attachment; filename="recording-`+recordingID+`.mp4"`)
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func (s *Service) sendRecording(w http.ResponseWriter, id string, userID int64, access string) {
	recording, name, err := s.Recording(id, userID)
	reply(w, struct {
		Recording
		Name   string `json:"name"`
		Access string `json:"access,omitempty"`
	}{recording, name, access}, err)
}

func (s *Service) sendTrack(w http.ResponseWriter, r *http.Request, id string, userID int64) {
	f, contentType, err := s.OpenTrack(id, r.PathValue("track"), userID)
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func reply(w http.ResponseWriter, data any, err error) {
	if err != nil {
		fail(w, err)
		return
	}
	if data == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	httpjson.Write(w, http.StatusOK, data)
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, os.ErrNotExist):
		httpjson.WriteError(w, http.StatusNotFound, "Конференция или запись недоступна")
	case errors.Is(err, errForbidden):
		httpjson.WriteError(w, http.StatusForbidden, "Доступ закрыт")
	case errors.Is(err, errTooManyAttempts):
		w.Header().Set("Retry-After", "10")
		httpjson.WriteError(w, http.StatusTooManyRequests, "Слишком много попыток. Повторите через несколько секунд")
	case errors.Is(err, errInvalid):
		httpjson.WriteError(w, http.StatusBadRequest, "Проверьте данные")
	case errors.Is(err, errInvalidLayout):
		httpjson.WriteError(w, http.StatusBadRequest, "Неизвестный вид записи")
	case errors.Is(err, errRecordingLimit):
		httpjson.WriteError(w, http.StatusRequestEntityTooLarge, "Достигнут лимит объёма записи конференции")
	case errors.Is(err, storagequota.ErrExceeded):
		httpjson.WriteError(w, http.StatusRequestEntityTooLarge, storagequota.ErrExceeded.Error())
	case errors.Is(err, errConflict):
		httpjson.WriteError(w, http.StatusConflict, "Не удалось начать запись. Проверьте, не запущена ли она в другой вкладке")
	default:
		slog.Error("conference archive", "error", err)
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить или открыть данные конференции")
	}
}

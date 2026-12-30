package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"p2pcalls/server/internal/conference"
	"p2pcalls/server/internal/httpjson"
	"p2pcalls/server/internal/signaling"
)

func (s *Server) registerConferencePolicy(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/conferences/{room}/settings", s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		view, err := s.hub.Policy(r.PathValue("room"), userFromContext(r).ID)
		writeConferencePolicy(w, view, err)
	}))
	mux.HandleFunc("PUT /api/conferences/{room}/settings/name", s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Title *string `json:"title"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := httpjson.Decode(r, &req); err != nil || req.Title == nil {
			writeConferencePolicy(w, signaling.PolicyView{}, signaling.ErrInvalidSettings)
			return
		}
		room, user := r.PathValue("room"), userFromContext(r)
		view, err := s.hub.SetTitle(r.Context(), room, user.ID, user.Username, sessionBinding(r), *req.Title)
		writeConferencePolicy(w, view, err)
		if err == nil {
			s.notifyConferenceTitle(r.Context(), room)
		}
	}))
	mux.HandleFunc("PUT /api/conferences/{room}/settings", s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var settings conference.Settings
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := httpjson.Decode(r, &settings); err != nil {
			writeConferencePolicy(w, signaling.PolicyView{}, signaling.ErrInvalidSettings)
			return
		}
		view, err := s.hub.SetPolicy(r.Context(), r.PathValue("room"), userFromContext(r).ID, settings)
		if err == nil {
			s.obs.Reconcile(r.PathValue("room"))
			s.conferenceMedia.Reconcile(r.PathValue("room"))
		}
		writeConferencePolicy(w, view, err)
	}))
	mux.HandleFunc("PUT /api/conferences/{room}/settings/participants/{username}", s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Rights *conference.Permissions `json:"rights"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := httpjson.Decode(r, &req); err != nil {
			writeConferencePolicy(w, signaling.PolicyView{}, signaling.ErrInvalidSettings)
			return
		}
		view, err := s.hub.SetParticipantRights(r.Context(), r.PathValue("room"), userFromContext(r).ID, r.PathValue("username"), req.Rights)
		if err == nil {
			s.obs.Reconcile(r.PathValue("room"))
			s.conferenceMedia.Reconcile(r.PathValue("room"))
		}
		writeConferencePolicy(w, view, err)
	}))
}

func (s *Server) notifyConferenceTitle(ctx context.Context, room string) {
	roomChat, err := s.chat.ConferenceChat(room)
	if err != nil || roomChat == nil {
		return
	}
	members, err := s.chat.ListMembers(roomChat.ID)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	event := map[string]any{"type": "chat-renamed", "chatId": roomChat.ID, "title": roomChat.Title}
	for _, member := range members {
		if ctx.Err() != nil {
			return
		}
		if user, err := s.auth.GetUserByID(member.UserID); err == nil && user != nil {
			s.chatPresence.PushContext(ctx, user.Username, event)
		}
	}
}

func writeConferencePolicy(w http.ResponseWriter, view signaling.PolicyView, err error) {
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, view)
	case errors.Is(err, signaling.ErrNoConference), errors.Is(err, signaling.ErrNoPermission):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, signaling.ErrInvalidSettings):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, signaling.ErrNoParticipant):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "Не удалось изменить настройки конференции")
	}
}

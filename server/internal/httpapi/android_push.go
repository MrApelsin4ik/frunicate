package httpapi

import (
	"errors"
	"net/http"

	"p2pcalls/server/internal/androidpush"
)

func (s *Server) handleAndroidPush(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.AndroidPush == nil {
		writeError(w, http.StatusServiceUnavailable, "Android push is not configured")
		return
	}
	session := currentSessionID(r)
	if r.Method == http.MethodDelete {
		if err := s.cfg.AndroidPush.Remove(r.Context(), session); err != nil {
			writeError(w, http.StatusInternalServerError, "could not update Android notifications")
			return
		}
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var req struct {
			Token string `json:"token"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid Android push token")
			return
		}
		err := s.cfg.AndroidPush.Register(r.Context(), session, req.Token)
		if errors.Is(err, androidpush.ErrToken) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not update Android notifications")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

package remote

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"p2pcalls/server/internal/httpjson"
)

// Register wires the remote-control session routes.
func (s *Service) Register(mux *http.ServeMux, auth func(http.HandlerFunc) http.HandlerFunc, self func(*http.Request) int64) {
	private := func(route string, h func(http.ResponseWriter, *http.Request, int64)) {
		mux.HandleFunc(route, auth(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			h(w, r, self(r))
		}))
	}

	private("POST /api/remote/sessions", func(w http.ResponseWriter, r *http.Request, userID int64) {
		var req struct {
			Name        string      `json:"name"`
			Permissions Permissions `json:"permissions"`
			Password    string      `json:"password"`
			TTL         int64       `json:"ttl"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := httpjson.Decode(r, &req); err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "Проверьте данные")
			return
		}
		session, err := s.Create(r.Context(), userID, req.Name, req.Permissions, req.Password,
			time.Duration(req.TTL)*time.Second)
		if err != nil {
			fail(w, err)
			return
		}
		httpjson.Write(w, http.StatusCreated, session)
	})

	private("GET /api/remote/sessions", func(w http.ResponseWriter, r *http.Request, userID int64) {
		items, err := s.List(r.Context(), userID)
		if err != nil {
			fail(w, err)
			return
		}
		httpjson.Write(w, http.StatusOK, items)
	})

	private("GET /api/remote/sessions/{id}", func(w http.ResponseWriter, r *http.Request, userID int64) {
		session, err := s.Get(r.Context(), r.PathValue("id"), userID)
		if err != nil {
			fail(w, err)
			return
		}
		httpjson.Write(w, http.StatusOK, session)
	})

	private("DELETE /api/remote/sessions/{id}", func(w http.ResponseWriter, r *http.Request, userID int64) {
		if err := s.Close(r.Context(), r.PathValue("id"), userID); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// WebRTC signalling for the two ends of a session. Neither SDP nor ICE is
	// stored: they are relayed between the peers and forgotten.
	mux.HandleFunc("GET /ws/remote/{code}", auth(func(w http.ResponseWriter, r *http.Request) {
		s.serveSignal(w, r, self(r))
	}))

	private("POST /api/remote/sessions/{id}/join", func(w http.ResponseWriter, r *http.Request, userID int64) {
		var req struct {
			Password string `json:"password"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		// An empty body is valid: sessions without a password just take the code.
		if content := r.ContentLength; content > 0 {
			if err := httpjson.Decode(r, &req); err != nil {
				httpjson.WriteError(w, http.StatusBadRequest, "Проверьте данные")
				return
			}
		}
		session, err := s.Join(r.Context(), r.PathValue("id"), userID, req.Password)
		if err != nil {
			fail(w, err)
			return
		}
		httpjson.Write(w, http.StatusOK, session)
	})
}

// serveSignal upgrades to a WebSocket and relays signalling between the host
// and the controller. The role decides which check applies: the host must own
// the session, a controller must have proven the password by joining first.
func (s *Service) serveSignal(w http.ResponseWriter, r *http.Request, userID int64) {
	id := r.PathValue("code")
	role := r.URL.Query().Get("role")
	if role != "host" && role != "controller" {
		httpjson.WriteError(w, http.StatusBadRequest, "Проверьте данные")
		return
	}
	session, err := s.load(r.Context(), id)
	if err != nil {
		fail(w, err)
		return
	}
	if role == "host" {
		if session.HostUserID != userID {
			fail(w, errForbidden)
			return
		}
	} else {
		joined, err := s.Joined(r.Context(), id, userID)
		if err != nil {
			fail(w, err)
			return
		}
		if !joined {
			fail(w, errForbidden)
			return
		}
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	s.relay.Serve(r.Context(), conn, id, role)
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errInvalid):
		httpjson.WriteError(w, http.StatusBadRequest, "Проверьте данные")
	case errors.Is(err, errPassword):
		httpjson.WriteError(w, http.StatusForbidden, "Неверный пароль сессии")
	case errors.Is(err, errForbidden), errors.Is(err, errNoControl):
		httpjson.WriteError(w, http.StatusForbidden, "Доступ закрыт")
	case errors.Is(err, errNotFound):
		httpjson.WriteError(w, http.StatusNotFound, "Сессия не найдена")
	case errors.Is(err, errExpired):
		httpjson.WriteError(w, http.StatusGone, "Сессия истекла")
	case errors.Is(err, errClosed):
		httpjson.WriteError(w, http.StatusGone, "Сессия завершена")
	case errors.Is(err, errTooManyTries):
		w.Header().Set("Retry-After", "300")
		httpjson.WriteError(w, http.StatusTooManyRequests, "Слишком много попыток. Повторите позже")
	default:
		httpjson.WriteError(w, http.StatusInternalServerError, "Внутренняя ошибка")
	}
}

// StartSweeper closes expired sessions on a timer. Sessions are short-lived, so
// a minute of granularity is enough and keeps the table small.
func (s *Service) StartSweeper() (stop func()) {
	ticker := time.NewTicker(time.Minute)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-ticker.C:
				_, _ = s.Sweep(context.Background())
			case <-done:
				ticker.Stop()
				return
			}
		}
	}()
	return func() { close(done) }
}

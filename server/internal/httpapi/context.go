package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"p2pcalls/server/internal/auth"
)

type ctxKey int

const userCtxKey ctxKey = iota

func userFromContext(r *http.Request) *auth.User {
	u, _ := r.Context().Value(userCtxKey).(*auth.User)
	return u
}

func withUser(r *http.Request, u *auth.User) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), userCtxKey, u))
}

// requireAuth resolves the session cookie and rejects the request with 401
// if it's missing or expired; on success the user is attached to the request
// context for the wrapped handler.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := s.auth.UserFromRequest(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "not authenticated")
			return
		}
		if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
			_ = s.auth.TouchSession(cookie.Value)
		}
		next(w, withUser(r, user))
	}
}

func (s *Server) requireSocketSession(next http.HandlerFunc, admin bool) http.HandlerFunc {
	watch := func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go s.watchSocketSession(ctx, cancel, r, currentSessionID(r), admin)
		next(w, r.WithContext(ctx))
	}
	if admin {
		return s.requireAdmin(watch)
	}
	return s.requireAuth(watch)
}

// A connection is authenticated again while it is open, so revocation and
// expiry apply to WebSocket traffic even if the browser keeps it connected.
func (s *Server) watchSocketSession(ctx context.Context, cancel context.CancelFunc, request *http.Request, sessionID string, admin bool) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			user, err := s.auth.UserForSession(sessionID)
			blocked, policyErr := s.androidReleases.Denied(request)
			if err != nil || (admin && !user.IsAdmin) || blocked || policyErr != nil {
				cancel()
				return
			}
		}
	}
}

// requireAdmin implies requireAuth and additionally rejects non-admin users.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if !userFromContext(r).IsAdmin {
			writeError(w, http.StatusForbidden, "admin access required")
			return
		}
		next(w, r)
	})
}

// requireBot is requireAuth's counterpart for the Bot API (H30): a bot
// authenticates with a bearer token instead of a session cookie, since it
// has no browser to hold one in. On success the bot's own account is
// attached to the request context the same way requireAuth attaches a
// human's, so handlers don't need to care which kind of caller it was.
func (s *Server) requireBot(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		bot, err := s.auth.UserForBotToken(token)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if bot == nil {
			writeError(w, http.StatusUnauthorized, "invalid bot token")
			return
		}
		next(w, withUser(r, bot))
	}
}

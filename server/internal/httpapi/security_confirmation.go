package httpapi

import (
	"errors"
	"net/http"

	"p2pcalls/server/internal/admin"
	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/mail"
)

const confirmationHeader = "X-Security-Confirmation"

func validSecurityAction(action string) bool {
	switch action {
	case "email-link", "email-unlink", "email-factor", "chat-factor", "totp-enable", "totp-disable", "passkey-add", "passkey-remove", "verification-channel":
		return true
	default:
		return false
	}
}

func writeSecurityError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "Неверный пароль или код")
	case errors.Is(err, auth.ErrSecurityRateLimited):
		writeError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, auth.ErrSecurityConfirmation):
		writeError(w, http.StatusForbidden, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "Не удалось подтвердить действие")
	}
}

func (s *Server) handleBeginSecurityConfirmation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Action   string `json:"action"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil || !validSecurityAction(req.Action) || req.Password == "" {
		writeError(w, http.StatusBadRequest, "Укажите текущий пароль")
		return
	}
	user := userFromContext(r)
	if err := s.auth.ReserveSecurityAttempt(user.ID); err != nil {
		writeSecurityError(w, err)
		return
	}
	version, err := s.auth.VerifySecurityPassword(user.ID, req.Password)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	// Read the factor settings after obtaining the password version. Later
	// changes invalidate the grant through that same version.
	user, err = s.auth.GetUserByID(user.ID)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	if user == nil {
		writeSecurityError(w, auth.ErrInvalidCredentials)
		return
	}
	method := "password"
	switch {
	case user.TOTPEnabled:
		method = "totp"
	case user.EmailVerified && (user.TwoFactorEnabled || req.Action == "email-link" || req.Action == "email-unlink"):
		method = "email"
	}
	token, code, err := s.auth.BeginSecurityConfirmation(user.ID, version, currentSessionID(r), req.Action, method)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	if method == "email" {
		cfg, err := admin.SMTPConfig(s.auth)
		if err != nil || !cfg.Configured() {
			writeError(w, http.StatusServiceUnavailable, "Почта недоступна. Обратитесь к администратору")
			return
		}
		if err := mail.Send(cfg, user.Email, "Frunicate: подтверждение изменения настроек", "Код подтверждения: "+code+"\n\nКод действителен 10 минут."); err != nil {
			writeError(w, http.StatusBadGateway, "Не удалось отправить код на привязанную почту")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": token, "method": method})
}

func (s *Server) handleVerifySecurityConfirmation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Token string `json:"token"`
		Code  string `json:"code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Введите код подтверждения")
		return
	}
	if err := s.auth.VerifySecurityCode(userFromContext(r).ID, currentSessionID(r), req.Token, req.Code); err != nil {
		writeSecurityError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) securityAction(action string, prepared, consume bool, next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s.checkSecurityAction(w, r, action, prepared, consume) {
			next(w, r)
		}
	})
}

func (s *Server) checkSecurityAction(w http.ResponseWriter, r *http.Request, action string, prepared, consume bool) bool {
	if err := s.auth.UseSecurityConfirmation(userFromContext(r).ID, currentSessionID(r), r.Header.Get(confirmationHeader), action, prepared, consume); err != nil {
		writeSecurityError(w, err)
		return false
	}
	return true
}

func (s *Server) prepareSecurityAction(w http.ResponseWriter, r *http.Request) bool {
	if err := s.auth.PrepareSecurityConfirmation(userFromContext(r).ID, r.Header.Get(confirmationHeader)); err != nil {
		writeSecurityError(w, err)
		return false
	}
	return true
}

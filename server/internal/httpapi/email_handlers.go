package httpapi

import (
	"errors"
	"net/http"

	"p2pcalls/server/internal/admin"
	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/mail"
)

const (
	purposeLinkEmail = "link_email"
)

type requestEmailLinkRequest struct {
	Email string `json:"email"`
}

// handleRequestEmailLink starts linking an email to the caller's account --
// it doesn't touch users.email yet, just mails a code to prove they control
// the address. See handleConfirmEmailLink for the second half.
func (s *Server) handleRequestEmailLink(w http.ResponseWriter, r *http.Request) {
	var req requestEmailLinkRequest
	if err := decodeJSON(r, &req); err != nil || !mail.LooksLikeEmail(req.Email) {
		writeError(w, http.StatusBadRequest, "invalid email address")
		return
	}
	cfg, err := admin.SMTPConfig(s.auth)
	if err != nil || !cfg.Configured() {
		writeError(w, http.StatusServiceUnavailable, "email is not configured on this server")
		return
	}
	if existing, err := s.auth.GetUserByEmail(req.Email); err == nil && existing != nil {
		user := userFromContext(r)
		if existing.ID != user.ID {
			writeError(w, http.StatusConflict, "this email is already linked to another account")
			return
		}
	}
	user := userFromContext(r)
	code, err := s.auth.CreateVerificationCode(user.ID, purposeLinkEmail, req.Email)
	if errors.Is(err, auth.ErrVerificationRateLimited) {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	body := "Код подтверждения для привязки почты к аккаунту Frunicate: " + code + "\n\nКод действителен 15 минут."
	if err := mail.Send(cfg, req.Email, "Frunicate: подтверждение почты", body); err != nil {
		writeError(w, http.StatusBadGateway, "could not send verification email")
		return
	}
	if s.prepareSecurityAction(w, r) {
		w.WriteHeader(http.StatusNoContent)
	}
}

type confirmEmailLinkRequest struct {
	Code string `json:"code"`
}

func (s *Server) handleConfirmEmailLink(w http.ResponseWriter, r *http.Request) {
	var req confirmEmailLinkRequest
	if err := decodeJSON(r, &req); err != nil || req.Code == "" {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user := userFromContext(r)
	ok, target, err := s.auth.ConsumeVerificationCode(user.ID, purposeLinkEmail, req.Code)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !ok || target == "" {
		writeError(w, http.StatusBadRequest, "invalid or expired code")
		return
	}
	if !s.checkSecurityAction(w, r, "email-link", true, true) {
		return
	}
	if err := s.auth.SetVerifiedEmail(user.ID, target); err != nil {
		writeError(w, http.StatusInternalServerError, "could not link email")
		return
	}
	user.Email = target
	user.EmailVerified = true
	writeJSON(w, http.StatusOK, userView(user))
}

func (s *Server) handleUnlinkEmail(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if err := s.auth.UnlinkEmail(user.ID); err != nil {
		if errors.Is(err, auth.ErrEmailUsedForTwoFactor) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "could not unlink email")
		return
	}
	user.Email = ""
	user.EmailVerified = false
	writeJSON(w, http.StatusOK, userView(user))
}

type changePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req changePasswordRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user := userFromContext(r)
	if err := s.auth.ChangePassword(user.ID, req.CurrentPassword, req.NewPassword, currentSessionID(r)); err != nil {
		writeError(w, authErrStatus(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type forgotPasswordRequest struct {
	Username string `json:"username"`
}

// handleForgotPassword always responds 204 regardless of whether the
// account exists or has a linked email -- the response can't be allowed to
// reveal that, or it becomes a username/email enumeration oracle. Whether a
// mail actually went out is an internal detail only the account's own
// inbox reveals.
func (s *Server) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req forgotPasswordRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	defer w.WriteHeader(http.StatusNoContent)

	user, err := s.auth.GetUserByUsername(req.Username)
	if err != nil || user == nil || !user.EmailVerified || user.Email == "" {
		return
	}
	cfg, err := admin.SMTPConfig(s.auth)
	if err != nil || !cfg.Configured() {
		return
	}
	code, err := s.auth.CreatePasswordReset(user.ID)
	if err != nil || code == "" {
		return
	}
	body := "Код для сброса пароля Frunicate: " + code + "\n\nКод действителен 15 минут. Если вы не запрашивали сброс пароля, проигнорируйте это письмо."
	_ = mail.Send(cfg, user.Email, "Frunicate: сброс пароля", body)
}

type resetPasswordRequest struct {
	Username    string `json:"username"`
	Code        string `json:"code"`
	NewPassword string `json:"newPassword"`
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req resetPasswordRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user, err := s.auth.GetUserByUsername(req.Username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if user == nil {
		writeError(w, http.StatusBadRequest, "invalid or expired code")
		return
	}
	ok, err := s.auth.ResetPassword(user.ID, req.Code, req.NewPassword)
	if err != nil {
		if errors.Is(err, auth.ErrWeakPassword) {
			writeError(w, http.StatusBadRequest, err.Error())
		} else {
			writeError(w, http.StatusInternalServerError, "could not reset password")
		}
		return
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid or expired code")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

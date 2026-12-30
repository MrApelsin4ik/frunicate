package httpapi

import (
	"errors"
	"net/http"

	"p2pcalls/server/internal/admin"
	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/mail"
)

const purposeChannelChange = "channel_change"

func defaultDelivery(u *auth.User) string {
	if u.ChatTwoFactorEnabled() {
		return "chat"
	}
	return "email"
}

func factorAvailable(u *auth.User, method string) bool {
	switch method {
	case "totp":
		return u.TOTPEnabled
	case "email":
		return u.TwoFactorEnabled && u.EmailVerified
	case "chat":
		return u.ChatTwoFactorEnabled()
	default:
		return false
	}
}

func (s *Server) sendTwoFactorCode(u *auth.User, challenge, method string) error {
	if !factorAvailable(u, method) {
		return errors.New("two-factor code delivery unavailable")
	}
	purpose := "2fa_login_" + method
	code, err := s.auth.CreateLoginCode(u.ID, purpose, challenge)
	if err != nil {
		return err
	}
	subject := "Frunicate: код входа"
	body := "Код для входа: " + code + ". Введите его на экране входа."
	if method == "chat" {
		return s.sendServiceNotice(u, subject+"\n\n"+body, true)
	}
	cfg, err := admin.SMTPConfig(s.auth)
	if err != nil || !cfg.Configured() {
		return errors.New("SMTP is not configured")
	}
	return mail.Send(cfg, u.Email, subject, body)
}

func deliveryMask(method string) int64 {
	if method == "chat" {
		return 2
	}
	return 1
}

func (s *Server) handleRequestTwoFactorCode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Challenge string `json:"challenge"`
		Method    string `json:"method"`
	}
	if err := decodeJSON(r, &req); err != nil || len(req.Challenge) != 64 ||
		(req.Method != "" && req.Method != "chat" && req.Method != "email") {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	userID, err := s.auth.PendingTwoFactorLogin(req.Challenge)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not request confirmation code")
		return
	}
	if userID == 0 {
		writeError(w, http.StatusUnauthorized, "invalid or expired login confirmation")
		return
	}
	u, err := s.auth.GetUserByID(userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not request confirmation code")
		return
	}
	if u == nil {
		writeError(w, http.StatusUnauthorized, "invalid or expired login confirmation")
		return
	}
	method := req.Method
	if method == "" {
		method = defaultDelivery(u)
	}
	if !factorAvailable(u, method) {
		writeError(w, http.StatusForbidden, "Этот способ подтверждения отключён")
		return
	}
	if err := s.requestLoginDelivery(u, req.Challenge, method); err != nil {
		writeError(w, http.StatusBadGateway, "Не удалось доставить код подтверждения")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) requestLoginDelivery(u *auth.User, challenge, method string) error {
	mask := deliveryMask(method)
	userID, claimed, err := s.auth.ClaimTwoFactorDelivery(challenge, mask)
	if err != nil {
		return err
	}
	if userID != u.ID {
		return errors.New("invalid or expired login confirmation")
	}
	if !claimed {
		return nil
	}
	if err := s.sendTwoFactorCode(u, challenge, method); err != nil {
		s.auth.ReleaseTwoFactorDelivery(challenge, mask)
		return err
	}
	return nil
}

type setTwoFactorRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleSetTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req setTwoFactorRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user := userFromContext(r)
	if err := s.auth.SetTwoFactorEnabled(user.ID, req.Enabled); err != nil {
		if errors.Is(err, auth.ErrEmailNotVerified) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "could not update setting")
		return
	}
	replyFactorSettings(w, s.auth, user.ID)
}

func (s *Server) handleSetChatTwoFactor(w http.ResponseWriter, r *http.Request) {
	var req setTwoFactorRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user := userFromContext(r)
	channel := "email"
	if req.Enabled {
		channel = "chat"
	}
	if err := s.auth.SetVerificationChannel(user.ID, channel); err != nil {
		if errors.Is(err, auth.ErrPrimaryTwoFactorRequired) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "could not update setting")
		return
	}
	replyFactorSettings(w, s.auth, user.ID)
}

func replyFactorSettings(w http.ResponseWriter, service *auth.Service, id int64) {
	u, err := service.GetUserByID(id)
	if err != nil || u == nil {
		writeError(w, http.StatusInternalServerError, "could not load account settings")
		return
	}
	writeJSON(w, http.StatusOK, userView(u))
}

type requestChannelChangeRequest struct {
	Channel string `json:"channel"`
}

// handleRequestChannelChange mails a confirmation code to the account's
// verified email before letting it switch where future codes go -- this is
// itself security-sensitive (switching to "chat" changes where a 2FA code
// lands), so it's gated the same way linking the email was.
func (s *Server) handleRequestChannelChange(w http.ResponseWriter, r *http.Request) {
	var req requestChannelChangeRequest
	if err := decodeJSON(r, &req); err != nil || (req.Channel != "email" && req.Channel != "chat") {
		writeError(w, http.StatusBadRequest, "invalid channel")
		return
	}
	user := userFromContext(r)
	if !user.EmailVerified {
		writeError(w, http.StatusBadRequest, "link and verify an email first")
		return
	}
	cfg, err := admin.SMTPConfig(s.auth)
	if err != nil || !cfg.Configured() {
		writeError(w, http.StatusServiceUnavailable, "email is not configured on this server")
		return
	}
	code, err := s.auth.CreateVerificationCode(user.ID, purposeChannelChange, req.Channel)
	if errors.Is(err, auth.ErrVerificationRateLimited) {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	body := "Код подтверждения смены канала доставки кодов Frunicate: " + code + "\n\nКод действителен 15 минут."
	if err := mail.Send(cfg, user.Email, "Frunicate: подтверждение изменения настроек", body); err != nil {
		writeError(w, http.StatusBadGateway, "could not send confirmation email")
		return
	}
	if s.prepareSecurityAction(w, r) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleTOTPSetup generates a fresh secret and stores it (not yet enabled --
// EnableTOTP only flips on once handleTOTPConfirm sees a valid code, proving
// the account actually scanned the QR code rather than a secret nobody has).
// Calling this again before confirming just replaces the pending secret.
func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.auth.SetPendingTOTPSecret(user.ID, secret); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !s.prepareSecurityAction(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":     secret,
		"otpauthUrl": auth.TOTPProvisioningURI("Frunicate", user.Username, secret),
	})
}

type confirmTOTPRequest struct {
	Code string `json:"code"`
}

func (s *Server) handleTOTPConfirm(w http.ResponseWriter, r *http.Request) {
	var req confirmTOTPRequest
	if err := decodeJSON(r, &req); err != nil || req.Code == "" {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user := userFromContext(r)
	if user.TOTPSecret == "" {
		writeError(w, http.StatusBadRequest, "call setup first")
		return
	}
	if !auth.VerifyTOTP(user.TOTPSecret, req.Code) {
		writeError(w, http.StatusBadRequest, "invalid code")
		return
	}
	if !s.checkSecurityAction(w, r, "totp-enable", true, true) {
		return
	}
	if err := s.auth.EnableTOTP(user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	user.TOTPEnabled = true
	writeJSON(w, http.StatusOK, userView(user))
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	if err := s.auth.DisableTOTP(user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	replyFactorSettings(w, s.auth, user.ID)
}

type confirmChannelChangeRequest struct {
	Code string `json:"code"`
}

func (s *Server) handleConfirmChannelChange(w http.ResponseWriter, r *http.Request) {
	var req confirmChannelChangeRequest
	if err := decodeJSON(r, &req); err != nil || req.Code == "" {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user := userFromContext(r)
	ok, target, err := s.auth.ConsumeVerificationCode(user.ID, purposeChannelChange, req.Code)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !ok || target == "" {
		writeError(w, http.StatusBadRequest, "invalid or expired code")
		return
	}
	if !s.checkSecurityAction(w, r, "verification-channel", true, true) {
		return
	}
	if err := s.auth.SetVerificationChannel(user.ID, target); err != nil {
		writeError(w, http.StatusInternalServerError, "could not update setting")
		return
	}
	user.VerificationChannel = target
	writeJSON(w, http.StatusOK, userView(user))
}

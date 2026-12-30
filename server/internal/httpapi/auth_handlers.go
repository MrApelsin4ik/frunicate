package httpapi

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"p2pcalls/server/internal/auth"
)

type credentialsRequest struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
}

func authErrStatus(err error) int {
	switch {
	case errors.Is(err, auth.ErrRegistrationClosed):
		return http.StatusForbidden
	case errors.Is(err, auth.ErrUsernameTaken):
		return http.StatusConflict
	case errors.Is(err, auth.ErrInvalidUsername), errors.Is(err, auth.ErrWeakPassword):
		return http.StatusBadRequest
	case errors.Is(err, auth.ErrInvalidToken):
		return http.StatusGone
	case errors.Is(err, auth.ErrInvalidCredentials):
		return http.StatusUnauthorized
	default:
		return http.StatusInternalServerError
	}
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *auth.User) error {
	sessionID, expiresAt, err := s.auth.CreateSession(u.ID, r.UserAgent(), clientIP(r, s.cfg.TrustLoopbackProxy))
	if err != nil {
		return err
	}
	auth.SetSessionCookie(w, sessionID, expiresAt, s.cfg.CookieSecure)
	return nil
}

// The local reverse proxy overwrites X-Real-IP with its direct peer address.
func clientIP(r *http.Request, trustLoopbackProxy bool) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if trustLoopbackProxy {
		peer, peerErr := netip.ParseAddr(host)
		if peerErr == nil && peer.IsLoopback() {
			proxyIP, ipErr := netip.ParseAddr(r.Header.Get("X-Real-IP"))
			if ipErr == nil && proxyIP.Zone() == "" {
				return proxyIP.Unmap().String()
			}
		}
	}
	return host
}

func userView(u *auth.User) map[string]any {
	return map[string]any{
		"username":             u.Username,
		"displayName":          u.DisplayName,
		"isAdmin":              u.IsAdmin,
		"avatar":               u.Avatar,
		"publicKey":            u.PublicKey,
		"settings":             jsonRawOrEmpty(u.SettingsJSON),
		"email":                u.Email,
		"emailVerified":        u.EmailVerified,
		"twoFactorEnabled":     u.TwoFactorEnabled,
		"verificationChannel":  u.VerificationChannel,
		"chatTwoFactorEnabled": u.ChatTwoFactorEnabled(),
		"avatars":              jsonRawArrayOrEmpty(u.AvatarsJSON),
		"bio":                  u.Bio,
		// AJ: never include TOTPSecret here -- only handleTOTPSetup's
		// one-time response carries it, before it's even enabled.
		"totpEnabled": u.TOTPEnabled,
	}
}

func (s *Server) handleRegistrationStatus(w http.ResponseWriter, r *http.Request) {
	open, err := s.auth.IsRegistrationOpen()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"open": open})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req credentialsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	u, err := s.auth.Register(req.Username, req.Password, req.DisplayName)
	if err != nil {
		writeError(w, authErrStatus(err), err.Error())
		return
	}
	if err := s.startSession(w, r, u); err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}
	s.broadcaster.Notify("users-changed")
	writeJSON(w, http.StatusCreated, userView(u))
}

func (s *Server) handleRegisterWithToken(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	var req credentialsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	u, err := s.auth.RegisterWithToken(token, req.Username, req.Password, req.DisplayName)
	if err != nil {
		writeError(w, authErrStatus(err), err.Error())
		return
	}
	if err := s.startSession(w, r, u); err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}
	s.broadcaster.Notify("users-changed")
	s.broadcaster.Notify("invites-changed")
	writeJSON(w, http.StatusCreated, userView(u))
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req credentialsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	u, err := s.auth.AuthenticateByLogin(req.Username, req.Password)
	if err != nil {
		writeError(w, authErrStatus(err), err.Error())
		return
	}
	if u.TOTPEnabled || u.TwoFactorEnabled {
		challenge, err := s.auth.BeginTwoFactorLogin(u.ID, u.TOTPEnabled)
		if errors.Is(err, auth.ErrLoginChallengeRateLimited) {
			writeError(w, http.StatusTooManyRequests, err.Error())
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not begin login confirmation")
			return
		}
		method := "totp"
		if !u.TOTPEnabled {
			method = defaultDelivery(u)
			if err := s.requestLoginDelivery(u, challenge, method); err != nil {
				writeError(w, http.StatusBadGateway, "Не удалось доставить код подтверждения")
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{
			"twoFactorRequired": true, "totp": u.TOTPEnabled, "challenge": challenge, "method": method,
			"emailAvailable": factorAvailable(u, "email"), "chatAvailable": factorAvailable(u, "chat"),
			"deliveryAvailable": factorAvailable(u, "email") || factorAvailable(u, "chat"),
			"deliveryChannel":   defaultDelivery(u),
		})
		return
	}
	if err := s.startSession(w, r, u); err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}
	s.notifyLogin(u, r)
	writeJSON(w, http.StatusOK, userView(u))
}

type twoFactorLoginRequest struct {
	Challenge string `json:"challenge"`
	Code      string `json:"code"`
	Method    string `json:"method"`
}

func (s *Server) handleLoginTwoFactor(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req twoFactorLoginRequest
	if err := decodeJSON(r, &req); err != nil || req.Code == "" || req.Challenge == "" ||
		(req.Method != "" && req.Method != "totp" && req.Method != "email" && req.Method != "chat" && req.Method != "delivery") {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	userID, totp, err := s.auth.AttemptTwoFactorLogin(req.Challenge)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if userID == 0 {
		writeError(w, http.StatusUnauthorized, "invalid or expired login confirmation")
		return
	}
	u, err := s.auth.GetUserByID(userID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if u == nil {
		writeError(w, http.StatusUnauthorized, "invalid or expired login confirmation")
		return
	}
	method := req.Method
	if method == "delivery" || method == "" && !totp {
		method = defaultDelivery(u)
	} else if method == "" {
		method = "totp"
	}
	if !factorAvailable(u, method) {
		writeError(w, http.StatusUnauthorized, "invalid or expired login confirmation")
		return
	}
	if method == "totp" {
		if !auth.VerifyTOTP(u.TOTPSecret, req.Code) {
			writeError(w, http.StatusBadRequest, "invalid code")
			return
		}
	} else {
		ok, err := s.auth.ConsumeLoginCode(u.ID, "2fa_login_"+method, req.Challenge, req.Code)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid or expired code")
			return
		}
	}
	confirmed, err := s.auth.FinishTwoFactorLogin(userID, req.Challenge)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !confirmed {
		writeError(w, http.StatusUnauthorized, "invalid or expired login confirmation")
		return
	}
	if err := s.startSession(w, r, u); err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}
	s.notifyLogin(u, r)
	writeJSON(w, http.StatusOK, userView(u))
}

// notifyLogin records a sign-in event in the account's private service chat.
func (s *Server) notifyLogin(u *auth.User, r *http.Request) {
	text := "Выполнен вход в аккаунт\n" + summarizeUserAgent(r.UserAgent()) + "\n" + time.Now().Format("02.01.2006 15:04")
	_ = s.sendServiceNotice(u, text, false)
}

func (s *Server) sendServiceNotice(u *auth.User, text string, otp bool) error {
	if s.chat == nil || s.chatCloud == nil {
		return errors.New("service chat unavailable")
	}
	service, err := s.chat.GetOrCreateServiceChat(u.ID)
	if err != nil {
		return err
	}
	payload := map[string]any{"type": "system", "text": text}
	if otp {
		payload["type"] = "service-otp"
		payload["expiresAt"] = time.Now().Add(5 * time.Minute).UnixMilli()
	}
	envelope, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ciphertext, nonce, err := s.chatCloud.Encrypt(string(envelope))
	if err != nil {
		return err
	}
	message, err := s.chat.SendMessage(service.ID, u.ID, u.ID, ciphertext, nonce, 0)
	if err == nil && s.chatPresence != nil {
		s.chatPresence.Push(u.Username, map[string]any{
			"type": "chat-message", "chatId": service.ID,
			"message": map[string]any{
				"id": message.ID, "chatId": service.ID, "text": string(envelope),
				"from": u.Username, "to": u.Username, "createdAt": message.CreatedAt,
			},
		})
	}
	return err
}

// summarizeUserAgent turns a raw User-Agent header into a short "OS ·
// Browser" label -- not a full parse, just enough to tell devices apart at
// a glance in the sessions list.
func summarizeUserAgent(ua string) string {
	if ua == "" {
		return "Неизвестное устройство"
	}
	var os string
	switch {
	case strings.Contains(ua, "Windows"):
		os = "Windows"
	case strings.Contains(ua, "Android"):
		os = "Android"
	case strings.Contains(ua, "iPhone"), strings.Contains(ua, "iPad"):
		os = "iOS"
	case strings.Contains(ua, "Mac OS X"):
		os = "macOS"
	case strings.Contains(ua, "Linux"):
		os = "Linux"
	default:
		os = "Неизвестная ОС"
	}
	var browser string
	switch {
	case strings.Contains(ua, "Edg/"):
		browser = "Edge"
	case strings.Contains(ua, "OPR/"), strings.Contains(ua, "Opera"):
		browser = "Opera"
	case strings.Contains(ua, "Firefox/"):
		browser = "Firefox"
	case strings.Contains(ua, "Chrome/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	default:
		browser = "браузер"
	}
	return os + " · " + browser
}

type sessionView struct {
	ID           string `json:"id"`
	CreatedAt    string `json:"createdAt"`
	LastActiveAt string `json:"lastActiveAt"`
	Device       string `json:"device"`
	DeviceKind   string `json:"deviceKind,omitempty"`
	IP           string `json:"ip"`
	City         string `json:"city"`
	Current      bool   `json:"current"`
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	sessions, err := s.auth.ListSessions(user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	currentID := currentSessionID(r)
	views := make([]sessionView, 0, len(sessions))
	for _, sess := range sessions {
		views = append(views, sessionView{
			ID:           auth.SessionPublicID(sess.ID),
			CreatedAt:    sess.CreatedAt.Format(time.RFC3339),
			LastActiveAt: sess.LastActiveAt.Format(time.RFC3339),
			Device:       summarizeUserAgent(sess.UserAgent),
			DeviceKind:   auth.DeviceKind(sess.UserAgent),
			IP:           sess.IP,
			City:         sess.City,
			Current:      sess.ID == currentID,
		})
	}
	writeJSON(w, http.StatusOK, views)
}

func currentSessionID(r *http.Request) string {
	cookie, err := r.Cookie(auth.SessionCookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

// recentSessionGuard blocks a just-logged-in session from immediately
// revoking every other session -- otherwise someone who's gained access
// (stolen cookie, shared device) could lock the real owner out before they
// notice. A session has to sit for a few minutes before it's trusted to
// revoke others.
const recentSessionGuard = 5 * time.Minute

func (s *Server) sessionTooFreshToRevokeOthers(currentID string) (bool, error) {
	if currentID == "" {
		return true, nil
	}
	sess, err := s.auth.GetSession(currentID)
	if err != nil {
		return false, err
	}
	if sess == nil {
		return true, nil
	}
	return time.Since(sess.CreatedAt) < recentSessionGuard, nil
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	currentID := currentSessionID(r)
	targetKey := r.PathValue("id")
	sessions, err := s.auth.ListSessions(user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	var targetID string
	for _, session := range sessions {
		if auth.SessionPublicID(session.ID) == targetKey || session.ID == targetKey {
			targetID = session.ID
			break
		}
	}
	if targetID == "" {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if targetID != currentID {
		tooFresh, err := s.sessionTooFreshToRevokeOthers(currentID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if tooFresh {
			writeError(w, http.StatusForbidden, "this session is too new to revoke others -- wait a few minutes or log out on that device directly")
			return
		}
	}
	ok, err := s.auth.RevokeSession(user.ID, targetID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if targetID == currentID {
		auth.ClearSessionCookie(w, s.cfg.CookieSecure)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)
	currentID := currentSessionID(r)
	tooFresh, err := s.sessionTooFreshToRevokeOthers(currentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if tooFresh {
		writeError(w, http.StatusForbidden, "this session is too new to revoke others -- wait a few minutes or log out on that device directly")
		return
	}
	if err := s.auth.RevokeOtherSessions(user.ID, currentID); err != nil {
		writeError(w, http.StatusInternalServerError, "could not revoke sessions")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(auth.SessionCookieName); err == nil {
		_ = s.auth.DeleteSession(cookie.Value)
	}
	auth.ClearSessionCookie(w, s.cfg.CookieSecure)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, userView(userFromContext(r)))
}

type updateSettingsRequest struct {
	Settings map[string]any `json:"settings"`
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req updateSettingsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	raw, err := marshalSettings(req.Settings)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid settings")
		return
	}
	user := userFromContext(r)
	if err := s.auth.UpdateSettings(user.ID, raw); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save settings")
		return
	}
	user.SettingsJSON = raw
	writeJSON(w, http.StatusOK, userView(user))
}

type updateProfileRequest struct {
	DisplayName *string `json:"displayName"`
	Avatar      *string `json:"avatar"`
	Bio         *string `json:"bio"`
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	var req updateProfileRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	user := userFromContext(r)
	if err := s.auth.UpdateProfile(user.ID, req.DisplayName, req.Avatar, req.Bio); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.DisplayName != nil {
		user.DisplayName = *req.DisplayName
	}
	if req.Avatar != nil {
		user.Avatar = *req.Avatar
	}
	if req.Bio != nil {
		user.Bio = strings.TrimSpace(*req.Bio)
	}
	writeJSON(w, http.StatusOK, userView(user))
}

type updateAvatarsRequest struct {
	Avatars []string `json:"avatars"`
}

// handleUpdateAvatars replaces the extra-avatars set (H1b) -- the primary
// avatar (shown everywhere by default) is still set separately via
// PUT /api/me/profile, these are just the rest of the scrollable set.
// Capped generously to keep settings_json-sized rows from growing
// unbounded with data URIs.
func (s *Server) handleUpdateAvatars(w http.ResponseWriter, r *http.Request) {
	var req updateAvatarsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(req.Avatars) > 8 {
		writeError(w, http.StatusBadRequest, "too many avatars (max 8)")
		return
	}
	raw, err := marshalStrings(req.Avatars)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	user := userFromContext(r)
	if err := s.auth.SetAvatars(user.ID, raw); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save avatars")
		return
	}
	user.AvatarsJSON = raw
	writeJSON(w, http.StatusOK, userView(user))
}

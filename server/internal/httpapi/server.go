// Package httpapi wires together the HTTP surface of the light service:
// account/session endpoints, the WebSocket signaling upgrade, the ICE
// credential endpoint, the admin API, and serving the built frontend.
package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	webauthnlib "github.com/go-webauthn/webauthn/webauthn"

	"p2pcalls/server/internal/admin"
	"p2pcalls/server/internal/agentrelease"
	"p2pcalls/server/internal/androidpush"
	"p2pcalls/server/internal/androidrelease"
	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/broadcast"
	"p2pcalls/server/internal/chat"
	"p2pcalls/server/internal/conference"
	"p2pcalls/server/internal/maptiles"
	"p2pcalls/server/internal/remote"
	"p2pcalls/server/internal/signaling"
	"p2pcalls/server/internal/storagequota"
)

type Config struct {
	AndroidReleaseDir string
	AgentReleaseDir   string
	AndroidPush       *androidpush.Service
	Storage           admin.StorageConfig
	StorageQuota      *storagequota.Quota

	// CookieSecure should be true whenever the service is served over TLS
	// (always true in production; only false for local plain-HTTP dev).
	CookieSecure       bool
	TrustLoopbackProxy bool

	// TURNPublicHost is host:port clients should use to reach the embedded
	// TURN/STUN server (the router's public address).
	TURNPublicHost string
	// TURNLocalHost reaches the embedded UDP TURN listener without NAT hairpinning.
	TURNLocalHost     string
	TURNSecret        string
	TURNCredentialTTL time.Duration

	// WebAuthnRPID/WebAuthnRPOrigins configure passkeys (H20) -- RPID is
	// the effective domain (no scheme/port), RPOrigins the fully-qualified
	// origins browsers are allowed to complete a ceremony from. The
	// WebAuthn API itself refuses to run outside a secure context (HTTPS,
	// or the literal host "localhost"), so passkeys are only reachable
	// when DOMAIN is set (production TLS) or when developing on
	// localhost -- a bare LAN IP over plain HTTP can't use them regardless
	// of this config, that's a browser-enforced limit, not this server's.
	WebAuthnRPID          string
	WebAuthnRPOrigins     []string
	WebAuthnRPDisplayName string
}

type Server struct {
	auth            *auth.Service
	hub             *signaling.Hub
	cfg             Config
	handler         http.Handler
	broadcaster     *admin.Broadcaster
	chat            *chat.Service
	chatCloud       *chat.CloudCipher
	chatPresence    *chat.Presence
	chatHandlers    *chat.Handlers
	webauthn        *webauthnlib.WebAuthn
	mapTiles        *maptiles.Service
	obs             *broadcast.Service
	conferenceMedia *broadcast.ConferenceMedia
	androidReleases *androidrelease.Store
	agentReleases   *agentrelease.Store
	remoteSessions  *remote.Service
}

func New(
	authSvc *auth.Service,
	hub *signaling.Hub,
	cfg Config,
	broadcaster *admin.Broadcaster,
	chatSvc *chat.Service,
	chatPresence *chat.Presence,
	chatAttachments *chat.AttachmentStore,
	maxAttachmentSize func() int64,
	chunkAttachmentSize func() int64,
	chatCloud *chat.CloudCipher,
	mapTiles *maptiles.Service,
	archive *conference.Service,
	remoteSessions *remote.Service,
) (*Server, error) {
	files, err := staticFS()
	if err != nil {
		return nil, fmt.Errorf("load embedded frontend: %w", err)
	}

	s := &Server{auth: authSvc, hub: hub, cfg: cfg, broadcaster: broadcaster, chat: chatSvc, chatCloud: chatCloud, chatPresence: chatPresence, mapTiles: mapTiles}

	if cfg.WebAuthnRPID != "" {
		wa, err := webauthnlib.New(&webauthnlib.Config{
			RPID:          cfg.WebAuthnRPID,
			RPDisplayName: cfg.WebAuthnRPDisplayName,
			RPOrigins:     cfg.WebAuthnRPOrigins,
		})
		if err != nil {
			slog.Warn("passkeys disabled: invalid webauthn config", "error", err)
		} else {
			s.webauthn = wa
		}
	}

	mux := http.NewServeMux()
	s.androidReleases = &androidrelease.Store{Directory: cfg.AndroidReleaseDir}
	s.agentReleases = &agentrelease.Store{Directory: cfg.AgentReleaseDir}
	s.registerAndroidReleases(mux)
	s.registerDownloadPage(mux)

	mux.HandleFunc("GET /api/registration-status", s.handleRegistrationStatus)
	mux.HandleFunc("POST /api/register", s.handleRegister)
	mux.HandleFunc("POST /api/register/{token}", s.handleRegisterWithToken)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("POST /api/forgot-password", s.handleForgotPassword)
	mux.HandleFunc("POST /api/reset-password", s.handleResetPassword)
	mux.HandleFunc("POST /api/login/2fa", s.handleLoginTwoFactor)
	mux.HandleFunc("POST /api/login/2fa/code", s.handleRequestTwoFactorCode)
	mux.HandleFunc("POST /api/me/security-confirmation", s.requireAuth(s.handleBeginSecurityConfirmation))
	mux.HandleFunc("POST /api/me/security-confirmation/verify", s.requireAuth(s.handleVerifySecurityConfirmation))
	mux.HandleFunc("PUT /api/me/android-push", s.requireAuth(s.handleAndroidPush))
	mux.HandleFunc("DELETE /api/me/android-push", s.requireAuth(s.handleAndroidPush))
	mux.HandleFunc("GET /api/me", s.requireAuth(s.handleMe))
	mux.HandleFunc("PUT /api/me/settings", s.requireAuth(s.handleUpdateSettings))
	mux.HandleFunc("PUT /api/me/profile", s.requireAuth(s.handleUpdateProfile))
	mux.HandleFunc("PUT /api/me/avatars", s.requireAuth(s.handleUpdateAvatars))
	mux.HandleFunc("GET /api/me/sessions", s.requireAuth(s.handleListSessions))
	mux.HandleFunc("DELETE /api/me/sessions/{id}", s.requireAuth(s.handleRevokeSession))
	mux.HandleFunc("POST /api/me/sessions/revoke-others", s.requireAuth(s.handleRevokeOtherSessions))
	mux.HandleFunc("PUT /api/me/password", s.requireAuth(s.handleChangePassword))
	mux.HandleFunc("POST /api/me/email/request-link", s.securityAction("email-link", false, false, s.handleRequestEmailLink))
	mux.HandleFunc("POST /api/me/email/confirm-link", s.securityAction("email-link", true, false, s.handleConfirmEmailLink))
	mux.HandleFunc("DELETE /api/me/email", s.securityAction("email-unlink", false, true, s.handleUnlinkEmail))
	mux.HandleFunc("PUT /api/me/2fa", s.securityAction("email-factor", false, true, s.handleSetTwoFactor))
	mux.HandleFunc("PUT /api/me/2fa/chat", s.securityAction("chat-factor", false, true, s.handleSetChatTwoFactor))
	mux.HandleFunc("POST /api/me/2fa/totp/setup", s.securityAction("totp-enable", false, false, s.handleTOTPSetup))
	mux.HandleFunc("POST /api/me/2fa/totp/confirm", s.securityAction("totp-enable", true, false, s.handleTOTPConfirm))
	mux.HandleFunc("DELETE /api/me/2fa/totp", s.securityAction("totp-disable", false, true, s.handleTOTPDisable))
	mux.HandleFunc("POST /api/me/verification-channel/request", s.securityAction("verification-channel", false, false, s.handleRequestChannelChange))
	mux.HandleFunc("POST /api/me/verification-channel/confirm", s.securityAction("verification-channel", true, false, s.handleConfirmChannelChange))
	mux.HandleFunc("GET /api/me/passkeys", s.requireAuth(s.handleListPasskeys))
	mux.HandleFunc("POST /api/me/passkeys/register/begin", s.securityAction("passkey-add", false, false, s.handleWebAuthnRegisterBegin))
	mux.HandleFunc("POST /api/me/passkeys/register/finish", s.securityAction("passkey-add", true, false, s.handleWebAuthnRegisterFinish))
	mux.HandleFunc("DELETE /api/me/passkeys/{id}", s.securityAction("passkey-remove", false, true, s.handleDeletePasskey))
	mux.HandleFunc("POST /api/login/passkey/begin", s.handleWebAuthnLoginBegin)
	mux.HandleFunc("POST /api/login/passkey/finish", s.handleWebAuthnLoginFinish)
	mux.HandleFunc("GET /api/bot/me", s.requireBot(s.handleBotMe))
	mux.HandleFunc("POST /api/bot/sendMessage", s.requireBot(s.handleBotSendMessage))
	mux.HandleFunc("GET /api/bot/getUpdates", s.requireBot(s.handleBotGetUpdates))
	mux.HandleFunc("GET /api/ice", s.requireAuth(s.handleICE))
	s.registerBroadcast(mux)
	s.registerConferencePolicy(mux)
	s.remoteSessions = remoteSessions
	remoteSessions.Register(mux, s.requireAuth, func(r *http.Request) int64 {
		return userFromContext(r).ID
	})
	archive.Register(mux, s.requireAuth, func(r *http.Request) (int64, string) {
		self := userFromContext(r)
		return self.ID, self.Username
	}, s.hub.WithRecordingScope, s.cfg.CookieSecure, sessionBinding)
	mux.HandleFunc("GET /api/map/tile/{z}/{x}/{y}", s.requireAuth(s.mapTiles.ServeTile))
	mux.HandleFunc("POST /api/map/search", s.requireAuth(s.mapTiles.ServeSearch))
	mux.HandleFunc("GET /ws", s.requireSocketSession(s.handleWS, false))

	admin.New(authSvc, broadcaster, cfg.Storage, cfg.StorageQuota).Register(mux, s.requireAdmin,
		func(next http.HandlerFunc) http.HandlerFunc { return s.requireSocketSession(next, true) }, userFromContext)
	s.chatHandlers = chat.New(chatSvc, authSvc, chatPresence, chatAttachments, maxAttachmentSize, chunkAttachmentSize, chatCloud, archive.CanPost)
	s.chatHandlers.Register(mux, s.requireAuth,
		func(next http.HandlerFunc) http.HandlerFunc { return s.requireSocketSession(next, false) }, userFromContext)
	s.chatHandlers.StartCallSweeper(context.Background())

	mux.Handle("/", spaHandler(files))

	s.handler = http.NewCrossOriginProtection().Handler(s.requireSupportedAndroid(mux))
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	if s.cfg.CookieSecure {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
	s.handler.ServeHTTP(w, r)
}

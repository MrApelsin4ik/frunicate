// Package admin implements the small admin surface for the light service:
// toggling open registration and issuing/revoking one-time invite links.
// There is no separate admin identity system -- it's gated purely by the
// is_admin flag on an auth.User, checked by the requireAdmin middleware the
// caller supplies.
package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	netmail "net/mail"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/httpjson"
	"p2pcalls/server/internal/mail"
	"p2pcalls/server/internal/storagequota"
)

const maxIdleRoomsKey = "max_idle_rooms"
const maxIdleRoomsDefault = "50"

const MaxAttachmentSizeKey = "max_attachment_size_mb"

// 25MB was too small for real phone-recorded video (a routine MOV/MP4
// clip routinely exceeds it), which made video attachments silently fail
// to send. 200MB comfortably covers typical phone video/voice/video-circle
// messages while staying admin-configurable for anyone who wants it lower.
const maxAttachmentSizeDefault = "200"

// ChunkSizeKey governs the chunked-upload path (see chat.Handlers.uploadAttachmentChunk):
// a file larger than this is split client-side and streamed in ordered
// pieces instead of one big request, so a flaky connection only has to
// retry the failing chunk. Independent of MaxAttachmentSizeKey, which
// still caps the reassembled total.
const ChunkSizeKey = "attachment_chunk_size_mb"
const chunkSizeDefault = "8"

// BroadcastEgressKey caps total server-mediated egress for OBS/WHIP
// publications and their viewers, in Mbit/s.
//
// Measured production uplink 2026-12-09 (5 runs, 8 MB each): 9.6, 11.6, 10.2,
// 10.0, 10.5 Mbit/s -- median ~10.2. The default is therefore 10, which makes
// 4K (20+ Mbit/s) genuinely unavailable rather than "available but doomed":
// the rule is that a profile either fits the cap and works, or does not fit
// and is not offered.
const BroadcastEgressKey = "broadcast_egress_mbps"
const broadcastEgressDefault = "10"

// MeasuredBroadcastUplinkMbps is the figure the default was derived from. It
// is reported to the admin so raising the cap above it is a visible, informed
// decision instead of a silent one.
const MeasuredBroadcastUplinkMbps = 10

// BroadcastEgressMbps returns the configured cap, falling back to the default
// when unset or unparsable so a bad value never disables the limiter.
func BroadcastEgressMbps(get func(key, def string) (string, error)) int64 {
	value, err := get(BroadcastEgressKey, broadcastEgressDefault)
	if err != nil {
		return MeasuredBroadcastUplinkMbps
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 1 {
		return MeasuredBroadcastUplinkMbps
	}
	return n
}

type Handlers struct {
	auth        *auth.Service
	broadcaster *Broadcaster
	storage     storageMonitor
	quota       *storagequota.Quota
}

func New(authSvc *auth.Service, broadcaster *Broadcaster, storage StorageConfig, quota *storagequota.Quota) *Handlers {
	return &Handlers{auth: authSvc, broadcaster: broadcaster, storage: storageMonitor{config: storage}, quota: quota}
}

// userFromContext must match the key the caller's requireAdmin middleware
// used to attach the user; it's passed in per-request instead of re-derived
// here to avoid a second, possibly-diverging session lookup.
type UserContextFunc func(r *http.Request) *auth.User

func (h *Handlers) Register(mux *http.ServeMux, requireAdmin, requireSocket func(http.HandlerFunc) http.HandlerFunc, currentUser UserContextFunc) {
	mux.HandleFunc("GET /api/admin/registration", requireAdmin(h.getRegistration))
	mux.HandleFunc("PUT /api/admin/registration", requireAdmin(h.setRegistration))
	mux.HandleFunc("GET /api/admin/invites", requireAdmin(h.listInvites))
	mux.HandleFunc("POST /api/admin/invites", requireAdmin(h.createInvite(currentUser)))
	mux.HandleFunc("DELETE /api/admin/invites/{token}", requireAdmin(h.revokeInvite))
	mux.HandleFunc("GET /api/admin/users", requireAdmin(h.listUsers))
	mux.HandleFunc("GET /api/admin/storage", requireAdmin(h.getStorage))
	mux.HandleFunc("GET /api/admin/storage/quota", requireAdmin(h.getStorageQuota))
	mux.HandleFunc("PUT /api/admin/storage/quota", requireAdmin(h.setStorageQuota))
	mux.HandleFunc("GET /api/admin/ws", requireSocket(h.handleWS))
	mux.HandleFunc("GET /api/admin/settings/max-idle-rooms", requireAdmin(h.getMaxIdleRooms))
	mux.HandleFunc("PUT /api/admin/settings/max-idle-rooms", requireAdmin(h.setMaxIdleRooms))
	mux.HandleFunc("GET /api/admin/settings/max-attachment-size", requireAdmin(h.getMaxAttachmentSize))
	mux.HandleFunc("PUT /api/admin/settings/max-attachment-size", requireAdmin(h.setMaxAttachmentSize))
	mux.HandleFunc("GET /api/admin/settings/attachment-chunk-size", requireAdmin(h.getChunkSize))
	mux.HandleFunc("PUT /api/admin/settings/attachment-chunk-size", requireAdmin(h.setChunkSize))
	mux.HandleFunc("GET /api/admin/settings/broadcast-egress", requireAdmin(h.getBroadcastEgress))
	mux.HandleFunc("PUT /api/admin/settings/broadcast-egress", requireAdmin(h.setBroadcastEgress))
	mux.HandleFunc("GET /api/admin/settings/smtp", requireAdmin(h.getSMTPConfig))
	mux.HandleFunc("PUT /api/admin/settings/smtp", requireAdmin(h.setSMTPConfig))
	mux.HandleFunc("POST /api/admin/settings/smtp/test", requireAdmin(h.testSMTPConfig(currentUser)))
	mux.HandleFunc("GET /api/admin/bots", requireAdmin(h.listBots))
	mux.HandleFunc("POST /api/admin/bots", requireAdmin(h.createBot))
	mux.HandleFunc("DELETE /api/admin/bots/{id}", requireAdmin(h.deleteBot))
	mux.HandleFunc("POST /api/admin/bots/{id}/regenerate-token", requireAdmin(h.regenerateBotToken))
}

const smtpConfigKey = "smtp_config"

// SMTPConfig loads the admin-configured relay, or a zero Config
// (mail.Config.Configured() false) if none has been set yet.
func SMTPConfig(authSvc *auth.Service) (mail.Config, error) {
	raw, err := authSvc.GetAppSetting(smtpConfigKey, "")
	if err != nil || raw == "" {
		return mail.Config{}, err
	}
	var cfg mail.Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return mail.Config{}, nil
	}
	return cfg, nil
}

func (h *Handlers) getSMTPConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := SMTPConfig(h.auth)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	// Password is write-only past this point -- the settings form shows
	// "leave blank to keep" instead of ever echoing a live credential back.
	httpjson.Write(w, http.StatusOK, map[string]any{
		"host":        cfg.Host,
		"port":        cfg.Port,
		"username":    cfg.Username,
		"from":        cfg.From,
		"fromName":    cfg.FromName,
		"useTls":      cfg.UseTLS,
		"configured":  cfg.Configured(),
		"hasPassword": cfg.Password != "",
	})
}

type setSMTPConfigRequest struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	FromName string `json:"fromName"`
	UseTLS   bool   `json:"useTls"`
}

func (h *Handlers) setSMTPConfig(w http.ResponseWriter, r *http.Request) {
	var req setSMTPConfigRequest
	if err := httpjson.Decode(r, &req); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	cfg := mail.Config{
		Host:     req.Host,
		Port:     req.Port,
		Username: req.Username,
		Password: req.Password,
		From:     req.From,
		FromName: req.FromName,
		UseTLS:   req.UseTLS,
	}
	// An empty password in the request means "keep the existing one" -- the
	// frontend never has the real password to send back (see getSMTPConfig).
	if cfg.Password == "" {
		existing, err := SMTPConfig(h.auth)
		if err == nil {
			cfg.Password = existing.Password
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := h.auth.SetAppSetting(smtpConfigKey, string(raw)); err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not save setting")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// testSMTPConfig sends a one-off test message to the admin's own linked
// email (if they have one) or to an address given in the request body --
// the settings form's "Send test email" button.
func (h *Handlers) testSMTPConfig(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			To string `json:"to"`
		}
		if err := httpjson.Decode(r, &req); err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "Не удалось прочитать адрес получателя")
			return
		}
		to := strings.TrimSpace(req.To)
		if to == "" {
			to = currentUser(r).Email
		}
		address, err := netmail.ParseAddress(to)
		if err != nil || address.Address != to {
			httpjson.WriteError(w, http.StatusBadRequest, "Укажите действительный адрес получателя")
			return
		}
		cfg, err := SMTPConfig(h.auth)
		if err != nil || !cfg.Configured() {
			httpjson.WriteError(w, http.StatusBadRequest, "SMTP is not configured")
			return
		}
		if err := mail.Send(cfg, to, "Frunicate: тестовое письмо", "Если вы получили это письмо, настройки SMTP работают."); err != nil {
			var reply *textproto.Error
			code := 0
			if errors.As(err, &reply) {
				code = reply.Code
			}
			slog.Warn("SMTP test failed", "smtp_code", code, "error_type", fmt.Sprintf("%T", err))
			if code == 535 {
				httpjson.WriteError(w, http.StatusBadGateway, "SMTP отклонил вход (535). Проверьте логин и пароль SMTP.")
				return
			}
			httpjson.WriteError(w, http.StatusBadGateway, "Не удалось отправить тестовое письмо. "+err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *Handlers) getMaxIdleRooms(w http.ResponseWriter, r *http.Request) {
	value, err := h.auth.GetAppSetting(maxIdleRoomsKey, maxIdleRoomsDefault)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	n, _ := strconv.Atoi(value)
	httpjson.Write(w, http.StatusOK, map[string]int{"maxIdleRooms": n})
}

type setMaxIdleRoomsRequest struct {
	MaxIdleRooms int `json:"maxIdleRooms"`
}

func (h *Handlers) setMaxIdleRooms(w http.ResponseWriter, r *http.Request) {
	var req setMaxIdleRoomsRequest
	if err := httpjson.Decode(r, &req); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.MaxIdleRooms < 0 {
		httpjson.WriteError(w, http.StatusBadRequest, "maxIdleRooms must be >= 0")
		return
	}
	if err := h.auth.SetAppSetting(maxIdleRoomsKey, strconv.Itoa(req.MaxIdleRooms)); err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not save setting")
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]int{"maxIdleRooms": req.MaxIdleRooms})
}

func (h *Handlers) getMaxAttachmentSize(w http.ResponseWriter, r *http.Request) {
	value, err := h.auth.GetAppSetting(MaxAttachmentSizeKey, maxAttachmentSizeDefault)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	n, _ := strconv.Atoi(value)
	httpjson.Write(w, http.StatusOK, map[string]int{"maxAttachmentSizeMB": n})
}

type setMaxAttachmentSizeRequest struct {
	MaxAttachmentSizeMB int `json:"maxAttachmentSizeMB"`
}

func (h *Handlers) setMaxAttachmentSize(w http.ResponseWriter, r *http.Request) {
	var req setMaxAttachmentSizeRequest
	if err := httpjson.Decode(r, &req); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.MaxAttachmentSizeMB < 1 || int64(req.MaxAttachmentSizeMB) > storagequota.MaxLimitMiB {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid attachment size")
		return
	}
	if err := h.auth.SetAppSetting(MaxAttachmentSizeKey, strconv.Itoa(req.MaxAttachmentSizeMB)); err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not save setting")
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]int{"maxAttachmentSizeMB": req.MaxAttachmentSizeMB})
}

func (h *Handlers) getBroadcastEgress(w http.ResponseWriter, r *http.Request) {
	mbps := BroadcastEgressMbps(h.auth.GetAppSetting)
	httpjson.Write(w, http.StatusOK, map[string]any{
		"mbps":        mbps,
		"bytesPerSec": mbps * 1_000_000 / 8,
		// The cap was derived from a real uplink measurement; showing it lets
		// the admin judge whether raising the cap is informed or wishful.
		"measuredMbps": MeasuredBroadcastUplinkMbps,
		// Profiles the web UI offers, with their steady-state bitrate, so the
		// admin sees exactly which ones fit the configured cap.
		"profiles": []map[string]any{
			{"id": "720p30", "label": "720p · 30 кадр/с", "mbps": 2.5},
			{"id": "1080p30", "label": "1080p · 30 кадр/с", "mbps": 5},
			{"id": "1080p60", "label": "1080p · 60 кадр/с", "mbps": 7.5},
			{"id": "1440p30", "label": "1440p · 30 кадр/с", "mbps": 10},
			{"id": "1440p60", "label": "1440p · 60 кадр/с", "mbps": 14},
			{"id": "2160p30", "label": "4K · 30 кадр/с", "mbps": 20},
			{"id": "2160p60", "label": "4K · 60 кадр/с", "mbps": 32},
		},
	})
}

type setBroadcastEgressRequest struct {
	Mbps int64 `json:"mbps"`
}

func (h *Handlers) setBroadcastEgress(w http.ResponseWriter, r *http.Request) {
	var req setBroadcastEgressRequest
	if err := httpjson.Decode(r, &req); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	// 200 Mbit/s is far beyond a home uplink but keeps the value bounded so a
	// typo cannot overflow the rate limiter's burst budget.
	if req.Mbps < 1 || req.Mbps > 200 {
		httpjson.WriteError(w, http.StatusBadRequest, "mbps must be between 1 and 200")
		return
	}
	if err := h.auth.SetAppSetting(BroadcastEgressKey, strconv.FormatInt(req.Mbps, 10)); err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not save setting")
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"mbps": req.Mbps, "bytesPerSec": req.Mbps * 1_000_000 / 8})
}

func (h *Handlers) getChunkSize(w http.ResponseWriter, r *http.Request) {
	value, err := h.auth.GetAppSetting(ChunkSizeKey, chunkSizeDefault)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	n, _ := strconv.Atoi(value)
	httpjson.Write(w, http.StatusOK, map[string]int{"chunkSizeMB": n})
}

type setChunkSizeRequest struct {
	ChunkSizeMB int `json:"chunkSizeMB"`
}

func (h *Handlers) setChunkSize(w http.ResponseWriter, r *http.Request) {
	var req setChunkSizeRequest
	if err := httpjson.Decode(r, &req); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.ChunkSizeMB < 1 {
		httpjson.WriteError(w, http.StatusBadRequest, "chunkSizeMB must be >= 1")
		return
	}
	if err := h.auth.SetAppSetting(ChunkSizeKey, strconv.Itoa(req.ChunkSizeMB)); err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not save setting")
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]int{"chunkSizeMB": req.ChunkSizeMB})
}

// handleWS keeps a WebSocket open purely to push "something changed" pings
// (see Broadcaster) -- it ignores whatever the client sends, the read loop
// only exists to detect disconnect.
func (h *Handlers) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	h.broadcaster.add(conn)
	defer h.broadcaster.remove(conn)
	ctx := r.Context()
	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return
		}
	}
}

func (h *Handlers) getRegistration(w http.ResponseWriter, r *http.Request) {
	open, err := h.auth.IsRegistrationOpen()
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]bool{"open": open})
}

type setRegistrationRequest struct {
	Open bool `json:"open"`
}

func (h *Handlers) setRegistration(w http.ResponseWriter, r *http.Request) {
	var req setRegistrationRequest
	if err := httpjson.Decode(r, &req); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := h.auth.SetRegistrationOpen(req.Open); err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not save setting")
		return
	}
	h.broadcaster.Notify("registration-changed")
	httpjson.Write(w, http.StatusOK, map[string]bool{"open": req.Open})
}

func inviteView(t *auth.InviteToken) map[string]any {
	return map[string]any{
		"token":     t.Token,
		"createdAt": t.CreatedAt,
		"expiresAt": t.ExpiresAt,
		"usedAt":    t.UsedAt,
		"usedBy":    t.UsedBy,
		"maxUses":   t.MaxUses,
		"useCount":  t.UseCount,
	}
}

func (h *Handlers) listInvites(w http.ResponseWriter, r *http.Request) {
	tokens, err := h.auth.ListInviteTokens()
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	views := make([]map[string]any, len(tokens))
	for i, t := range tokens {
		views[i] = inviteView(t)
	}
	httpjson.Write(w, http.StatusOK, views)
}

type createInviteRequest struct {
	// TTLSeconds is optional; 0 means the link never expires on its own.
	TTLSeconds int64 `json:"ttlSeconds"`
	// MaxUses is optional; 0 means unlimited redemptions. Omitted entirely
	// (zero value) still means unlimited -- callers that want the old
	// single-use behavior pass 1 explicitly.
	MaxUses int `json:"maxUses"`
}

func (h *Handlers) createInvite(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := createInviteRequest{MaxUses: 1}
		if r.ContentLength > 0 {
			if err := httpjson.Decode(r, &req); err != nil {
				httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
				return
			}
		}
		admin := currentUser(r)
		token, err := h.auth.CreateInviteToken(admin.ID, time.Duration(req.TTLSeconds)*time.Second, req.MaxUses)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not create invite")
			return
		}
		h.broadcaster.Notify("invites-changed")
		httpjson.Write(w, http.StatusCreated, map[string]string{"token": token})
	}
}

func (h *Handlers) revokeInvite(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if err := h.auth.RevokeInviteToken(token); err != nil {
		httpjson.WriteError(w, http.StatusNotFound, "invite not found or already used")
		return
	}
	h.broadcaster.Notify("invites-changed")
	w.WriteHeader(http.StatusNoContent)
}

func userSummary(u *auth.User) map[string]any {
	return map[string]any{
		"username":    u.Username,
		"displayName": u.DisplayName,
		"isAdmin":     u.IsAdmin,
		"createdAt":   u.CreatedAt,
	}
}

func (h *Handlers) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.auth.ListUsers()
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	views := make([]map[string]any, len(users))
	for i, u := range users {
		views[i] = userSummary(u)
	}
	httpjson.Write(w, http.StatusOK, views)
}

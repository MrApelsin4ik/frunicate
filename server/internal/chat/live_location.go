package chat

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"p2pcalls/server/internal/auth"
	"p2pcalls/server/internal/httpjson"
)

type livePoint struct {
	Lat        *float64 `json:"lat,omitempty"`
	Lng        *float64 `json:"lng,omitempty"`
	Ciphertext string   `json:"ciphertext,omitempty"`
	Nonce      string   `json:"nonce,omitempty"`
}

type liveLocation struct {
	MessageID      int64         `json:"messageId"`
	ChatID         int64         `json:"chatId"`
	UserID         int64         `json:"-"`
	CreatorDevice  string        `json:"-"`
	AllowedDevices []string      `json:"-"`
	AllDevices     bool          `json:"-"`
	ShowDevices    bool          `json:"showDevices"`
	ExpiresAt      sql.NullInt64 `json:"-"`
	StoppedAt      sql.NullInt64 `json:"-"`
	Active         bool          `json:"active"`
	Secret         bool          `json:"secret"`
}

type livePointView struct {
	livePoint
	DeviceID   string `json:"deviceId,omitempty"`
	Name       string `json:"name,omitempty"`
	Icon       string `json:"icon,omitempty"`
	DeviceKind string `json:"deviceKind,omitempty"`
	Latest     bool   `json:"latest"`
}

type locationDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon"`
}

const liveLocationColumns = `l.message_id, l.chat_id, l.user_id, l.creator_device,
	l.allowed_devices, l.all_devices, l.show_devices, l.expires_at, l.stopped_at, c.type = 'direct_secret'`

func scanLiveLocation(row interface{ Scan(...any) error }) (liveLocation, error) {
	var share liveLocation
	var allowed string
	err := row.Scan(&share.MessageID, &share.ChatID, &share.UserID, &share.CreatorDevice, &allowed,
		&share.AllDevices, &share.ShowDevices, &share.ExpiresAt, &share.StoppedAt, &share.Secret)
	if err == nil {
		err = json.Unmarshal([]byte(allowed), &share.AllowedDevices)
		share.Active = !share.StoppedAt.Valid && (!share.ExpiresAt.Valid || share.ExpiresAt.Int64 > time.Now().UnixMilli())
	}
	return share, err
}

func (share liveLocation) MarshalJSON() ([]byte, error) {
	type publicLocation liveLocation
	var expiresAt *int64
	if share.ExpiresAt.Valid {
		expiresAt = &share.ExpiresAt.Int64
	}
	return json.Marshal(struct {
		publicLocation
		ExpiresAt *int64 `json:"expiresAt,omitempty"`
	}{publicLocation(share), expiresAt})
}

func (share liveLocation) allows(device string) bool {
	return share.AllDevices || slices.Contains(share.AllowedDevices, device)
}

func locationSession(r *http.Request) string {
	cookie, err := r.Cookie(auth.SessionCookieName)
	if err != nil || cookie.Value == "" {
		return ""
	}
	return auth.SessionPublicID(cookie.Value)
}

func (h *Handlers) locationDevices(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := currentUser(r)
		if r.Method == http.MethodPut {
			var profile locationDevice
			if err := httpjson.Decode(r, &profile); err != nil || len([]rune(profile.Name)) > 64 || !validLocationIcon(profile.Icon) {
				httpjson.WriteError(w, http.StatusBadRequest, "Некорректное имя или значок")
				return
			}
			sessions, err := h.auth.ListSessions(self.ID)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось проверить устройство")
				return
			}
			if !slices.ContainsFunc(sessions, func(s *auth.Session) bool { return auth.SessionPublicID(s.ID) == profile.ID }) {
				httpjson.WriteError(w, http.StatusNotFound, "Устройство не найдено")
				return
			}
			profile.Name = strings.TrimSpace(profile.Name)
			_, err = h.chat.db.ExecContext(r.Context(), `INSERT INTO location_device_profiles(user_id,device_id,name,icon)
				VALUES($1,$2,$3,$4) ON CONFLICT(user_id,device_id) DO UPDATE SET name=excluded.name,icon=excluded.icon`,
				self.ID, profile.ID, profile.Name, profile.Icon)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить устройство")
				return
			}
			httpjson.Write(w, http.StatusOK, profile)
			return
		}
		rows, err := h.chat.db.QueryContext(r.Context(), `SELECT device_id,name,icon FROM location_device_profiles WHERE user_id=$1`, self.ID)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить устройства")
			return
		}
		defer rows.Close()
		items := make([]locationDevice, 0)
		for rows.Next() {
			var item locationDevice
			if err := rows.Scan(&item.ID, &item.Name, &item.Icon); err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить устройство")
				return
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить устройства")
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		httpjson.Write(w, http.StatusOK, items)
	}
}

func validLocationIcon(icon string) bool {
	if !strings.HasPrefix(icon, "data:") {
		return len([]rune(icon)) <= 12
	}
	header, body, ok := strings.Cut(icon, ",")
	if !ok || (header != "data:image/png;base64" && header != "data:image/webp;base64" && header != "data:image/jpeg;base64") ||
		len(body) > 48000 {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(body)
	return err == nil && http.DetectContentType(raw) == strings.TrimSuffix(strings.TrimPrefix(header, "data:"), ";base64")
}

func (h *Handlers) activeLiveLocations(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		device := locationSession(r)
		if device == "" {
			httpjson.WriteError(w, http.StatusForbidden, "Нужна сессия браузера")
			return
		}
		rows, err := h.chat.db.QueryContext(r.Context(), `SELECT `+liveLocationColumns+` FROM live_locations l JOIN chats c ON c.id=l.chat_id
			JOIN messages m ON m.id=l.message_id AND m.deleted_at IS NULL JOIN chat_members cm ON cm.chat_id=c.id AND cm.user_id=l.user_id
			WHERE l.user_id=$1 AND l.stopped_at IS NULL AND (l.expires_at IS NULL OR l.expires_at>$2)`,
			currentUser(r).ID, time.Now().UnixMilli())
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить трансляции")
			return
		}
		defer rows.Close()
		shares := make([]liveLocation, 0)
		for rows.Next() {
			share, err := scanLiveLocation(rows)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить трансляцию")
				return
			}
			if share.allows(device) {
				shares = append(shares, share)
			}
		}
		if err := rows.Err(); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить трансляции")
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		httpjson.Write(w, http.StatusOK, shares)
	}
}

func (h *Handlers) liveLocationMessage(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		chatID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		messageID, msgErr := strconv.ParseInt(r.PathValue("msgId"), 10, 64)
		if err != nil || msgErr != nil {
			httpjson.WriteError(w, http.StatusNotFound, "Сообщение не найдено")
			return
		}
		self, ctx := currentUser(r), r.Context()
		var chatType string
		var owner int64
		var originalCiphertext, originalNonce string
		err = h.chat.db.QueryRowContext(ctx, `SELECT c.type,m.sender_id,m.ciphertext,m.nonce FROM messages m JOIN chats c ON c.id=m.chat_id
			JOIN chat_members cm ON cm.chat_id=c.id AND cm.user_id=$1
			WHERE m.id=$2 AND m.chat_id=$3 AND m.deleted_at IS NULL
			AND NOT EXISTS (SELECT 1 FROM message_view_once WHERE message_id=m.id)`, self.ID, messageID, chatID).Scan(&chatType, &owner, &originalCiphertext, &originalNonce)
		if err != nil {
			httpjson.WriteError(w, http.StatusNotFound, "Сообщение не найдено")
			return
		}

		if r.Method != http.MethodGet && (owner != self.ID || locationSession(r) == "") {
			httpjson.WriteError(w, http.StatusForbidden, "Недоступно для этой сессии")
			return
		}
		if r.Method == http.MethodPost {
			if chatType != ChatTypeDirectSecret {
				var envelope struct {
					Type          string
					Live, Managed bool
				}
				text, err := h.cloud.Decrypt(originalCiphertext, originalNonce)
				if err != nil || json.Unmarshal([]byte(text), &envelope) != nil || envelope.Type != "location" || !envelope.Live || !envelope.Managed {
					httpjson.WriteError(w, http.StatusBadRequest, "Сообщение не содержит трансляцию геопозиции")
					return
				}
			}
			h.createLiveLocation(w, r, chatID, messageID, self.ID, chatType == ChatTypeDirectSecret)
			return
		}

		share, err := scanLiveLocation(h.chat.db.QueryRowContext(ctx, `SELECT `+liveLocationColumns+` FROM live_locations l
			JOIN chats c ON c.id=l.chat_id WHERE l.message_id=$1`, messageID))
		if err != nil {
			httpjson.WriteError(w, http.StatusNotFound, "Трансляция не найдена")
			return
		}
		switch r.Method {
		case http.MethodGet:
			h.viewLiveLocation(w, r, share)
		case http.MethodPatch, http.MethodPut:
			device := locationSession(r)
			if !share.Active || !share.allows(device) {
				httpjson.WriteError(w, http.StatusForbidden, "Это устройство не участвует в трансляции")
				return
			}
			var point livePoint
			if err := httpjson.Decode(r, &point); err != nil || !point.valid(share.Secret) {
				httpjson.WriteError(w, http.StatusBadRequest, "Некорректные координаты")
				return
			}
			if err := h.updateLivePoint(ctx, share.MessageID, device, point); err != nil {
				httpjson.WriteError(w, http.StatusConflict, "Не удалось обновить трансляцию")
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodDelete:
			_, err := h.chat.db.ExecContext(ctx, `UPDATE live_locations SET stopped_at=$1 WHERE message_id=$2 AND stopped_at IS NULL`,
				time.Now().UnixMilli(), messageID)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось остановить трансляцию")
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func (point livePoint) valid(secret bool) bool {
	if secret {
		return point.Lat == nil && point.Lng == nil && point.Nonce != "" && len(point.Nonce) <= 100 &&
			point.Ciphertext != "" && len(point.Ciphertext) <= 400
	}
	return point.Ciphertext == "" && point.Nonce == "" && point.Lat != nil && point.Lng != nil &&
		*point.Lat >= -90 && *point.Lat <= 90 && *point.Lng >= -180 && *point.Lng <= 180
}

func (h *Handlers) createLiveLocation(w http.ResponseWriter, r *http.Request, chatID, msgID, userID int64, secret bool) {
	ctx := r.Context()
	device := locationSession(r)
	var body struct {
		livePoint
		ExpiresAt   *int64   `json:"expiresAt"`
		Devices     []string `json:"devices"`
		AllDevices  bool     `json:"allDevices"`
		ShowDevices bool     `json:"showDevices"`
	}
	if err := httpjson.Decode(r, &body); err != nil || !body.livePoint.valid(secret) || len(body.Devices) > 100 ||
		body.ExpiresAt != nil && *body.ExpiresAt <= time.Now().UnixMilli() {
		httpjson.WriteError(w, http.StatusBadRequest, "Некорректные параметры трансляции")
		return
	}
	sessions, err := h.auth.ListSessions(userID)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось проверить устройства")
		return
	}
	allowed := []string{device}
	for _, session := range sessions {
		key := auth.SessionPublicID(session.ID)
		if key != device && slices.Contains(body.Devices, key) {
			allowed = append(allowed, key)
		}
	}
	if !body.AllDevices && len(body.Devices) <= 1 {
		allowed = allowed[:1]
	}
	encoded, _ := json.Marshal(allowed)
	payload, err := h.encryptLivePoint(body.livePoint)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить координаты")
		return
	}
	tx, err := h.chat.db.BeginTx(ctx, nil)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось создать трансляцию")
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO live_locations(message_id,chat_id,user_id,creator_device,allowed_devices,all_devices,show_devices,expires_at)
		VALUES($1,$2,$3,$4,$5,CASE WHEN $6 THEN 1 ELSE 0 END,CASE WHEN $7 THEN 1 ELSE 0 END,$8)`, msgID, chatID, userID, device, string(encoded), body.AllDevices,
		body.ShowDevices && (body.AllDevices || len(allowed) > 1), body.ExpiresAt); err != nil {
		httpjson.WriteError(w, http.StatusConflict, "Трансляция уже создана или сообщение недоступно")
		return
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO live_location_fixes (message_id,device_id,payload,updated_at)
		VALUES ($1,$2,$3,$4)`, msgID, device, payload, time.Now().UnixMilli()); err != nil || tx.Commit() != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить трансляцию")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) encryptLivePoint(point livePoint) ([]byte, error) {
	raw, err := json.Marshal(point)
	if err != nil {
		return nil, err
	}
	return h.cloud.EncryptBytes(raw)
}

func (h *Handlers) updateLivePoint(ctx context.Context, messageID int64, device string, point livePoint) error {
	raw, err := json.Marshal(point)
	if err != nil {
		return err
	}
	tx, err := h.chat.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var previous []byte
	err = tx.QueryRowContext(ctx, `SELECT payload FROM live_location_fixes WHERE message_id=$1 AND device_id=$2`, messageID, device).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if len(previous) > 0 {
		plain, err := h.cloud.DecryptBytes(previous)
		if err == nil && bytes.Equal(plain, raw) {
			return nil
		}
	}
	ciphertext, err := h.cloud.EncryptBytes(raw)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	res, err := tx.ExecContext(ctx, `INSERT INTO live_location_fixes(message_id,device_id,payload,updated_at)
		SELECT l.message_id, $1, $2, COALESCE((SELECT MAX(updated_at)+1 FROM live_location_fixes f WHERE f.message_id=l.message_id AND f.updated_at>= $3), $3) FROM live_locations l
		JOIN messages m ON m.id=l.message_id AND m.deleted_at IS NULL
		JOIN chat_members cm ON cm.chat_id=l.chat_id AND cm.user_id=l.user_id
		WHERE l.message_id=$4 AND l.stopped_at IS NULL AND (l.expires_at IS NULL OR l.expires_at>$5)
		ON CONFLICT(message_id,device_id) DO UPDATE SET payload=excluded.payload,updated_at=excluded.updated_at`,
		device, ciphertext, now, messageID, now)
	if err != nil {
		return err
	}
	if changed, err := res.RowsAffected(); err != nil || changed == 0 {
		return sql.ErrNoRows
	}
	return tx.Commit()
}

func (h *Handlers) viewLiveLocation(w http.ResponseWriter, r *http.Request, share liveLocation) {
	ctx := r.Context()
	count := "LIMIT 1"
	deviceKinds := make(map[string]string)
	if share.ShowDevices {
		count = ""
		if sessions, err := h.auth.ListSessions(share.UserID); err == nil {
			for _, session := range sessions {
				deviceKinds[auth.SessionPublicID(session.ID)] = auth.DeviceKind(session.UserAgent)
			}
		}
	}
	rows, err := h.chat.db.QueryContext(ctx, `SELECT f.payload,f.device_id,COALESCE(p.name,''),COALESCE(p.icon,'')
		FROM live_location_fixes f LEFT JOIN location_device_profiles p ON p.user_id=$1 AND p.device_id=f.device_id
		WHERE f.message_id=$2 ORDER BY f.updated_at DESC,f.device_id DESC `+count, share.UserID, share.MessageID)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось получить координаты")
		return
	}
	defer rows.Close()
	points := make([]livePointView, 0)
	for rows.Next() {
		var point livePointView
		var encrypted []byte
		var key string
		if err := rows.Scan(&encrypted, &key, &point.Name, &point.Icon); err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось получить координаты")
			return
		}
		raw, err := h.cloud.DecryptBytes(encrypted)
		if err != nil || json.Unmarshal(raw, &point.livePoint) != nil {
			continue
		}
		if share.ShowDevices {
			// Identifiers scoped to this share cannot link a session across messages.
			point.DeviceID = auth.SessionPublicID(strconv.FormatInt(share.MessageID, 10) + ":" + key)
			if point.Icon == "" {
				point.DeviceKind = deviceKinds[key]
			}
		} else {
			point.Name, point.Icon = "", ""
		}
		point.Latest = len(points) == 0
		points = append(points, point)
	}
	if err := rows.Err(); err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось получить координаты")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httpjson.Write(w, http.StatusOK, map[string]any{"active": share.Active, "showDevices": share.ShowDevices, "points": points})
}

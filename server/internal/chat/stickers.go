package chat

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/gif"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"p2pcalls/server/internal/httpjson"
)

const (
	defaultStickerCode  = "twemoji"
	maxStickerBytes     = 512 << 10
	maxStickerDimension = 512
)

//go:embed defaultstickers/*.png defaultstickers/LICENSE-GRAPHICS
var defaultStickerFiles embed.FS

type stickerItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Mime  string `json:"mime"`
}

type stickerPack struct {
	Code        string        `json:"code"`
	Title       string        `json:"title"`
	Installed   bool          `json:"installed"`
	Owned       bool          `json:"owned"`
	Attribution string        `json:"attribution,omitempty"`
	Stickers    []stickerItem `json:"stickers"`
}

var defaultStickerPack = stickerPack{
	Code: defaultStickerCode, Title: "Twemoji", Installed: true, Attribution: "Twemoji © Twitter, Inc. and other contributors · CC BY 4.0",
	Stickers: []stickerItem{
		{"1f44d", "👍", "image/png"}, {"1f389", "🎉", "image/png"}, {"1f602", "😂", "image/png"},
		{"1f642", "🙂", "image/png"}, {"1f680", "🚀", "image/png"}, {"2764", "❤️", "image/png"},
	},
}

func (h *Handlers) registerStickers(mux *http.ServeMux, auth func(http.HandlerFunc) http.HandlerFunc, user UserContextFunc) {
	mux.HandleFunc("GET /api/sticker-packs", auth(h.listStickerPacks(user)))
	mux.HandleFunc("POST /api/sticker-packs", auth(h.createStickerPack(user)))
	mux.HandleFunc("GET /api/sticker-packs/{pack}", auth(h.getStickerPack(user)))
	mux.HandleFunc("PUT /api/sticker-packs/{pack}/installed", auth(h.installStickerPack(user)))
	mux.HandleFunc("POST /api/sticker-packs/{pack}/stickers", auth(h.uploadSticker(user)))
	mux.HandleFunc("GET /api/sticker-packs/{pack}/stickers/{sticker}", auth(h.getSticker))
	mux.HandleFunc("DELETE /api/sticker-packs/{pack}/stickers/{sticker}", auth(h.deleteSticker(user)))
}

func (h *Handlers) lookupStickerPack(code string, userID int64) (stickerPack, error) {
	if code == defaultStickerCode {
		return defaultStickerPack, nil
	}
	p := stickerPack{Code: code, Stickers: []stickerItem{}}
	err := h.chat.db.QueryRow(`SELECT title,owner_id=$1,
		owner_id=$2 OR EXISTS(SELECT 1 FROM sticker_pack_members WHERE user_id=$3 AND pack_code=code)
		FROM sticker_packs WHERE code=$4`, userID, userID, userID, code).Scan(&p.Title, &p.Owned, &p.Installed)
	if err != nil {
		return p, err
	}
	rows, err := h.chat.db.Query(`SELECT id,label,mime FROM stickers WHERE pack_code=$1 ORDER BY id`, code)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var item stickerItem
		if err := rows.Scan(&item.ID, &item.Label, &item.Mime); err != nil {
			return p, err
		}
		p.Stickers = append(p.Stickers, item)
	}
	return p, rows.Err()
}

func writePackError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		httpjson.WriteError(w, http.StatusNotFound, "sticker pack not found")
	} else {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not load sticker pack")
	}
}

func (h *Handlers) listStickerPacks(user UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := user(r)
		rows, err := h.chat.db.Query(`SELECT code FROM sticker_packs WHERE owner_id=$1 OR
			code IN (SELECT pack_code FROM sticker_pack_members WHERE user_id=$2) ORDER BY title,code`, self.ID, self.ID)
		if err != nil {
			writePackError(w, err)
			return
		}
		var codes []string
		for rows.Next() {
			var code string
			if err = rows.Scan(&code); err != nil {
				break
			}
			codes = append(codes, code)
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
		if err != nil {
			writePackError(w, err)
			return
		}
		packs := []stickerPack{defaultStickerPack}
		for _, code := range codes {
			pack, err := h.lookupStickerPack(code, self.ID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				writePackError(w, err)
				return
			}
			packs = append(packs, pack)
		}
		httpjson.Write(w, http.StatusOK, packs)
	}
}

func (h *Handlers) createStickerPack(user UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		self := user(r)
		var body struct {
			Title string `json:"title"`
		}
		if err := httpjson.Decode(r, &body); err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid sticker pack")
			return
		}
		title := strings.TrimSpace(body.Title)
		if title == "" || utf8.RuneCountInString(title) > 60 {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid title")
			return
		}
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			writePackError(w, err)
			return
		}
		code := hex.EncodeToString(random[:])
		result, err := h.chat.db.Exec(`INSERT INTO sticker_packs(code,owner_id,title)
			SELECT $1,$2,$3 WHERE (SELECT COUNT(*) FROM sticker_packs WHERE owner_id=$4)<10`, code, self.ID, title, self.ID)
		if err != nil {
			writePackError(w, err)
			return
		}
		if count, _ := result.RowsAffected(); count == 0 {
			httpjson.WriteError(w, http.StatusConflict, "maximum 10 owned sticker packs")
			return
		}
		httpjson.Write(w, http.StatusCreated, stickerPack{Code: code, Title: title, Installed: true, Owned: true, Stickers: []stickerItem{}})
	}
}

func (h *Handlers) getStickerPack(user UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pack, err := h.lookupStickerPack(r.PathValue("pack"), user(r).ID)
		if err != nil {
			writePackError(w, err)
			return
		}
		httpjson.Write(w, http.StatusOK, pack)
	}
}

func (h *Handlers) installStickerPack(user UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		code := r.PathValue("pack")
		self := user(r)
		var body struct {
			Installed bool `json:"installed"`
		}
		if err := httpjson.Decode(r, &body); err != nil {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid sticker pack request")
			return
		}
		pack, err := h.lookupStickerPack(code, self.ID)
		if err != nil {
			writePackError(w, err)
			return
		}
		if code != defaultStickerCode && !pack.Owned {
			if body.Installed {
				_, err = h.chat.db.Exec(`INSERT INTO sticker_pack_members(user_id,pack_code) VALUES ($1,$2) ON CONFLICT DO NOTHING`, self.ID, code)
			} else {
				_, err = h.chat.db.Exec(`DELETE FROM sticker_pack_members WHERE user_id=$1 AND pack_code=$2`, self.ID, code)
			}
			if err != nil {
				writePackError(w, err)
				return
			}
			pack.Installed = body.Installed
		}
		httpjson.Write(w, http.StatusOK, pack)
	}
}

func stickerImageMime(raw []byte) string {
	if config, err := png.DecodeConfig(bytes.NewReader(raw)); err == nil {
		if config.Width > 0 && config.Height > 0 && config.Width <= maxStickerDimension && config.Height <= maxStickerDimension {
			return "image/png"
		}
		return ""
	}
	if config, err := gif.DecodeConfig(bytes.NewReader(raw)); err == nil {
		if config.Width > 0 && config.Height > 0 && config.Width <= maxStickerDimension && config.Height <= maxStickerDimension {
			return "image/gif"
		}
		return ""
	}
	if len(raw) < 30 || string(raw[:4]) != "RIFF" || string(raw[8:12]) != "WEBP" || int(binary.LittleEndian.Uint32(raw[4:8]))+8 != len(raw) {
		return ""
	}
	chunk := raw[20:]
	chunkSize := int(binary.LittleEndian.Uint32(raw[16:20]))
	if chunkSize > len(chunk) {
		return ""
	}
	var width, height uint32
	switch string(raw[12:16]) {
	case "VP8X":
		if chunkSize != 10 {
			return ""
		}
		width = 1 + uint32(chunk[4]) + (uint32(chunk[5]) << 8) + (uint32(chunk[6]) << 16)
		height = 1 + uint32(chunk[7]) + (uint32(chunk[8]) << 8) + (uint32(chunk[9]) << 16)
	case "VP8L":
		if chunkSize < 5 || chunk[0] != 0x2f {
			return ""
		}
		bits := binary.LittleEndian.Uint32(chunk[1:5])
		width = 1 + (bits & 0x3fff)
		height = 1 + ((bits >> 14) & 0x3fff)
	case "VP8 ":
		if chunkSize < 10 || !bytes.Equal(chunk[3:6], []byte{0x9d, 0x01, 0x2a}) {
			return ""
		}
		width = uint32(binary.LittleEndian.Uint16(chunk[6:8]) & 0x3fff)
		height = uint32(binary.LittleEndian.Uint16(chunk[8:10]) & 0x3fff)
	}
	if width > 0 && height > 0 && width <= maxStickerDimension && height <= maxStickerDimension {
		return "image/webp"
	}
	return ""
}

func validTGS(raw []byte) bool {
	if len(raw) > 64<<10 {
		return false
	}
	reader, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	defer reader.Close()
	decoded, err := io.ReadAll(io.LimitReader(reader, (1<<20)+1))
	if err != nil || len(decoded) > 1<<20 {
		return false
	}
	var info struct {
		Width     int               `json:"w"`
		Height    int               `json:"h"`
		FrameRate float64           `json:"fr"`
		Start     float64           `json:"ip"`
		End       float64           `json:"op"`
		Layers    []json.RawMessage `json:"layers"`
	}
	return json.Unmarshal(decoded, &info) == nil && info.Width == 512 && info.Height == 512 &&
		info.FrameRate >= 1 && info.FrameRate <= 60 && info.Start >= 0 && info.End > info.Start &&
		(info.End-info.Start)/info.FrameRate <= 3 && len(info.Layers) > 0 && len(info.Layers) <= 100
}

func (h *Handlers) uploadSticker(user UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		code := r.PathValue("pack")
		pack, err := h.lookupStickerPack(code, user(r).ID)
		if err != nil {
			writePackError(w, err)
			return
		}
		if !pack.Owned {
			httpjson.WriteError(w, http.StatusForbidden, "only pack owners can add stickers")
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxStickerBytes))
		if err != nil {
			httpjson.WriteError(w, http.StatusRequestEntityTooLarge, "sticker exceeds 512 KB")
			return
		}
		mime := stickerImageMime(raw)
		if mime == "" && validTGS(raw) {
			mime = "application/x-tgsticker"
		}
		if mime == "" {
			httpjson.WriteError(w, http.StatusUnsupportedMediaType, "expected a PNG, GIF, WebP or TGS sticker within 512 × 512")
			return
		}
		label := strings.TrimSpace(r.URL.Query().Get("label"))
		if label == "" {
			label = "Стикер"
		}
		if utf8.RuneCountInString(label) > 60 {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid sticker label")
			return
		}
		var id int64
		err = h.chat.db.QueryRow(`INSERT INTO stickers(pack_code,label,mime,data)
			SELECT $1,$2,$3,$4 WHERE (SELECT COUNT(*) FROM stickers WHERE pack_code=$5)<32 RETURNING id`, code, label, mime, raw, code).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			httpjson.WriteError(w, http.StatusConflict, "maximum 32 stickers per pack")
			return
		}
		if err != nil {
			writePackError(w, err)
			return
		}
		httpjson.Write(w, http.StatusCreated, stickerItem{ID: strconv.FormatInt(id, 10), Label: label, Mime: mime})
	}
}

func (h *Handlers) getSticker(w http.ResponseWriter, r *http.Request) {
	code, id := r.PathValue("pack"), r.PathValue("sticker")
	var raw []byte
	var mime string
	if code == defaultStickerCode {
		for _, item := range defaultStickerPack.Stickers {
			if item.ID == id {
				raw, _ = defaultStickerFiles.ReadFile("defaultstickers/" + id + ".png")
				mime = item.Mime
				break
			}
		}
		if len(raw) == 0 {
			writePackError(w, sql.ErrNoRows)
			return
		}
	} else {
		parsed, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			writePackError(w, sql.ErrNoRows)
			return
		}
		err = h.chat.db.QueryRow(`SELECT mime,data FROM stickers WHERE pack_code=$1 AND id=$2`, code, parsed).Scan(&mime, &raw)
		if err != nil {
			writePackError(w, err)
			return
		}
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(raw)
}

func (h *Handlers) deleteSticker(user UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("sticker"), 10, 64)
		if err != nil {
			writePackError(w, sql.ErrNoRows)
			return
		}
		res, err := h.chat.db.Exec(`DELETE FROM stickers WHERE id=$1 AND pack_code IN
			(SELECT code FROM sticker_packs WHERE code=$2 AND owner_id=$3)`, id, r.PathValue("pack"), user(r).ID)
		if err != nil {
			writePackError(w, err)
			return
		}
		if count, _ := res.RowsAffected(); count == 0 {
			writePackError(w, sql.ErrNoRows)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

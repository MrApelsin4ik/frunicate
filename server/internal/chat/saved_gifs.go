package chat

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"image/gif"
	"io"
	"net/http"
	"strconv"
	"strings"

	"p2pcalls/server/internal/httpjson"
)

const (
	maxSavedGIFBytes   = 12 << 20
	maxGIFLibraryBytes = 100 << 20
	maxSavedGIFCount   = 100
)

type savedGIF struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Credit string `json:"credit,omitempty"`
}

func (h *Handlers) savedGIFs(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := currentUser(r).ID
		switch r.Method {
		case http.MethodGet:
			rows, err := h.chat.db.QueryContext(r.Context(), `SELECT id, name, credit FROM saved_gifs WHERE user_id = $1 ORDER BY id DESC`, user)
			if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить GIF")
				return
			}
			defer rows.Close()
			items := make([]savedGIF, 0)
			for rows.Next() {
				var item savedGIF
				if err := rows.Scan(&item.ID, &item.Name, &item.Credit); err != nil {
					httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить GIF")
					return
				}
				items = append(items, item)
			}
			if err := rows.Err(); err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить GIF")
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			httpjson.Write(w, http.StatusOK, items)
		case http.MethodPost:
			h.saveGIF(w, r, user)
		}
	}
}

func (h *Handlers) saveGIF(w http.ResponseWriter, r *http.Request, user int64) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSavedGIFBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpjson.WriteError(w, http.StatusRequestEntityTooLarge, "GIF больше 12 МБ")
			return
		}
		httpjson.WriteError(w, http.StatusBadRequest, "Не удалось прочитать GIF")
		return
	}
	if config, err := gif.DecodeConfig(bytes.NewReader(body)); err != nil || config.Width == 0 || config.Height == 0 || config.Width > 4096 || config.Height > 4096 {
		httpjson.WriteError(w, http.StatusBadRequest, "Выберите GIF размером до 4096 × 4096")
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		name = "GIF"
	}
	credit := strings.TrimSpace(r.URL.Query().Get("credit"))
	if len([]rune(name)) > 200 || len([]rune(credit)) > 1000 {
		httpjson.WriteError(w, http.StatusBadRequest, "Слишком длинное название или описание GIF")
		return
	}
	hash := sha256.Sum256(body)
	ciphertext, err := h.cloud.EncryptBytes(body)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить GIF")
		return
	}

	tx, err := h.chat.db.BeginTx(r.Context(), nil)
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить GIF")
		return
	}
	defer tx.Rollback()

	var item savedGIF
	err = tx.QueryRowContext(r.Context(), `SELECT id, name, credit FROM saved_gifs WHERE user_id = $1 AND content_hash = $2`, user, hash[:]).
		Scan(&item.ID, &item.Name, &item.Credit)
	if err == nil {
		httpjson.Write(w, http.StatusOK, item)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить GIF")
		return
	}
	var count, size int
	if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*), COALESCE(SUM(length(ciphertext)), 0) FROM saved_gifs WHERE user_id = $1`, user).Scan(&count, &size); err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить GIF")
		return
	}
	if count >= maxSavedGIFCount || size+len(ciphertext) > maxGIFLibraryBytes {
		httpjson.WriteError(w, http.StatusConflict, "В коллекции GIF закончилось место")
		return
	}
	item.Name, item.Credit = name, credit
	err = tx.QueryRowContext(r.Context(), `INSERT INTO saved_gifs (user_id, name, credit, content_hash, ciphertext)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`, user, name, credit, hash[:], ciphertext).Scan(&item.ID)
	if err != nil || tx.Commit() != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить GIF")
		return
	}
	httpjson.Write(w, http.StatusCreated, item)
}

func (h *Handlers) savedGIFFile(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			httpjson.WriteError(w, http.StatusNotFound, "GIF не найден")
			return
		}
		user := currentUser(r).ID
		if r.Method == http.MethodDelete {
			if _, err := h.chat.db.ExecContext(r.Context(), `DELETE FROM saved_gifs WHERE user_id = $1 AND id = $2`, user, id); err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось удалить GIF")
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var ciphertext []byte
		err = h.chat.db.QueryRowContext(r.Context(), `SELECT ciphertext FROM saved_gifs WHERE user_id = $1 AND id = $2`, user, id).Scan(&ciphertext)
		if errors.Is(err, sql.ErrNoRows) {
			httpjson.WriteError(w, http.StatusNotFound, "GIF не найден")
			return
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить GIF")
			return
		}
		body, err := h.cloud.DecryptBytes(ciphertext)
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось загрузить GIF")
			return
		}
		w.Header().Set("Content-Type", "image/gif")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(body)
	}
}

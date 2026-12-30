package admin

import (
	"errors"
	"net/http"

	"p2pcalls/server/internal/httpjson"
	"p2pcalls/server/internal/storagequota"
)

func (h *Handlers) getStorageQuota(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	httpjson.Write(w, http.StatusOK, h.quota.Settings())
}

func (h *Handlers) setStorageQuota(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	var req struct {
		Enabled  *bool `json:"enabled"`
		LimitMiB int64 `json:"limitMiB"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := httpjson.Decode(r, &req); err != nil || req.Enabled == nil {
		httpjson.WriteError(w, http.StatusBadRequest, "Проверьте состояние квоты и лимит в МиБ")
		return
	}
	settings := storagequota.Settings{Enabled: *req.Enabled, LimitMiB: req.LimitMiB}
	if err := h.quota.SetSettings(settings); err != nil {
		if errors.Is(err, storagequota.ErrInvalidSettings) {
			httpjson.WriteError(w, http.StatusBadRequest, err.Error())
		} else {
			httpjson.WriteError(w, http.StatusInternalServerError, "Не удалось сохранить квоту")
		}
		return
	}
	httpjson.Write(w, http.StatusOK, settings)
}

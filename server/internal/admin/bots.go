// Bot account management (H30) -- admin-only, mirrors the invite-link
// endpoints in shape. Creating or regenerating a token is the only time
// the token is ever returned to a client; it's not retrievable afterwards
// (auth.Service never reads bot_token back except to match it).
package admin

import (
	"net/http"
	"strconv"
	"strings"

	"p2pcalls/server/internal/httpjson"
)

type createBotRequest struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

func (h *Handlers) createBot(w http.ResponseWriter, r *http.Request) {
	var req createBotRequest
	if err := httpjson.Decode(r, &req); err != nil || strings.TrimSpace(req.Username) == "" {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	bot, token, err := h.auth.CreateBot(strings.TrimSpace(req.Username), strings.TrimSpace(req.DisplayName))
	if err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	httpjson.Write(w, http.StatusCreated, map[string]any{
		"id": bot.ID, "username": bot.Username, "displayName": bot.DisplayName, "createdAt": bot.CreatedAt, "token": token,
	})
}

func (h *Handlers) listBots(w http.ResponseWriter, r *http.Request) {
	bots, err := h.auth.ListBots()
	if err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	views := make([]map[string]any, len(bots))
	for i, b := range bots {
		views[i] = map[string]any{
			"id": b.ID, "username": b.Username, "displayName": b.DisplayName, "createdAt": b.CreatedAt,
		}
	}
	httpjson.Write(w, http.StatusOK, views)
}

func (h *Handlers) deleteBot(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid bot id")
		return
	}
	if err := h.auth.DeleteBot(id); err != nil {
		httpjson.WriteError(w, http.StatusInternalServerError, "could not delete bot")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handlers) regenerateBotToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "invalid bot id")
		return
	}
	token, err := h.auth.RegenerateBotToken(id)
	if err != nil {
		httpjson.WriteError(w, http.StatusNotFound, "bot not found")
		return
	}
	httpjson.Write(w, http.StatusOK, map[string]any{"token": token})
}

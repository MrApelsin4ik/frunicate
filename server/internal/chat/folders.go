package chat

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"p2pcalls/server/internal/httpjson"
)

var folderID = regexp.MustCompile(`^f[a-z0-9]{1,39}$`)

type customFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	} `json:"icon"`
	ChatIDs         []int64 `json:"chatIds"`
	ExcludedChatIDs []int64 `json:"excludedChatIds,omitempty"`
	Include         string  `json:"include,omitempty"`
	UnreadOnly      bool    `json:"unreadOnly,omitempty"`
}

func validFolder(folder customFolder) bool {
	if !folderID.MatchString(folder.ID) || strings.TrimSpace(folder.Name) == "" ||
		utf8.RuneCountInString(folder.Name) > 60 || len(folder.ChatIDs) > 1000 || len(folder.ExcludedChatIDs) > 1000 ||
		!slices.Contains([]string{"", "all", "direct", "group", "channel", "conference"}, folder.Include) {
		return false
	}
	switch folder.Icon.Type {
	case "preset":
		return slices.Contains([]string{"grid", "star", "flame", "bookmark", "users", "person", "chat", "megaphone"}, folder.Icon.Value)
	case "emoji":
		return folder.Icon.Value != "" && utf8.RuneCountInString(folder.Icon.Value) <= 16
	case "image":
		value, ok := strings.CutPrefix(folder.Icon.Value, "data:image/jpeg;base64,")
		if !ok || len(value) > 32768 {
			return false
		}
		decoded, err := base64.StdEncoding.DecodeString(value)
		return err == nil && len(decoded) > 3 && decoded[0] == 0xff && decoded[1] == 0xd8 && decoded[2] == 0xff
	}
	return false
}

func (h *Handlers) customFolders(currentUser UserContextFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := currentUser(r).ID
		if r.Method == http.MethodGet {
			var data string
			err := h.chat.db.QueryRowContext(r.Context(), "SELECT folders FROM chat_folder_preferences WHERE user_id=$1", userID).Scan(&data)
			if errors.Is(err, sql.ErrNoRows) {
				httpjson.Write(w, http.StatusOK, nil)
			} else if err != nil {
				httpjson.WriteError(w, http.StatusInternalServerError, "could not load folders")
			} else {
				httpjson.Write(w, http.StatusOK, json.RawMessage(data))
			}
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		var folders []customFolder
		if err := httpjson.Decode(r, &folders); err != nil || folders == nil || len(folders) > 24 {
			httpjson.WriteError(w, http.StatusBadRequest, "invalid folder list")
			return
		}
		ids := make(map[string]bool)
		for _, folder := range folders {
			if !validFolder(folder) || ids[folder.ID] {
				httpjson.WriteError(w, http.StatusBadRequest, "invalid folder")
				return
			}
			ids[folder.ID] = true
		}
		data, err := json.Marshal(folders)
		if err == nil {
			_, err = h.chat.db.ExecContext(r.Context(), `INSERT INTO chat_folder_preferences (user_id, folders)
				VALUES ($1,$2) ON CONFLICT (user_id) DO UPDATE SET folders=excluded.folders`, userID, string(data))
		}
		if err != nil {
			httpjson.WriteError(w, http.StatusInternalServerError, "could not save folders")
			return
		}
		h.presence.Push(currentUser(r).Username, map[string]string{"type": "chat-folders-changed"})
		w.WriteHeader(http.StatusNoContent)
	}
}

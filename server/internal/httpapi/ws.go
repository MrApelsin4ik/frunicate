package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"github.com/coder/websocket"

	"p2pcalls/server/internal/signaling"
)

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	user := userFromContext(r)

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}

	identity := signaling.Identity{ID: user.ID, Username: user.Username, DisplayName: user.DisplayName, Avatar: user.Avatar, Session: sessionBinding(r)}
	s.hub.Handle(r.Context(), conn, identity, s.participantICE, s.chat.AuthorizeCallRoom, s.chat.ConnectCallRoom, s.chatHandlers.FinishDisconnectedCall)
}

func sessionBinding(r *http.Request) string {
	hash := sha256.Sum256([]byte(currentSessionID(r)))
	return hex.EncodeToString(hash[:])
}

package signaling

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/coder/websocket"
)

func writeJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("marshal message: %w", err)
	}
	return conn.Write(ctx, websocket.MessageText, b)
}

func readJSON[T any](ctx context.Context, conn *websocket.Conn) (T, error) {
	var zero T
	_, b, err := conn.Read(ctx)
	if err != nil {
		return zero, err
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return zero, fmt.Errorf("unmarshal message: %w", err)
	}
	return v, nil
}

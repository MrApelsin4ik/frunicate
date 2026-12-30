package androidpush

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"p2pcalls/server/internal/db"
)

func TestMessageTargetsAndOpaquePayload(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "frunicate.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = database.Exec(`
		INSERT INTO users(id,username,password_hash,display_name,created_at) VALUES
		 (1,'owner','fixture','Owner',1),(2,'other','fixture','Other',1);
		INSERT INTO sessions(id,user_id,created_at,expires_at) VALUES
		 ('active',1,1,4102444800),('expired',1,1,1),('other',2,1,4102444800);
		INSERT INTO chats(id,type,created_at) VALUES (10,'group',1);
		INSERT INTO chat_members(chat_id,user_id,role,joined_at) VALUES (10,1,'owner',1);`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	service := &Service{db: database}
	for _, session := range []string{"active", "expired", "other"} {
		if err := service.Register(ctx, session, "fixture-mobile-token-"+session); err != nil {
			t.Fatal(err)
		}
	}
	event := Event{Username: "owner", Kind: "message", ChatID: 10}
	tokens, err := service.targets(ctx, event)
	if err != nil || !reflect.DeepEqual(tokens, []string{"fixture-mobile-token-active"}) {
		t.Fatalf("eligible notification tokens: %v, error: %v", tokens, err)
	}
	if _, err := database.Exec(`UPDATE chat_members SET muted_until=-1 WHERE user_id=1`); err != nil {
		t.Fatal(err)
	}
	if tokens, err := service.targets(ctx, event); err != nil || len(tokens) != 0 {
		t.Fatalf("muted chat received an alert: %v, %v", tokens, err)
	}
	if _, err := database.Exec(`DELETE FROM sessions WHERE id='active'`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM android_push_tokens WHERE session_id='active'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("session revocation left a device token: %d, %v", count, err)
	}

	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Message struct {
				Data map[string]string `json:"data"`
			} `json:"message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		want := map[string]string{"kind": "message", "chat": "10"}
		if !reflect.DeepEqual(payload.Message.Data, want) {
			t.Errorf("unexpected fields sent to FCM: %v", payload.Message.Data)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer sink.Close()
	service.client, service.endpoint = sink.Client(), sink.URL
	if err := service.send(ctx, "fixture-mobile-token-active", event, time.Minute); err != nil {
		t.Fatal(err)
	}
}

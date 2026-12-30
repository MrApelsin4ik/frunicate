package chat

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"p2pcalls/server/internal/db"
)

func TestSweepDetachedKeepsLiveReferences(t *testing.T) {
	dir := t.TempDir()
	database, err := db.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store, err := NewAttachmentStore(database, filepath.Join(dir, "attachments"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`
		INSERT INTO users (id, username, password_hash, display_name, created_at) VALUES (1,'fixture','unused','Fixture',1);
		INSERT INTO chats (id,type,created_at) VALUES (1,'saved',1);
		INSERT INTO messages (id,chat_id,sender_id,recipient_id,ciphertext,nonce,created_at)
			VALUES (2,1,1,1,'unused','unused',1);
		INSERT INTO attachments (id,chat_id,sender_id,recipient_id,size,created_at,published_message_id)
			VALUES (1,1,1,1,1,1,2), (2,1,1,1,1,1,99), (3,1,1,1,1,1,NULL), (4,1,1,1,1,1,0);
		INSERT INTO attachment_message_refs (attachment_id,message_id) VALUES (1,2);`)
	if err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 4; id++ {
		if err := os.WriteFile(store.path(id), []byte{1}, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SweepDetached(time.Now()); err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 4; id++ {
		att, err := store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		_, fileErr := os.Stat(store.path(id))
		if id == 2 {
			if att != nil || !os.IsNotExist(fileErr) {
				t.Fatalf("detached attachment persisted: row=%v, stat=%v", att, fileErr)
			}
		} else if att == nil || fileErr != nil {
			t.Fatalf("attachment %d with a live or unpublished reference was removed", id)
		}
	}
}

package chat

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"p2pcalls/server/internal/storagequota"
)

type Attachment struct {
	ID          int64
	ChatID      sql.NullInt64
	SenderID    int64
	RecipientID int64
	Size        int64
	PlainSize   int64
	Pending     bool
	CreatedAt   time.Time
}

// AttachmentStore holds encrypted file bodies on disk and metadata in
// the database. Cloud bodies use the server key; secret bodies are opaque.
type AttachmentStore struct {
	db    *sql.DB
	dir   string
	locks [64]sync.Mutex
	quota *storagequota.Quota
	cloud *CloudCipher
}

func (a *AttachmentStore) UseQuota(quota *storagequota.Quota) {
	a.quota = quota
}

func NewAttachmentStore(db *sql.DB, dir string, cloud *CloudCipher) (*AttachmentStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create attachments dir: %w", err)
	}
	store := &AttachmentStore{db: db, dir: dir, cloud: cloud}
	if err := store.cleanupStagedFiles(); err != nil {
		return nil, fmt.Errorf("recover attachment staging files: %w", err)
	}
	return store, nil
}

func (a *AttachmentStore) path(id int64) string {
	return filepath.Join(a.dir, strconv.FormatInt(id, 10)+".bin")
}

func (a *AttachmentStore) uploadPath(id int64) string {
	return filepath.Join(a.dir, strconv.FormatInt(id, 10)+".upload")
}

var errAttachmentTooLarge = errors.New("attachment exceeds its size limit")
var errEmptyAttachment = errors.New("attachment is empty")
var errTooManyUploads = errors.New("Слишком много незавершённых загрузок")

func (a *AttachmentStore) lock(id int64) func() {
	mutex := &a.locks[uint64(id)%uint64(len(a.locks))]
	mutex.Lock()
	return mutex.Unlock
}

// Save streams r to disk and records its size once fully written -- r
// should already be wrapped (by the caller) in an http.MaxBytesReader so an
// oversized upload is rejected mid-stream rather than after writing it all.
// chatID identifies which chat this attachment belongs to, which is what
// downloadAttachment uses to decide whether the bytes on disk are raw
// client-side ciphertext (secret chat) or need server-side CloudCipher
// decryption (cloud chat).
func (a *AttachmentStore) Save(chatID, senderID, recipientID int64, cloud bool, r io.Reader, expected int64) (*Attachment, error) {
	now := time.Now()
	var id int64
	if err := a.db.QueryRow(
		`INSERT INTO attachments (chat_id, sender_id, recipient_id, size, created_at, pending, published_message_id)
		 VALUES ($1, $2, $3, 0, $4, 1, CASE WHEN $5 THEN NULL ELSE 0 END) RETURNING id`,
		chatID, senderID, recipientID, now.Unix(), cloud,
	).Scan(&id); err != nil {
		return nil, fmt.Errorf("insert attachment: %w", err)
	}

	defer a.lock(id)()
	f, err := os.OpenFile(a.path(id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_, _ = a.db.Exec(`DELETE FROM attachments WHERE id = $1`, id)
		return nil, fmt.Errorf("create attachment file: %w", err)
	}
	var n int64
	var copyErr error
	plainSize := int64(-1)
	if cloud {
		n, copyErr = a.cloud.writeAttachment(f, r, id, 0, true)
		plainSize = n
	} else {
		n, copyErr = io.Copy(f, r)
	}
	if copyErr == nil && expected >= 0 && n != expected {
		copyErr = io.ErrUnexpectedEOF
	}
	if copyErr == nil {
		copyErr = f.Sync()
	}
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil || n == 0 {
		_ = os.Remove(a.path(id))
		_, _ = a.db.Exec(`DELETE FROM attachments WHERE id = $1`, id)
		if copyErr != nil {
			return nil, fmt.Errorf("write attachment: %w", copyErr)
		}
		if closeErr == nil {
			return nil, errEmptyAttachment
		}
		return nil, fmt.Errorf("write attachment: %w", closeErr)
	}
	saved, err := a.Finalize(id, plainSize)
	if err != nil {
		_ = a.Delete(id)
		return nil, fmt.Errorf("update attachment size: %w", err)
	}
	return saved, nil
}

// Init starts a chunked upload: it inserts the same kind of pending row
// Save does, but returns the id immediately instead of writing a body, so
// the caller can stream ordered chunks onto it with AppendChunk before
// sealing it with Finalize (see chat.Handlers.uploadAttachmentChunk).
func (a *AttachmentStore) Init(chatID, senderID, recipientID int64, cloud bool) (int64, error) {
	_, release, err := a.quota.Reserve(senderID, 1, true)
	if err != nil {
		return 0, err
	}
	release()
	var id int64
	err = a.db.QueryRow(
		`INSERT INTO attachments (chat_id,sender_id,recipient_id,size,created_at,pending,published_message_id,plain_size)
		  SELECT $1,$2,$3,0,$4,1,CASE WHEN $5 THEN NULL ELSE 0 END,CASE WHEN $5 THEN 0 ELSE -1 END
		  WHERE (SELECT COUNT(*) FROM attachments WHERE sender_id=$2 AND pending=1)<16
		  RETURNING id`,
		chatID, senderID, recipientID, time.Now().Unix(), cloud,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errTooManyUploads
	}
	if err != nil {
		return 0, fmt.Errorf("insert attachment: %w", err)
	}
	f, err := os.OpenFile(a.uploadPath(id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_, _ = a.db.Exec(`DELETE FROM attachments WHERE id = $1`, id)
		return 0, fmt.Errorf("create attachment file: %w", err)
	}
	_ = f.Close()
	return id, nil
}

// AppendChunk commits the file length and plaintext offset together. On
// restart recovery discards any tail written after the last committed chunk.
func (a *AttachmentStore) AppendChunk(att *Attachment, r io.Reader, expected int64) error {
	f, err := os.OpenFile(a.uploadPath(att.ID), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() != att.Size {
		return errors.New("staged attachment size mismatch")
	}
	var written int64
	plainSize := att.PlainSize
	if plainSize >= 0 {
		written, err = a.cloud.writeAttachment(f, r, att.ID, plainSize, plainSize == 0)
		plainSize += written
	} else {
		written, err = io.Copy(f, r)
	}
	if err == nil && expected >= 0 && written != expected {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return errors.Join(err, f.Truncate(att.Size))
	}
	if written == 0 {
		return errEmptyAttachment
	}
	if err := f.Sync(); err != nil {
		return errors.Join(err, f.Truncate(att.Size))
	}
	result, err := f.Stat()
	if err != nil {
		return errors.Join(err, f.Truncate(att.Size))
	}
	if err := a.setStagedSize(att.ID, result.Size(), plainSize); err != nil {
		return errors.Join(err, f.Truncate(att.Size))
	}
	return nil
}

func (a *AttachmentStore) setStagedSize(id, size, plainSize int64) error {
	result, err := a.db.Exec(`UPDATE attachments SET size=$1, plain_size=$2 WHERE id=$3 AND pending=1`, size, plainSize, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return sql.ErrNoRows
	}
	return err
}

func (a *AttachmentStore) linkStagedFile(id int64) error {
	err := os.Link(a.uploadPath(id), a.path(id))
	if errors.Is(err, os.ErrExist) {
		stage, stageErr := os.Stat(a.uploadPath(id))
		final, finalErr := os.Stat(a.path(id))
		if stageErr == nil && finalErr == nil && os.SameFile(stage, final) {
			return nil
		}
	}
	return err
}

func (a *AttachmentStore) syncDir() error {
	dir, err := os.Open(a.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// A retry always reads staged bytes until the metadata commits.
func (a *AttachmentStore) Finalize(id, plainSize int64) (*Attachment, error) {
	info, err := os.Stat(a.path(id))
	if err != nil {
		return nil, err
	}
	if err := a.syncDir(); err != nil {
		return nil, err
	}
	result, err := a.db.Exec(`UPDATE attachments SET size = $1, plain_size = $2, pending = 0 WHERE id = $3 AND pending = 1`, info.Size(), plainSize, id)
	if err != nil {
		return nil, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, sql.ErrNoRows
	}
	_ = os.Remove(a.uploadPath(id))
	attachment, err := a.Get(id)
	if attachment == nil && err == nil {
		return nil, sql.ErrNoRows
	}
	return attachment, err
}

func (a *AttachmentStore) Delete(id int64) error {
	if err := a.removeFiles(id); err != nil {
		return err
	}
	_, err := a.db.Exec(`DELETE FROM attachments WHERE id = $1`, id)
	return err
}

func (a *AttachmentStore) removeFiles(id int64) error {
	for _, path := range []string{a.uploadPath(id), a.path(id)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Get returns the attachment's metadata, or nil if it doesn't exist --
// callers must check SenderID/RecipientID against the requester before
// calling Open, this alone is not an authorization check.
func (a *AttachmentStore) Get(id int64) (*Attachment, error) {
	row := a.db.QueryRow(`SELECT id, chat_id, sender_id, recipient_id, size, created_at, pending, plain_size FROM attachments WHERE id = $1`, id)
	var att Attachment
	var createdAt int64
	err := row.Scan(&att.ID, &att.ChatID, &att.SenderID, &att.RecipientID, &att.Size, &createdAt, &att.Pending, &att.PlainSize)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup attachment: %w", err)
	}
	att.CreatedAt = time.Unix(createdAt, 0)
	return &att, nil
}

func (a *AttachmentStore) Open(id int64) (*os.File, error) {
	return os.Open(a.path(id))
}

// DeleteByChat removes every attachment (disk file and DB row) belonging to
// chatID -- used when clearing or deleting a chat, so its files don't
// linger as orphaned ciphertext once the messages that referenced them are
// gone.
func (a *AttachmentStore) DeleteByChat(chatID int64) error {
	rows, err := a.db.Query(`SELECT id FROM attachments WHERE chat_id = $1`, chatID)
	if err != nil {
		return fmt.Errorf("list attachments for chat: %w", err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan attachment id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, id := range ids {
		unlock := a.lock(id)
		err := a.Delete(id)
		unlock()
		if err != nil {
			return fmt.Errorf("delete attachment: %w", err)
		}
	}
	return nil
}

// SweepPending discards uploads abandoned before completion.
func (a *AttachmentStore) SweepPending(before time.Time) error {
	rows, err := a.db.Query(`SELECT id FROM attachments WHERE pending = 1 AND created_at < $1 LIMIT 250`, before.Unix())
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		unlock := a.lock(id)
		attachment, err := a.Get(id)
		if err == nil && attachment != nil && attachment.Pending {
			err = a.Delete(id)
		}
		unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// Recover interrupted staging and remove files with no database row.
func (a *AttachmentStore) cleanupStagedFiles() error {
	dir, err := os.Open(a.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		files, readErr := dir.ReadDir(256)
		for _, file := range files {
			if strings.HasPrefix(file.Name(), ".encrypted-upload-") {
				if err := os.Remove(filepath.Join(a.dir, file.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				continue
			}
			name, isStaged := strings.CutSuffix(file.Name(), ".upload")
			if !isStaged {
				var isFinal bool
				name, isFinal = strings.CutSuffix(file.Name(), ".bin")
				if !isFinal {
					continue
				}
			}
			id, err := strconv.ParseInt(name, 10, 64)
			if err != nil || strconv.FormatInt(id, 10) != name {
				continue
			}
			attachment, err := a.Get(id)
			if err != nil {
				return err
			}
			if attachment == nil || (isStaged && !attachment.Pending) {
				if err := os.Remove(filepath.Join(a.dir, file.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			} else if isStaged {
				if err := a.recoverStagedFile(attachment); err != nil {
					return err
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

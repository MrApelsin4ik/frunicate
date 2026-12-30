package chat

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
)

func (a *AttachmentStore) recoverStagedFile(att *Attachment) error {
	path := a.uploadPath(att.ID)
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if att.PlainSize >= 0 {
		if info.Size() < att.Size {
			return fmt.Errorf("attachment %d has lost committed upload bytes", att.ID)
		}
		if info.Size() > att.Size {
			return os.Truncate(path, att.Size)
		}
		return nil
	}

	var chatType string
	if err := a.db.QueryRow(`SELECT type FROM chats WHERE id=$1`, att.ChatID.Int64).Scan(&chatType); err != nil {
		return err
	}
	if !isServerEncrypted(chatType) {
		return a.setStagedSize(att.ID, info.Size(), -1)
	}
	if err := os.Remove(a.path(att.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info.Size() == 0 {
		return a.setStagedSize(att.ID, 0, 0)
	}
	// An encrypted file can already be in place if the process stopped
	// between rename and the metadata update.
	prefix := make([]byte, len(attachmentMagic))
	if _, err := io.ReadFull(src, prefix); err == nil && bytes.Equal(prefix, attachmentMagic) && info.Size() != att.Size {
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return err
		}
		size, err := a.cloud.readAttachment(io.Discard, src, att.ID, -1)
		if err != nil {
			return err
		}
		return a.setStagedSize(att.ID, info.Size(), size)
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	output, err := os.CreateTemp(a.dir, ".encrypted-upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(output.Name())
	defer output.Close()
	plainSize, err := a.cloud.writeAttachment(output, src, att.ID, 0, true)
	if err != nil {
		return err
	}
	if plainSize != info.Size() {
		return errors.New("legacy upload length changed during conversion")
	}
	if err := output.Sync(); err != nil {
		return err
	}
	if err := output.Close(); err != nil {
		return err
	}
	if err := os.Rename(output.Name(), path); err != nil {
		return err
	}
	if err := a.syncDir(); err != nil {
		return err
	}
	return a.setStagedSize(att.ID, encryptedAttachmentSize(plainSize, true), plainSize)
}

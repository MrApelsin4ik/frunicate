package chat

import (
	"context"
	"log/slog"
	"time"
)

// StartDemoWipe — демо-режим: периодически удаляет сообщения, вложения и
// учётные записи старше ttl. Нужен, чтобы публичная демо-копия не копила
// чужие данные и не упиралась в диск.
//
// Удаляются только обычные пользователи (is_admin=0): служебный админ
// остаётся, иначе в демо некому будет войти.
func StartDemoWipe(ctx context.Context, svc *Service, attachments *AttachmentStore, ttl time.Duration, interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if err := DemoWipeOnce(svc, attachments, ttl); err != nil {
				slog.Error("demo wipe failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// DemoWipeOnce выполняет один проход очистки.
func DemoWipeOnce(svc *Service, attachments *AttachmentStore, ttl time.Duration) error {
	cutoff := time.Now().Add(-ttl).Unix()

	// Вложения: сначала файлы на диске, потом строки.
	rows, err := svc.db.Query(`SELECT id FROM attachments WHERE created_at < $1 LIMIT 500`, cutoff)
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
		if err := attachments.Delete(id); err != nil {
			return err
		}
	}

	if _, err := svc.db.Exec(`DELETE FROM messages WHERE created_at < $1`, cutoff); err != nil {
		return err
	}
	// Учётные записи старше ttl: каскад по FK уносит их чаты, сообщения и вложения.
	if _, err := svc.db.Exec(`DELETE FROM users WHERE created_at < $1 AND is_admin = 0`, cutoff); err != nil {
		return err
	}
	return nil
}

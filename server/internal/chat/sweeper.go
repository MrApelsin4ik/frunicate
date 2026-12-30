package chat

import (
	"context"
	"log/slog"
	"time"
)

// StartAutoDeleteSweeper runs svc.SweepAutoDelete and svc.SweepViewOnce on
// interval until ctx is cancelled, logging failures without ever stopping
// the loop over them -- same idiom as the ping loops elsewhere in this
// package. Sharing one ticker for both is fine even though view-once
// durations are often much shorter than a chat's auto-delete window: the
// client already hides expired view-once content locally the moment its
// own countdown (started from the first-view timestamp the server hands
// back) runs out, so this sweep only needs to eventually reclaim the row,
// not do it the instant it expires.
func StartAutoDeleteSweeper(ctx context.Context, svc *Service, attachments *AttachmentStore, interval time.Duration) {
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := svc.SweepAutoDelete(); err != nil {
					slog.Error("auto-delete sweep failed", "error", err)
				}
				if err := attachments.SweepPending(time.Now().Add(-24 * time.Hour)); err != nil {
					slog.Error("pending attachment sweep failed", "error", err)
				}
				if err := svc.SweepViewOnce(); err != nil {
					slog.Error("view-once sweep failed", "error", err)
				}
				if err := attachments.SweepDetached(time.Now().Add(-24 * time.Hour)); err != nil {
					slog.Error("detached attachment sweep failed", "error", err)
				}
			}
		}
	}()
}

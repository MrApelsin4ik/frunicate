package chat

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sync/semaphore"
)

// CloudCipher and io.ReadAll both allocate whole-file buffers. Budget
// for both buffers and the growth of the temporary read buffer.
const cloudBufferBudget = 1536 << 20

var errCloudBuffersBusy = errors.New("Хранилище обрабатывает другие файлы. Повторите через несколько секунд.")

func reserveCloudBuffers(ctx context.Context, buffers *semaphore.Weighted, size int64) (func(), error) {
	if size < 0 || size > cloudBufferBudget/4 {
		return nil, errAttachmentTooLarge
	}
	weight := max(1, size) * 4
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := buffers.Acquire(ctx, weight); err != nil {
		return nil, errCloudBuffersBusy
	}
	return func() { buffers.Release(weight) }, nil
}

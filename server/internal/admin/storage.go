package admin

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"p2pcalls/server/internal/httpjson"
)

type StorageConfig struct {
	DatabaseFiles  []string
	AttachmentsDir string
	RecordingsDir  string
	PostgresDir    string
	PostgresSize   func(context.Context) (int64, error)
	BackupsDir     string
	CacheDir       string
	OtherFiles     []string
}

type storageMetric struct {
	Kind  string `json:"kind"`
	Bytes *int64 `json:"bytes"`
}

type storageSnapshot struct {
	MeasuredAt int64           `json:"measuredAt"`
	TotalBytes int64           `json:"totalBytes"`
	Partial    bool            `json:"partial"`
	Items      []storageMetric `json:"items"`
}

type storageMonitor struct {
	config StorageConfig
	mu     sync.Mutex
	saved  storageSnapshot
}

var attachmentFilename = regexp.MustCompile(`^\d+\.(bin|upload)$`)

func (h *Handlers) getStorage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	httpjson.Write(w, http.StatusOK, h.storage.snapshot(r.Context()))
}

func (m *storageMonitor) snapshot(request context.Context) storageSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Since(time.Unix(m.saved.MeasuredAt, 0)) < 20*time.Second {
		return m.saved
	}
	ctx, cancel := context.WithTimeout(request, 8*time.Second)
	defer cancel()
	config := m.config
	var result storageSnapshot
	add := func(kind string, size int64, err error) {
		entry := storageMetric{Kind: kind}
		if err == nil {
			entry.Bytes = &size
			result.TotalBytes += size
		} else {
			result.Partial = true
		}
		result.Items = append(result.Items, entry)
	}
	dir := func(kind, path string, filter *regexp.Regexp) {
		if path != "" {
			size, err := storageDirSize(ctx, path, filter)
			add(kind, size, err)
		}
	}
	files := func(kind string, paths []string) {
		if len(paths) != 0 {
			size, err := storageFilesSize(paths)
			add(kind, size, err)
		}
	}
	dir("attachments", config.AttachmentsDir, attachmentFilename)
	dir("recordings", config.RecordingsDir, nil)
	if config.PostgresDir != "" {
		dir("postgres", config.PostgresDir, nil)
	} else if config.PostgresSize != nil {
		size, err := config.PostgresSize(ctx)
		add("postgres", size, err)
	}
	files("sqlite", config.DatabaseFiles)
	dir("backups", config.BackupsDir, nil)
	dir("cache", config.CacheDir, nil)
	files("other", config.OtherFiles)
	result.MeasuredAt = time.Now().Unix()
	if request.Err() == nil {
		m.saved = result
	}
	return result
}

func storageFilesSize(paths []string) (int64, error) {
	var total int64
	for _, path := range paths {
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total, nil
}

func storageDirSize(ctx context.Context, path string, filter *regexp.Regexp) (int64, error) {
	root, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var total int64
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if errors.Is(walkErr, fs.ErrNotExist) {
			return nil // An upload or cache entry can disappear during a scan.
		}
		if walkErr != nil {
			return walkErr
		}
		if filter != nil && path != root {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			if !filter.MatchString(entry.Name()) {
				return nil
			}
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil {
			total += info.Size()
		}
		return err
	})
	return total, err
}

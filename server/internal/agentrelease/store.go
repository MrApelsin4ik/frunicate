// Package agentrelease serves the PC agent's builds. A release is a single
// file in the data directory named
//
//	frunicate-agent-<platform>-<version>
//
// so publishing is a file copy and there is no metadata that can drift from the
// bytes: the checksum and the size in the manifest are computed from the file
// itself.
package agentrelease

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const prefix = "frunicate-agent-"

// Platforms the download page knows about, in display order.
var Platforms = []struct {
	Key   string
	Label string
}{
	{"windows-x64", "Windows (x64)"},
	{"windows-arm64", "Windows (ARM)"},
	{"linux-x64", "Linux (x64)"},
	{"linux-arm64", "Linux (ARM)"},
	{"macos-x64", "macOS (Intel)"},
	{"macos-arm64", "macOS (Apple Silicon)"},
}

type Release struct {
	Platform string `json:"platform"`
	Version  string `json:"version"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	// Installer marks a setup wizard rather than the runnable binary. Only the
	// binary may be handed to the self-updater: replacing the agent with a setup
	// executable would leave a broken install.
	Installer bool `json:"installer,omitempty"`
}

type Store struct {
	Directory string

	mu    sync.Mutex
	cache map[string]cachedRelease
}

type cachedRelease struct {
	size    int64
	modTime int64
	release Release
}

var errInvalidName = errors.New("invalid release name")

func (s *Store) List() ([]Release, error) {
	entries, err := os.ReadDir(s.Directory)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	releases := make([]Release, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		platform, version, installer, ok := parseName(entry.Name())
		if !ok || installer {
			// Manifests describe the runnable binary only.
			continue
		}
		release, err := s.describe(entry.Name(), platform, version, false)
		if err != nil {
			continue
		}
		releases = append(releases, release)
	}
	sort.Slice(releases, func(i, j int) bool {
		if releases[i].Platform != releases[j].Platform {
			return releases[i].Platform < releases[j].Platform
		}
		return compareVersions(releases[i].Version, releases[j].Version) > 0
	})
	return releases, nil
}

// Latest returns the newest build for one platform.
func (s *Store) Latest(platform string) (*Release, error) {
	releases, err := s.List()
	if err != nil {
		return nil, err
	}
	for _, release := range releases {
		if release.Platform == platform {
			copy := release
			return &copy, nil
		}
	}
	return nil, nil
}

// Installer returns the newest setup wizard for a platform, if one was
// published. The download page prefers it over the bare binary.
func (s *Store) Installer(platform string) (*Release, error) {
	entries, err := os.ReadDir(s.Directory)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var best *Release
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name, version, installer, ok := parseName(entry.Name())
		if !ok || !installer || name != platform {
			continue
		}
		release, err := s.describe(entry.Name(), platform, version, true)
		if err != nil {
			continue
		}
		if best == nil || compareVersions(release.Version, best.Version) > 0 {
			copy := release
			best = &copy
		}
	}
	return best, nil
}

// describe fills in size and checksum from the file, cached by mtime+size so a
// polled manifest does not re-hash a multi-megabyte binary every time.
func (s *Store) describe(name, platform, version string, installer bool) (Release, error) {
	info, err := os.Stat(filepath.Join(s.Directory, name))
	if err != nil {
		return Release{}, err
	}
	s.mu.Lock()
	if s.cache == nil {
		s.cache = make(map[string]cachedRelease)
	}
	if cached, ok := s.cache[name]; ok && cached.size == info.Size() && cached.modTime == info.ModTime().UnixNano() {
		s.mu.Unlock()
		return cached.release, nil
	}
	s.mu.Unlock()

	digest, err := fileSHA256(filepath.Join(s.Directory, name))
	if err != nil {
		return Release{}, err
	}
	release := Release{Platform: platform, Version: version, Name: name, Size: info.Size(), SHA256: digest, Installer: installer}
	s.mu.Lock()
	s.cache[name] = cachedRelease{size: info.Size(), modTime: info.ModTime().UnixNano(), release: release}
	s.mu.Unlock()
	return release, nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// parseName splits "frunicate-agent-<platform>-<version>" and the installer
// variant "frunicate-agent-setup-<platform>-<version>". The version is the last
// dash-separated part, so a platform may contain dashes.
func parseName(name string) (platform, version string, installer, ok bool) {
	trimmed := strings.TrimSuffix(name, ".exe")
	if !strings.HasPrefix(trimmed, prefix) {
		return "", "", false, false
	}
	rest := strings.TrimPrefix(trimmed, prefix)
	if after, found := strings.CutPrefix(rest, "setup-"); found {
		rest, installer = after, true
	}
	cut := strings.LastIndex(rest, "-")
	if cut <= 0 || cut == len(rest)-1 {
		return "", "", false, false
	}
	platform, version = rest[:cut], rest[cut+1:]
	if !validPlatform(platform) || !validVersion(version) {
		return "", "", false, false
	}
	return platform, version, installer, true
}

func validPlatform(platform string) bool {
	for _, known := range Platforms {
		if known.Key == platform {
			return true
		}
	}
	return false
}

func validVersion(version string) bool {
	if version == "" || len(version) > 32 {
		return false
	}
	for _, char := range version {
		if !(char >= '0' && char <= '9') && char != '.' && char != '-' && !(char >= 'a' && char <= 'z') && !(char >= 'A' && char <= 'Z') {
			return false
		}
	}
	return true
}

func compareVersions(a, b string) int {
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(left) && i < len(right); i++ {
		l, lerr := strconv.Atoi(left[i])
		r, rerr := strconv.Atoi(right[i])
		if lerr == nil && rerr == nil {
			if l != r {
				if l < r {
					return -1
				}
				return 1
			}
			continue
		}
		if left[i] != right[i] {
			if left[i] < right[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(left) < len(right):
		return -1
	case len(left) > len(right):
		return 1
	}
	return 0
}

// LatestManifest answers the agent's update check for one platform.
func (s *Store) LatestManifest(w http.ResponseWriter, r *http.Request) {
	platform := r.URL.Query().Get("platform")
	if !validPlatform(platform) {
		http.Error(w, "unknown platform", http.StatusBadRequest)
		return
	}
	release, err := s.Latest(platform)
	if err != nil {
		http.Error(w, "storage error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if release == nil {
		http.Error(w, "no build for this platform", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{
		"version": release.Version,
		"url":     "/download/file/" + release.Name,
		"size":    release.Size,
		"sha256":  release.SHA256,
	})
}

// File serves a build by name. Only names that exist in the directory and match
// the release pattern are served, so the handler cannot be used to read other
// files.
func (s *Store) File(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, _, _, ok := parseName(name); !ok {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(s.Directory, filepath.Base(name))
	file, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "attachment; filename="+name)
	http.ServeContent(w, r, "", info.ModTime(), file)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

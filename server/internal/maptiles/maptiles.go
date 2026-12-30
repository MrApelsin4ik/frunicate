// Package maptiles proxies OpenStreetMap raster tiles for in-app location
// message rendering.
//
// AI: tiles are deliberately fetched server-side, never directly from the
// browser -- this app already ships a local MaxMind GeoIP database (see
// internal/geoip) specifically to avoid leaking users' IPs to a third-party
// geolocation API, and letting the browser hit tile.openstreetmap.org
// directly would leak the IP of everyone who merely opens a chat containing
// a location message. Proxying also satisfies OSM's tile usage policy,
// which requires an identifying User-Agent on every request.
package maptiles

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const (
	upstreamBase = "https://tile.openstreetmap.org"
	userAgent    = "Frunicate/1.0 (self-hosted chat; +https://example.com)"
	// Tiles are effectively immutable for our purposes (OSM does redraw
	// them over time as the map changes, so this isn't forever) -- 30 days
	// keeps disk fresh-ish without re-fetching on every request.
	maxAge = 30 * 24 * time.Hour
	// z 0..19 covers "whole world" through "building-level" zoom, the
	// entire useful range for a location message thumbnail/viewer; OSM's
	// own raster tile server doesn't render past z19 anyway.
	maxZoom = 19
)

type Service struct {
	cacheDir   string
	httpClient *http.Client
	search     *placeSearch
}

// New returns a Service that caches tiles under dataDir/map-tiles -- the
// same persistent volume the sqlite DB and GeoIP database live in (dataDir
// is filepath.Dir(dbPath), same derivation cmd/server/main.go already uses
// for geoip).
func New(dataDir string) *Service {
	return &Service{
		cacheDir:   filepath.Join(dataDir, "map-tiles"),
		httpClient: &http.Client{Timeout: 10 * time.Second},
		search:     newPlaceSearch(),
	}
}

// ServeTile handles GET /api/map/tile/{z}/{x}/{y}. z/x/y come from the
// mux's path pattern (already percent-decoded, no "/" possible within a
// single segment), but they're still attacker-controlled strings used to
// build a filesystem path, so every one is parsed as an integer and range
// checked against the standard slippy-map tile bounds before touching disk
// -- a non-numeric or out-of-range value is rejected outright rather than
// ever reaching filepath.Join, which rules out traversal (e.g. "..") and
// unbounded disk use (e.g. huge z) by construction rather than by
// pattern-matching on the string.
func (s *Service) ServeTile(w http.ResponseWriter, r *http.Request) {
	z, x, y, ok := parseTileCoords(r.PathValue("z"), r.PathValue("x"), r.PathValue("y"))
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid tile coordinates")
		return
	}

	cachePath := filepath.Join(s.cacheDir, strconv.Itoa(z), strconv.Itoa(x), fmt.Sprintf("%d.png", y))

	if data, fresh := readCached(cachePath); fresh {
		writeTile(w, data)
		return
	}

	data, err := s.fetchUpstream(z, x, y)
	if err != nil {
		slog.Warn("maptiles: upstream fetch failed", "z", z, "x", x, "y", y, "err", err)
		// Fall back to a stale cached copy rather than a hard error if we
		// have one -- better an outdated tile than a hole in the map.
		if data, err := os.ReadFile(cachePath); err == nil {
			writeTile(w, data)
			return
		}
		writeErr(w, http.StatusBadGateway, "tile unavailable")
		return
	}

	if err := writeCache(cachePath, data); err != nil {
		slog.Warn("maptiles: failed to write tile cache", "path", cachePath, "err", err)
	}
	writeTile(w, data)
}

// parseTileCoords validates z/x/y per the standard "slippy map tilenames"
// scheme: z in [0, maxZoom], x and y in [0, 2^z).
func parseTileCoords(zs, xs, ys string) (z, x, y int, ok bool) {
	z, err := strconv.Atoi(zs)
	if err != nil || z < 0 || z > maxZoom {
		return 0, 0, 0, false
	}
	x, err = strconv.Atoi(xs)
	if err != nil {
		return 0, 0, 0, false
	}
	y, err = strconv.Atoi(ys)
	if err != nil {
		return 0, 0, 0, false
	}
	n := 1 << uint(z)
	if x < 0 || x >= n || y < 0 || y >= n {
		return 0, 0, 0, false
	}
	return z, x, y, true
}

func readCached(path string) (data []byte, fresh bool) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	if time.Since(info.ModTime()) > maxAge {
		return nil, false
	}
	data, err = os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return data, true
}

func (s *Service) fetchUpstream(z, x, y int) ([]byte, error) {
	url := fmt.Sprintf("%s/%d/%d/%d.png", upstreamBase, z, x, y)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream returned %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20)) // 2MiB is generous for a 256x256 PNG
}

func writeCache(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeTile(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=2592000") // 30 days, matches maxAge
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(fmt.Sprintf(`{"error":%q}`, msg)))
}

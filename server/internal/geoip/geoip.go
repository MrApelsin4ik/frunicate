// Package geoip does coarse "city, country" lookups on session IPs using a
// local MaxMind GeoLite2-City database.
//
// AI: the user picked this over an external HTTP geolocation API (e.g.
// ip-api.com) specifically for the privacy trade-off -- this package never
// makes an outbound call per lookup, only a periodic call to MaxMind itself
// to refresh the database file. A lookup that misses (private/reserved IP,
// database not loaded yet, unknown address) just returns "", same pattern
// as the pre-existing ip column: best-effort, never blocks session creation.
package geoip

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/geoip2-golang"
)

const (
	dbFileName = "GeoLite2-City.mmdb"
	// MaxMind ships new GeoLite2 builds roughly weekly; its license terms
	// expect reasonably current data, not a one-time download.
	refreshEvery = 7 * 24 * time.Hour
)

type Service struct {
	licenseKey string
	dbPath     string
	httpClient *http.Client

	mu     sync.RWMutex
	reader *geoip2.Reader
}

// New returns a Service that stores/loads its database under dataDir (the
// same persistent volume the sqlite DB lives in). licenseKey must be
// non-empty -- callers check MAXMIND_LICENSE_KEY before constructing one.
func New(dataDir, licenseKey string) *Service {
	return &Service{
		licenseKey: licenseKey,
		dbPath:     filepath.Join(dataDir, dbFileName),
		httpClient: &http.Client{Timeout: 2 * time.Minute},
	}
}

// Start loads the database (downloading it first if missing or stale) and
// then refreshes it in the background on a weekly timer. Safe to call even
// if the initial load fails -- City() just returns "" until a later refresh
// succeeds, same as if geoip were never configured.
func (s *Service) Start() {
	if err := s.ensureFresh(); err != nil {
		slog.Warn("geoip: initial database load failed, city lookups disabled until next refresh succeeds", "err", err)
	}
	go func() {
		t := time.NewTicker(refreshEvery)
		defer t.Stop()
		for range t.C {
			if err := s.download(); err != nil {
				slog.Warn("geoip: periodic database refresh failed, keeping previous database", "err", err)
				continue
			}
			if err := s.reload(); err != nil {
				slog.Warn("geoip: failed to load refreshed database", "err", err)
			} else {
				slog.Info("geoip: database refreshed")
			}
		}
	}()
}

func (s *Service) ensureFresh() error {
	info, statErr := os.Stat(s.dbPath)
	stale := statErr != nil || time.Since(info.ModTime()) > refreshEvery
	if stale {
		if err := s.download(); err != nil {
			// Nothing on disk at all -- this is a hard failure. Something
			// stale on disk is still better than nothing, so fall through
			// to load it instead of erroring out.
			if statErr != nil {
				return err
			}
			slog.Warn("geoip: refresh download failed, loading existing (stale) database instead", "err", err)
		}
	}
	return s.reload()
}

func (s *Service) reload() error {
	r, err := geoip2.Open(s.dbPath)
	if err != nil {
		return fmt.Errorf("open geoip database: %w", err)
	}
	s.mu.Lock()
	old := s.reader
	s.reader = r
	s.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// download fetches the latest GeoLite2-City tarball from MaxMind and
// atomically replaces the local .mmdb file.
func (s *Service) download() error {
	url := "https://download.maxmind.com/app/geoip_download?edition_id=GeoLite2-City&license_key=" + s.licenseKey + "&suffix=tar.gz"
	resp, err := s.httpClient.Get(url)
	if err != nil {
		return fmt.Errorf("download geoip database: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download geoip database: unexpected status %s", resp.Status)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return fmt.Errorf("ungzip geoip database: %w", err)
	}
	defer gz.Close()

	if err := os.MkdirAll(filepath.Dir(s.dbPath), 0o755); err != nil {
		return fmt.Errorf("create geoip data dir: %w", err)
	}
	tmpPath := s.dbPath + ".tmp"
	tr := tar.NewReader(gz)
	found := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read geoip tarball: %w", err)
		}
		if !strings.HasSuffix(hdr.Name, ".mmdb") {
			continue
		}
		f, err := os.Create(tmpPath)
		if err != nil {
			return fmt.Errorf("write geoip database: %w", err)
		}
		if _, err := io.Copy(f, tr); err != nil {
			f.Close()
			os.Remove(tmpPath)
			return fmt.Errorf("write geoip database: %w", err)
		}
		f.Close()
		found = true
		break
	}
	if !found {
		return fmt.Errorf("geoip tarball had no .mmdb file")
	}
	if err := os.Rename(tmpPath, s.dbPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("replace geoip database: %w", err)
	}
	return nil
}

// City returns a human "City, COUNTRY" string for ip (falling back to just
// the country, or just the city) or "" if nothing is known -- a private/
// reserved IP (always true for local dev), an unparseable address, a
// lookup miss, or the database not being loaded yet.
func (s *Service) City(ip string) string {
	s.mu.RLock()
	r := s.reader
	s.mu.RUnlock()
	if r == nil || ip == "" {
		return ""
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ""
	}
	rec, err := r.City(parsed)
	if err != nil {
		return ""
	}
	city := rec.City.Names["ru"]
	if city == "" {
		city = rec.City.Names["en"]
	}
	country := rec.Country.IsoCode
	switch {
	case city != "" && country != "":
		return city + ", " + country
	case city != "":
		return city
	default:
		return country
	}
}

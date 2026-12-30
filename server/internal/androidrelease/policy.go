package androidrelease

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const VersionHeader = "X-Frunicate-Android-Version"
const RequiredHeader = "X-Frunicate-Update-Required"
const DownloadPage = "/android"
const LegacyAPK = "/api/android/update.apk"

var ErrNoUpgrade = errors.New("no newer supported release")
var ErrReleaseNotFound = errors.New("release not found")

type denial struct {
	Code int    `json:"code"`
	Name string `json:"name"`
}

type versionPolicy struct {
	mu     sync.Mutex
	loaded bool
	denied []denial
}

func (s *Store) Denied(r *http.Request) (bool, error) {
	code, name := clientVersion(r)
	if code == 0 && name == "" {
		return false, nil
	}
	return s.deniedVersion(code, name)
}

func (s *Store) DeniedSessionAgent(agent string) (bool, error) {
	code, name := agentVersion(agent)
	if code == 0 && name == "" {
		return false, nil
	}
	return s.deniedVersion(code, name)
}

func (s *Store) deniedVersion(code int, name string) (bool, error) {
	s.policy.mu.Lock()
	defer s.policy.mu.Unlock()
	if err := s.loadPolicy(); err != nil {
		return false, err
	}
	for _, version := range s.policy.denied {
		if code == version.Code || (code == 0 && name == version.Name) {
			return true, nil
		}
	}
	return false, nil
}

func clientVersion(r *http.Request) (int, string) {
	if code := parseCode(r.Header.Get(VersionHeader)); code != 0 {
		return code, ""
	}
	return agentVersion(r.UserAgent())
}

func agentVersion(agent string) (int, string) {
	var name string
	for _, token := range strings.Fields(agent) {
		if value, ok := strings.CutPrefix(token, "FrunicateAndroidCode/"); ok {
			if code := parseCode(value); code != 0 {
				return code, ""
			}
		}
		if value, ok := strings.CutPrefix(token, "FrunicateAndroid/"); ok && versionName.MatchString(value) {
			name = value
		}
	}
	return 0, name
}

func parseCode(value string) int {
	code, err := strconv.Atoi(value)
	if err != nil || code < 1 || code > 2100000000 {
		return 0
	}
	return code
}

func (s *Store) loadPolicy() error {
	if s.policy.loaded {
		return nil
	}
	file, err := os.Open(filepath.Join(s.Directory, "blocked-versions.json"))
	if errors.Is(err, os.ErrNotExist) {
		s.policy.loaded = true
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	var denied []denial
	if err := json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&denied); err != nil {
		return err
	}
	s.policy.denied = denied
	s.policy.loaded = true
	return nil
}

func (s *Store) SetBlocked(code int, blocked bool) error {
	s.policy.mu.Lock()
	defer s.policy.mu.Unlock()
	if err := s.loadPolicy(); err != nil {
		return err
	}
	list, err := s.list()
	if err != nil {
		return err
	}
	var target *Release
	var newer bool
	for i := range list {
		release := &list[i]
		if release.VersionCode == code {
			target = release
		}
		if !release.Blocked && release.VersionCode > code {
			newer = true
		}
	}
	if target == nil {
		return ErrReleaseNotFound
	}
	if target.Blocked == blocked {
		return nil
	}
	// Every blocked build must be able to install a higher version code.
	if blocked && !newer {
		return ErrNoUpgrade
	}
	next := make([]denial, 0, len(s.policy.denied)+1)
	for _, version := range s.policy.denied {
		if version.Code != code {
			next = append(next, version)
		}
	}
	if blocked {
		next = append(next, denial{Code: code, Name: target.VersionName})
	}
	return s.savePolicy(next)
}

func (s *Store) savePolicy(next []denial) error {
	file, err := os.CreateTemp(s.Directory, ".blocked-versions-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(next)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(s.Directory, "blocked-versions.json")); err != nil {
		return err
	}
	s.policy.denied = next
	return nil
}

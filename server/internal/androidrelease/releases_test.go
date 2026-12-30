package androidrelease

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLatestCompleteReleaseAndArchive(t *testing.T) {
	store, data := releaseFixture(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /android/latest.json", store.Latest)
	mux.HandleFunc("GET /android/{apk}", store.PublicAPK)
	mux.HandleFunc("GET "+LegacyAPK, store.PublicAPK)
	mux.HandleFunc("GET /admin/{version}/apk", store.ArchiveAPK)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", "/android/latest.json", nil))
	var latest Release
	if err := json.Unmarshal(response.Body.Bytes(), &latest); err != nil || latest.VersionCode != 2 || latest.URL != "/android/frunicate-2.apk" {
		t.Fatalf("latest release: %+v, %v", latest, err)
	}
	for path, status := range map[string]int{"/android/frunicate-1.apk": 404, latest.URL: 200, LegacyAPK: 200, "/admin/1/apk": 200} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		if response.Code != status || status == 200 && response.Body.String() != string(data) {
			t.Errorf("%s got %d, want %d", path, response.Code, status)
		}
	}
}

func releaseFixture(t *testing.T) (*Store, []byte) {
	t.Helper()
	dir := t.TempDir()
	store := &Store{Directory: dir}
	data := []byte("signed APK fixture")
	sum := sha256.Sum256(data)
	for code := 1; code < 4; code++ {
		version := Release{VersionCode: code, VersionName: fmt.Sprintf("0.1.%d", code), Size: int64(len(data)),
			SHA256: hex.EncodeToString(sum[:]), PublishedAt: time.Now()}
		jsonBytes, err := json.Marshal(version)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("frunicate-%d.json", code)), jsonBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if code < 3 {
			if err := os.WriteFile(filepath.Join(dir, asset(code)), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return store, data
}

func TestBlockedReleasePersistsAndAllowsUpdate(t *testing.T) {
	store, _ := releaseFixture(t)
	if err := store.SetBlocked(2, true); err != ErrNoUpgrade {
		t.Fatalf("blocking latest: %v", err)
	}
	if err := store.SetBlocked(3, true); err != ErrReleaseNotFound {
		t.Fatalf("blocking incomplete build: %v", err)
	}
	if err := store.SetBlocked(1, true); err != nil {
		t.Fatal(err)
	}
	store = &Store{Directory: store.Directory}
	for _, client := range []struct {
		agent, code string
		want        bool
	}{
		{agent: "Mozilla/5.0 (Android 15) Chrome/145.0"},
		{agent: "Mozilla/5.0 FrunicateAndroid/0.1.1", want: true},
		{agent: "FrunicateAndroid/0.1.1 FrunicateAndroidCode/2"},
		{agent: "FrunicateAndroid/0.1.2 FrunicateAndroidCode/1", want: true},
		{code: "1", want: true},
		{code: "2"},
	} {
		request := httptest.NewRequest("GET", "/api/me", nil)
		request.Header.Set("User-Agent", client.agent)
		request.Header.Set(VersionHeader, client.code)
		got, err := store.Denied(request)
		if got != client.want || err != nil {
			t.Errorf("%+v: denied=%v, error=%v", client, got, err)
		}
	}
	response := httptest.NewRecorder()
	store.Page(response, httptest.NewRequest("GET", "/android?required=1", nil))
	for _, expected := range []string{"Установите обновление", "Недопустимая", "/android/frunicate-2.apk"} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Errorf("page missing %q", expected)
		}
	}
	legacy := httptest.NewRequest("GET", "/android?required=1", nil)
	legacy.Header.Set("User-Agent", "FrunicateAndroid/0.1.1")
	response = httptest.NewRecorder()
	store.Page(response, legacy)
	if !strings.Contains(response.Body.String(), "href=\""+LegacyAPK+"\"") {
		t.Error("legacy clients need a DownloadManager-compatible link")
	}
	if err := store.SetBlocked(1, false); err != nil {
		t.Fatal(err)
	}
	blocked, err := store.DeniedSessionAgent("FrunicateAndroid/0.1.1")
	if blocked || err != nil {
		t.Fatalf("after unblocking: denied=%v, error=%v", blocked, err)
	}
}

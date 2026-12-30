package agentrelease

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListPicksTheNewestPerPlatform(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "frunicate-agent-linux-x64-0.1.0", "old")
	write(t, dir, "frunicate-agent-linux-x64-0.2.0", "new")
	write(t, dir, "frunicate-agent-windows-x64-0.2.0.exe", "win")
	// Not a release: ignored rather than breaking the listing.
	write(t, dir, "notes.txt", "x")
	write(t, dir, "frunicate-agent-uniknown-1.0.0", "x")

	store := &Store{Directory: dir}
	linux, err := store.Latest("linux-x64")
	if err != nil {
		t.Fatal(err)
	}
	if linux == nil || linux.Version != "0.2.0" {
		t.Fatalf("linux latest = %+v", linux)
	}
	if linux.Size != int64(len("new")) {
		t.Fatalf("size = %d, want %d", linux.Size, len("new"))
	}
	if len(linux.SHA256) != 64 {
		t.Fatalf("checksum = %q", linux.SHA256)
	}

	windows, err := store.Latest("windows-x64")
	if err != nil || windows == nil || windows.Version != "0.2.0" {
		t.Fatalf("windows latest = %+v err=%v", windows, err)
	}
	if unknown, _ := store.Latest("other"); unknown != nil {
		t.Fatal("unknown platform returned a build")
	}
}

func TestManifestRequiresAKnownPlatform(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "frunicate-agent-linux-x64-1.2.3", "binary")
	store := &Store{Directory: dir}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /download/latest.json", store.LatestManifest)

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", "/download/latest.json?platform=linux-x64", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	var manifest map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest["version"] != "1.2.3" {
		t.Fatalf("version = %v", manifest["version"])
	}
	if manifest["url"] != "/download/file/frunicate-agent-linux-x64-1.2.3" {
		t.Fatalf("url = %v", manifest["url"])
	}

	for _, query := range []string{"", "?platform=amiga", "?platform=linux-x64-DELETE"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", "/download/latest.json"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Errorf("%q: status = %d, want 400", query, response.Code)
		}
	}
}

func TestFileRefusesNamesOutsideThePattern(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "frunicate-agent-linux-x64-1.0.0", "binary")
	write(t, dir, "secret.env", "token")
	store := &Store{Directory: dir}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /download/file/{name}", store.File)

	for _, name := range []string{"secret.env", "../secret.env", "frunicate-agent-linux-x64"} {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", "/download/file/"+name, nil))
		// A traversal path is normalised by the mux into a redirect rather than
		// reaching the handler; either way the file must not be served.
		if response.Code == http.StatusOK || response.Body.String() == "token" {
			t.Errorf("%s: served %d %q", name, response.Code, response.Body.String())
		}
	}

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest("GET", "/download/file/frunicate-agent-linux-x64-1.0.0", nil))
	if response.Code != http.StatusOK || response.Body.String() != "binary" {
		t.Fatalf("status = %d body = %q", response.Code, response.Body.String())
	}
}

func TestInstallerIsSeparateFromTheRunnableBinary(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "frunicate-agent-windows-x64-0.1.1.exe", "runtime")
	write(t, dir, "frunicate-agent-setup-windows-x64-0.1.1.exe", "setup")
	store := &Store{Directory: dir}

	// The manifest must keep pointing at the runnable binary, never the wizard.
	runtime, err := store.Latest("windows-x64")
	if err != nil || runtime == nil {
		t.Fatalf("runtime = %+v err=%v", runtime, err)
	}
	if runtime.Name != "frunicate-agent-windows-x64-0.1.1.exe" || runtime.Installer {
		t.Fatalf("manifest picked %q (installer=%v)", runtime.Name, runtime.Installer)
	}

	installer, err := store.Installer("windows-x64")
	if err != nil || installer == nil {
		t.Fatalf("installer = %+v err=%v", installer, err)
	}
	if installer.Name != "frunicate-agent-setup-windows-x64-0.1.1.exe" || !installer.Installer {
		t.Fatalf("installer picked %q", installer.Name)
	}

	list, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range list {
		if item.Installer {
			t.Fatalf("List returned the wizard: %q", item.Name)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.2.0", "0.1.9", 1},
		{"0.1.0", "0.1.0", 0},
		{"1.0", "1.0.1", -1},
		{"0.10.0", "0.9.0", 1},
	}
	for _, test := range cases {
		if got := compareVersions(test.a, test.b); got != test.want {
			t.Errorf("compare(%s, %s) = %d, want %d", test.a, test.b, got, test.want)
		}
	}
}

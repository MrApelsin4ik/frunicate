package httpapi

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

// A deep link must return the SPA document itself, never a redirect:
// rewriting the fallback to "/index.html" made http.FileServer redirect it to
// "./", and the trailing-slash URL redirected again -- an endless loop that
// made every shared link unusable.
func TestSPAHandlerServesDeepLinksWithoutRedirect(t *testing.T) {
	files := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<!doctype html><title>app</title>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log(1)")},
		"favicon.svg":   &fstest.MapFile{Data: []byte("<svg/>")},
	}
	handler := spaHandler(files)

	cases := []string{
		"/",
		"/recording/SXVM2T63NVZVGEOLJCGK24QLR6",
		"/recording/",
		"/register/invite-token",
		"/r/ABCD1234",
		"/some/deep/path",
	}
	for _, path := range cases {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", path, recorder.Code)
			continue
		}
		if location := recorder.Header().Get("Location"); location != "" {
			t.Errorf("%s: unexpected redirect to %q", path, location)
		}
		if body := recorder.Body.String(); body != "<!doctype html><title>app</title>" {
			t.Errorf("%s: served %q, want the SPA document", path, body)
		}
	}
}

// Real files must still be served as files, not replaced by the SPA document.
func TestSPAHandlerServesRealAssets(t *testing.T) {
	files := fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("app")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log(1)")},
	}
	handler := spaHandler(files)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if body := recorder.Body.String(); body != "console.log(1)" {
		t.Fatalf("served %q, want the asset", body)
	}
}

var _ fs.FS = fstest.MapFS{}

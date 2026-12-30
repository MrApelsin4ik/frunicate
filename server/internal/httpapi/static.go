package httpapi

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static/dist
var embeddedStatic embed.FS

// staticFS returns the frontend build output (server/internal/httpapi/static/dist,
// populated by the Vite build in the web/ project) rooted at "/".
func staticFS() (fs.FS, error) {
	return fs.Sub(embeddedStatic, "static/dist")
}

// spaHandler serves static assets and falls back to index.html for any path
// that isn't a real file, letting the single-page frontend own client-side
// routing for /, /r/<code>, /register/<token> and /recording/<token>.
//
// The fallback rewrites to "/" and not to "/index.html" on purpose:
// http.FileServerFS redirects a request for "/index.html" to "./" (a directory
// canonicalisation), so a fallback to that path turned every deep link into a
// 301 to a trailing-slash URL that then redirected to itself -- an infinite
// loop that silently broke shared links. "/" is served as the directory index
// without any redirect.
func spaHandler(files fs.FS) http.Handler {
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := cleanedPath(r.URL.Path)
		if info, err := fs.Stat(files, path); err != nil || info.IsDir() {
			r = withPath(r, "/")
		}
		fileServer.ServeHTTP(w, r)
	})
}

func cleanedPath(p string) string {
	if p == "" || p == "/" {
		return "index.html"
	}
	if p[0] == '/' {
		return p[1:]
	}
	return p
}

func withPath(r *http.Request, path string) *http.Request {
	r2 := r.Clone(r.Context())
	r2.URL.Path = path
	return r2
}

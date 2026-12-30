package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"p2pcalls/server/internal/androidrelease"
)

func (s *Server) registerAndroidReleases(mux *http.ServeMux) {
	releases := s.androidReleases
	mux.HandleFunc("GET /android", releases.Page)
	mux.HandleFunc("GET /android/{$}", releases.Page)
	mux.HandleFunc("GET /android/latest.json", releases.Latest)
	mux.HandleFunc("GET /android/status.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s.checkAndroidVersion(w, r) {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	// Android App Links verification: the fingerprint comes from the newest
	// release manifest, so it cannot point at a different signing key than the
	// APK users download.
	mux.HandleFunc("GET /.well-known/assetlinks.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		list, err := releases.List()
		if err != nil {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		fingerprints := make([]string, 0, 1)
		for i := range list {
			if list[i].Blocked || list[i].CertSHA256 == "" {
				continue
			}
			fingerprints = append(fingerprints, list[i].CertSHA256)
			break
		}
		if len(fingerprints) == 0 {
			http.Error(w, "not configured", http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, []map[string]any{{
			"relation": []string{"delegate_permission/common.handle_all_urls"},
			"target": map[string]any{
				"namespace":                "android_app",
				"package_name":             "ru.frunicate.app",
				"sha256_cert_fingerprints": fingerprints,
			},
		}})
	})
	mux.HandleFunc("GET /android/{apk}", releases.PublicAPK)
	mux.HandleFunc("GET "+androidrelease.LegacyAPK, releases.PublicAPK)
	mux.HandleFunc("GET /api/admin/android/releases/{version}/apk", s.requireAdmin(releases.ArchiveAPK))
	mux.HandleFunc("GET /api/admin/android/releases", s.requireAdmin(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		list, err := releases.List()
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "Не удалось загрузить список сборок Android")
			return
		}
		for i := range list {
			list[i].URL = fmt.Sprintf("/api/admin/android/releases/%d/apk", list[i].VersionCode)
		}
		writeJSON(w, http.StatusOK, list)
	}))
	mux.HandleFunc("PUT /api/admin/android/releases/{version}", s.requireAdmin(func(w http.ResponseWriter, r *http.Request) {
		version, err := strconv.Atoi(r.PathValue("version"))
		if err != nil || version < 1 || version > 2100000000 {
			writeError(w, http.StatusBadRequest, "Некорректный номер сборки")
			return
		}
		var req struct {
			Blocked *bool `json:"blocked"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if err := decodeJSON(r, &req); err != nil || req.Blocked == nil {
			writeError(w, http.StatusBadRequest, "Укажите статус сборки")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		switch err := releases.SetBlocked(version, *req.Blocked); {
		case errors.Is(err, androidrelease.ErrNoUpgrade):
			writeError(w, http.StatusConflict, "Сначала опубликуйте более новую разрешённую сборку")
		case errors.Is(err, androidrelease.ErrReleaseNotFound):
			writeError(w, http.StatusNotFound, "Сборка не найдена")
		case err != nil:
			writeError(w, http.StatusServiceUnavailable, "Не удалось изменить статус сборки")
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
}

func (s *Server) requireSupportedAndroid(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Serve updates and their page even to blocked builds.
		path := r.URL.Path
		if path == androidrelease.DownloadPage || strings.HasPrefix(path, "/android/") ||
			(path == androidrelease.LegacyAPK && (r.Method == http.MethodGet || r.Method == http.MethodHead)) ||
			path == "/favicon.svg" || s.checkAndroidVersion(w, r) {
			next.ServeHTTP(w, r)
		}
	})
}

func (s *Server) checkAndroidVersion(w http.ResponseWriter, r *http.Request) bool {
	blocked, err := s.androidReleases.Denied(r)
	// Older native calls with a session cookie did not carry a version. Use
	// the WebView agent recorded at login only for these legacy transports.
	if err == nil && !blocked && r.Header.Get(androidrelease.VersionHeader) == "" && legacyAndroidTransport(r.UserAgent()) {
		if id := currentSessionID(r); id != "" {
			if session, sessionErr := s.auth.GetSession(id); sessionErr == nil {
				blocked, err = s.androidReleases.DeniedSessionAgent(session.UserAgent)
			}
		}
	}
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		writeError(w, http.StatusServiceUnavailable, "Не удалось проверить версию Android")
		return false
	}
	if !blocked {
		return true
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(androidrelease.RequiredHeader, "1")
	if r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Mode") == "navigate" {
		http.Redirect(w, r, androidrelease.DownloadPage+"?required=1", http.StatusSeeOther)
		return false
	}
	writeJSON(w, http.StatusUpgradeRequired, map[string]string{
		"error":     "Эта версия Frunicate больше не поддерживается. Установите обновление.",
		"code":      "android_update_required",
		"updateUrl": androidrelease.DownloadPage,
	})
	return false
}

func legacyAndroidTransport(agent string) bool {
	return agent == "Frunicate Android" || strings.HasPrefix(agent, "Dalvik/") ||
		strings.HasPrefix(agent, "AndroidDownloadManager")
}

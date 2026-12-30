package httpapi

import (
	"bytes"
	"html/template"
	"net/http"
	"strconv"

	"p2pcalls/server/internal/agentrelease"
)

// downloadEntry is one card on the download page.
type downloadEntry struct {
	Label   string
	Note    string
	Version string
	URL     string
	Icon    string
}

// registerDownloadPage serves one page that offers whichever installers exist:
// the Android APK and the host agent per platform. The navigation link that
// used to point at Android now points here, so a visitor picks their platform
// instead of being handed an APK regardless of what they are on.
func (s *Server) registerDownloadPage(mux *http.ServeMux) {
	page := func(w http.ResponseWriter, r *http.Request) {
		entries := []downloadEntry{}

		// Android first: it is the only package that exists for certain.
		if releases, err := s.androidReleases.List(); err == nil && len(releases) > 0 {
			latest := releases[0]
			for _, release := range releases {
				if release.VersionCode > latest.VersionCode {
					latest = release
				}
			}
			entries = append(entries, downloadEntry{
				Label:   "Android",
				Note:    "Телефон или планшет, Android 8.0+",
				Version: latest.VersionName,
				URL:     "/android/frunicate-" + strconv.Itoa(latest.VersionCode) + ".apk",
				Icon:    "android",
			})
		}

		releases, _ := s.agentReleases.List()
		best := map[string]agentrelease.Release{}
		for _, release := range releases {
			if _, ok := best[release.Platform]; !ok {
				best[release.Platform] = release
			}
		}
		for _, platform := range agentrelease.Platforms {
			entry := downloadEntry{
				Label:   "Агент для ПК",
				Note:    platform.Label,
				Version: "—",
				Icon:    "pc",
			}
			// Prefer the setup wizard: it registers an uninstaller and shortcuts,
			// which a bare executable cannot do. The self-updater keeps using the
			// plain binary from the manifest.
			if installer, err := s.agentReleases.Installer(platform.Key); err == nil && installer != nil {
				entry.Version = installer.Version
				entry.URL = "/download/file/" + installer.Name
				entry.Note = platform.Label + " · установщик"
			} else if release, ok := best[platform.Key]; ok {
				entry.Version = release.Version
				entry.URL = "/download/file/" + release.Name
				entry.Note = platform.Label + " · без установщика"
			}
			entries = append(entries, entry)
		}

		// The order is deliberate: Android first, then the agent platforms in
		// the order the store declares.
		// Rendered to a buffer first: a template error must not send half a
		// page with a 200.
		var page bytes.Buffer
		if err := downloadTemplate.Execute(&page, entries); err != nil {
			http.Error(w, "template", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(page.Bytes())
	}
	mux.HandleFunc("GET /download", page)
	mux.HandleFunc("GET /download/{$}", page)
	mux.HandleFunc("GET /download/latest.json", s.agentReleases.LatestManifest)
	mux.HandleFunc("GET /download/file/{name}", s.agentReleases.File)
}

var downloadTemplate = template.Must(template.New("download").Parse(`<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Скачать Frunicate</title>
<style>
  :root { color-scheme: dark; --bg:#141416; --card:#1c1c20; --border:#2a2a30;
          --text:#f2f2f5; --muted:#9a9aa5; --accent:#5b8cff; }
  * { box-sizing: border-box; }
  body { margin:0; padding:2rem 1rem; background:var(--bg); color:var(--text);
         font:16px/1.5 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }
  main { max-width: 46rem; margin: 0 auto; display: grid; gap: 1.25rem; }
  a.back { color:var(--muted); text-decoration:none; display:inline-flex; align-items:center;
           gap:.4rem; min-height:44px; font-size:.95rem; }
  a.back:hover { color:var(--text); }
  h1 { margin:0; font-size: clamp(1.5rem, 4vw, 2rem); }
  p.lead { margin:0; color:var(--muted); }
  ul { list-style:none; margin:0; padding:0; display:grid; gap:.75rem; }
  li { background:var(--card); border:1px solid var(--border); border-radius:14px;
       padding:1rem 1.1rem; display:flex; align-items:center; gap:1rem; flex-wrap:wrap; }
  .name { font-weight:600; }
  .note { color:var(--muted); font-size:.9rem; }
  .version { margin-left:auto; color:var(--muted); font-variant-numeric: tabular-nums; }
  a.button { text-decoration:none; background:var(--accent); color:#fff; font-weight:600;
             padding:.5rem 1rem; border-radius:10px; }
  a.button.off { background:var(--border); color:var(--muted); pointer-events:none; }
  footer { color:var(--muted); font-size:.85rem; }
</style>
</head>
<body>
<main>
  <a class="back" href="/"><span aria-hidden="true">←</span> Назад в приложение</a>
  <h1>Скачать Frunicate</h1>
  <p class="lead">Выберите установщик для своей платформы.</p>
  <ul>
  {{range .}}
    <li>
      <div>
        <div class="name">{{.Label}}</div>
        <div class="note">{{.Note}}</div>
      </div>
      <span class="version">{{.Version}}</span>
      {{if .URL}}<a class="button" href="{{.URL}}">Скачать</a>
      {{else}}<span class="button off">Пока нет сборки</span>{{end}}
    </li>
  {{end}}
  </ul>
  <footer>Android ставится как APK. Приложение для ПК обновляется само: проверка версии идёт при запуске.</footer>
</main>
</body>
</html>
`))

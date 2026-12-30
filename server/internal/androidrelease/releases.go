// Package androidrelease serves signed Android releases published by the operator.
package androidrelease

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const MaxAPKSize = 150 << 20

type Release struct {
	VersionCode int    `json:"versionCode"`
	VersionName string `json:"versionName"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	// CertSHA256 is the signing certificate fingerprint, published so the
	// server can answer /.well-known/assetlinks.json from the same manifest the
	// APK is served from -- a second copy would drift.
	CertSHA256  string    `json:"certSha256,omitempty"`
	PublishedAt time.Time `json:"publishedAt"`
	URL         string    `json:"url,omitempty"`
	Blocked     bool      `json:"blocked,omitempty"`
}

type Store struct {
	Directory string
	policy    versionPolicy
}

var manifestName = regexp.MustCompile(`^frunicate-([1-9][0-9]{0,9})\.json$`)
var versionName = regexp.MustCompile(`^[0-9][A-Za-z0-9._+-]{0,39}$`)
var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var certFingerprintPattern = regexp.MustCompile(`^([0-9A-F]{2}:){31}[0-9A-F]{2}$`)

func asset(code int) string { return fmt.Sprintf("frunicate-%d.apk", code) }

func (s *Store) List() ([]Release, error) {
	s.policy.mu.Lock()
	defer s.policy.mu.Unlock()
	if err := s.loadPolicy(); err != nil {
		return nil, err
	}
	return s.list()
}

func (s *Store) list() ([]Release, error) {
	releases := make([]Release, 0)
	entries, err := os.ReadDir(s.Directory)
	if os.IsNotExist(err) {
		return releases, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		match := manifestName.FindStringSubmatch(entry.Name())
		if len(match) != 2 || !entry.Type().IsRegular() {
			continue
		}
		code, err := strconv.Atoi(match[1])
		if err != nil || code < 1 || code > 2100000000 {
			continue
		}
		release, ok := s.release(code)
		if ok {
			release.Blocked = slices.ContainsFunc(s.policy.denied, func(version denial) bool { return code == version.Code })
			releases = append(releases, release)
		}
	}
	slices.SortFunc(releases, func(a, b Release) int { return b.VersionCode - a.VersionCode })
	return releases, nil
}

func (s *Store) release(code int) (Release, bool) {
	var release Release
	file, err := os.Open(filepath.Join(s.Directory, fmt.Sprintf("frunicate-%d.json", code)))
	if err != nil {
		return release, false
	}
	defer file.Close()
	if err := json.NewDecoder(io.LimitReader(file, 8192)).Decode(&release); err != nil {
		return release, false
	}
	if release.VersionCode != code || !versionName.MatchString(release.VersionName) || !sha256Pattern.MatchString(release.SHA256) ||
		release.Size <= 0 || release.Size > MaxAPKSize || release.PublishedAt.IsZero() {
		return release, false
	}
	if release.CertSHA256 != "" && !certFingerprintPattern.MatchString(strings.ToUpper(release.CertSHA256)) {
		return release, false
	}
	info, err := os.Lstat(filepath.Join(s.Directory, asset(code)))
	if err != nil || !info.Mode().IsRegular() || info.Size() != release.Size {
		return release, false
	}
	release.URL = "/android/" + asset(code)
	return release, true
}

func latestAllowed(releases []Release) *Release {
	for i := range releases {
		if !releases[i].Blocked {
			return &releases[i]
		}
	}
	return nil
}

func (s *Store) Latest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	list, err := s.List()
	if err != nil {
		http.Error(w, "Android releases unavailable", http.StatusServiceUnavailable)
		return
	}
	release := latestAllowed(list)
	if release == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(release)
}

type downloadPage struct {
	Latest         *Release
	DownloadURL    string
	LegacyDownload bool
	Releases       []Release
	UpdateRequired bool
}

var page = template.Must(template.New("android").Funcs(template.FuncMap{
	"size": func(bytes int64) string { return fmt.Sprintf("%.1f МБ", float64(bytes)/(1<<20)) },
}).Parse(`<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Frunicate для Android</title><link rel="icon" href="/favicon.svg"><style>
:root{color-scheme:dark;--bg:#141416;--surface:#202126;--text:#f4f5f8;--muted:#b5b8c2;--border:#383a44;--accent:#8dcdf5}
@media(prefers-color-scheme:light){:root{color-scheme:light;--bg:#f4f6fa;--surface:#fff;--text:#17212e;--muted:#515d6b;--border:#dce1e8;--accent:#0f659b}}
*{box-sizing:border-box}body{margin:0;font:16px/1.5 system-ui,sans-serif;background:var(--bg);color:var(--text)}
main{max-width:39rem;margin:auto;padding:2rem max(1rem,env(safe-area-inset-left))}
a{color:var(--accent)}a:focus-visible{outline:2px solid currentColor;outline-offset:3px}
.home-button{display:inline-flex;align-items:center;gap:.45rem;min-height:44px;padding:.45rem .8rem;border:1px solid var(--border);border-radius:.65rem;background:var(--surface);color:var(--text);text-decoration:none;font-weight:600}
.home-button:hover{border-color:var(--accent)}
h1{font-size:clamp(1.7rem,5vw,2.4rem);line-height:1.2;margin:.75rem 0 1.15rem}h2{font-size:1.2rem;margin:1.7rem 0 .65rem}
p{margin:.5rem 0}.card{background:var(--surface);border:1px solid var(--border);border-radius:1rem;padding:1.15rem}
.download{display:inline-flex;align-items:center;min-height:44px;margin-top:.85rem;padding:.5rem 1rem;background:#79c3f1;color:#122131;text-decoration:none;border-radius:.65rem;font-weight:650}
.detail{color:var(--muted);font-size:.875rem}.notice{font-weight:600;margin-bottom:1rem}ul{list-style:none;padding:0;margin:0}
li{display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:.3rem .85rem;padding:.7rem 0;border-bottom:1px solid var(--border)}li:last-child{border:0}
</style></head><body><main>
<a class="home-button" href="/#/"><span aria-hidden="true">←</span> Главная</a>
<h1>Frunicate для Android</h1>
{{if .UpdateRequired}}<p class="notice" role="status">Эта версия приложения больше не поддерживается. Установите обновление, чтобы продолжить.</p>{{end}}
<section class="card" aria-label="Актуальная сборка">
{{if .Latest}}
<strong>Версия {{.Latest.VersionName}}</strong>
<p class="detail">Универсальный APK · {{size .Latest.Size}} · Android 8.0 и новее</p>
<a class="download" href="{{.DownloadURL}}">Скачать APK</a>
{{if .LegacyDownload}}<p class="detail">После скачивания откройте APK из уведомления Android.</p>{{end}}
{{else}}<p>Сборка пока недоступна.</p>{{end}}
</section>
{{if .Releases}}
<h2>История версий</h2>
<ul>{{range .Releases}}<li>
<span><strong>{{.VersionName}}</strong> <span class="detail">· сборка {{.VersionCode}}</span></span>
<span class="detail">{{if .Blocked}}Недопустимая{{else if and $.Latest (eq .VersionCode $.Latest.VersionCode)}}Актуальная{{else}}{{.PublishedAt.Format "02.01.2006"}}{{end}}</span>
</li>{{end}}</ul>{{end}}
</main></body></html>`))

func (s *Store) Page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	releases, err := s.List()
	if err != nil {
		http.Error(w, "Android releases unavailable", http.StatusServiceUnavailable)
		return
	}
	data := downloadPage{Latest: latestAllowed(releases), Releases: releases, UpdateRequired: r.URL.Query().Get("required") == "1"}
	if data.Latest != nil {
		data.DownloadURL = data.Latest.URL
		// Previously published Android clients only send /api/ downloads to Android's DownloadManager.
		if code, name := clientVersion(r); code == 0 && name != "" {
			data.LegacyDownload = true
			data.DownloadURL = LegacyAPK
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, data)
}

func (s *Store) PublicAPK(w http.ResponseWriter, r *http.Request) {
	releases, err := s.List()
	if err != nil {
		http.Error(w, "Android releases unavailable", http.StatusServiceUnavailable)
		return
	}
	release := latestAllowed(releases)
	legacy := r.URL.Path == LegacyAPK
	if release == nil || (!legacy && r.PathValue("apk") != asset(release.VersionCode)) {
		http.NotFound(w, r)
		return
	}
	cache := "public, max-age=3600"
	if legacy {
		cache = "no-store"
	}
	s.serve(w, r, *release, cache)
}

func (s *Store) ArchiveAPK(w http.ResponseWriter, r *http.Request) {
	code, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || code < 1 || code > 2100000000 {
		http.NotFound(w, r)
		return
	}
	release, ok := s.release(code)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.serve(w, r, release, "private, no-store")
}

func (s *Store) serve(w http.ResponseWriter, r *http.Request, release Release, cache string) {
	name := asset(release.VersionCode)
	file, err := os.Open(filepath.Join(s.Directory, name))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("ETag", `"`+release.SHA256+`"`)
	http.ServeContent(w, r, name, release.PublishedAt, file)
}

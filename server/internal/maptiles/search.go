package maptiles

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/time/rate"

	"p2pcalls/server/internal/httpjson"
)

const photonURL = "https://photon.komoot.io/api/"

type mapPlace struct {
	Name    string  `json:"name"`
	Address string  `json:"address,omitempty"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
}

type searchEntry struct {
	places  []mapPlace
	expires time.Time
}

type placeSearch struct {
	limit *rate.Limiter
	mu    sync.Mutex
	cache map[string]searchEntry
}

func newPlaceSearch() *placeSearch {
	return &placeSearch{limit: rate.NewLimiter(rate.Every(time.Second), 1), cache: make(map[string]searchEntry)}
}

func (s *placeSearch) get(query string) ([]mapPlace, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.cache[query]
	return entry.places, ok && time.Now().Before(entry.expires)
}

func (s *placeSearch) put(query string, places []mapPlace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cache) >= 128 {
		var oldest string
		var minExpiry time.Time
		for key, entry := range s.cache {
			if minExpiry.IsZero() || entry.expires.Before(minExpiry) {
				oldest, minExpiry = key, entry.expires
			}
		}
		delete(s.cache, oldest)
	}
	s.cache[query] = searchEntry{places: places, expires: time.Now().Add(time.Hour)}
}

// ServeSearch forwards explicit place searches to Photon. The upstream receives
// no session headers, client addresses or position hints.
func (s *Service) ServeSearch(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	w.Header().Set("Cache-Control", "no-store")
	var body struct {
		Query string `json:"query"`
	}
	if err := httpjson.Decode(r, &body); err != nil {
		httpjson.WriteError(w, http.StatusBadRequest, "Некорректный запрос")
		return
	}
	query := strings.Join(strings.Fields(body.Query), " ")
	if n := utf8.RuneCountInString(query); n < 2 || n > 120 {
		httpjson.WriteError(w, http.StatusBadRequest, "Введите от 2 до 120 символов")
		return
	}
	if cached, ok := s.search.get(query); ok {
		httpjson.Write(w, http.StatusOK, cached)
		return
	}
	if !s.search.limit.Allow() {
		httpjson.WriteError(w, http.StatusTooManyRequests, "Повторите поиск через секунду")
		return
	}

	params := url.Values{"q": {query}, "limit": {"6"}}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, photonURL+"?"+params.Encode(), nil)
	if err != nil {
		httpjson.WriteError(w, http.StatusBadGateway, "Поиск мест временно недоступен")
		return
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.httpClient.Do(req)
	if err != nil {
		httpjson.WriteError(w, http.StatusBadGateway, "Поиск мест временно недоступен")
		return
	}
	defer resp.Body.Close()
	var results struct {
		Features []struct {
			Properties struct {
				Name        string `json:"name"`
				Street      string `json:"street"`
				HouseNumber string `json:"housenumber"`
				City        string `json:"city"`
				State       string `json:"state"`
				Country     string `json:"country"`
			} `json:"properties"`
			Geometry struct {
				Type        string    `json:"type"`
				Coordinates []float64 `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&results) != nil {
		httpjson.WriteError(w, http.StatusBadGateway, "Поиск мест временно недоступен")
		return
	}
	places := make([]mapPlace, 0, 6)
	for _, f := range results.Features {
		if len(places) == 6 {
			break
		}
		if f.Geometry.Type != "Point" || len(f.Geometry.Coordinates) != 2 {
			continue
		}
		lng, lat := f.Geometry.Coordinates[0], f.Geometry.Coordinates[1]
		if lat < -90 || lat > 90 || lng < -180 || lng > 180 {
			continue
		}
		p := f.Properties
		street := strings.TrimSpace(p.Street + " " + p.HouseNumber)
		name := p.Name
		if name == "" {
			name = street
		}
		if name == "" {
			continue
		}
		parts := []string{}
		seen := map[string]bool{name: true}
		for _, part := range []string{street, p.City, p.State, p.Country} {
			if part != "" && !seen[part] {
				parts = append(parts, part)
				seen[part] = true
			}
		}
		places = append(places, mapPlace{Name: name, Address: strings.Join(parts, ", "), Lat: lat, Lng: lng})
	}
	s.search.put(query, places)
	httpjson.Write(w, http.StatusOK, places)
}

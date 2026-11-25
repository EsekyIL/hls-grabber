package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

type sourceSearchItem struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type sourceSearchJob struct {
	ID        string             `json:"id"`
	Provider  string             `json:"provider"`
	Query     string             `json:"query"`
	State     string             `json:"state"`
	Items     []sourceSearchItem `json:"items"`
	Catalog   *mediaCatalog      `json:"catalog,omitempty"`
	Error     string             `json:"error"`
	CreatedAt time.Time          `json:"createdAt"`
}

func sourceSearchURL(provider, query string) (string, error) {
	switch provider {
	case "rezka":
		return "https://rezka.ag/search/?do=search&subaction=search&q=" + url.QueryEscape(query), nil
	case "uakino":
		return "https://uakino.best/index.php?do=search&subaction=search&story=" + url.QueryEscape(query), nil
	default:
		return "", fmt.Errorf("вибери Rezka або Uakino")
	}
}

func (s *server) startSourceSearch(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Background bool   `json:"background"`
		Provider   string `json:"provider"`
		Query      string `json:"query"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	request.Query = strings.TrimSpace(request.Query)
	if !utf8.ValidString(request.Query) || utf8.RuneCountInString(request.Query) < 2 || utf8.RuneCountInString(request.Query) > 200 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("пошукова назва має містити від 2 до 200 символів"))
		return
	}
	target, err := sourceSearchURL(request.Provider, request.Query)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	bridge := s.currentBridgeStatus()
	if !bridge.Connected {
		writeError(w, http.StatusConflict, errBridgeOffline)
		return
	}
	if !sourceSearchVersion(bridge.Version) {
		writeError(w, http.StatusConflict, fmt.Errorf("для пошуку потрібен Firefox-міст 1.14.0 або новіший; онови розширення через Діагностику грабера"))
		return
	}

	if request.Background {
		var major, minor int
		_, _ = fmt.Sscanf(strings.TrimPrefix(bridge.Version, "v"), "%d.%d", &major, &minor)
		if major < 1 || major == 1 && minor < 16 {
			writeError(w, http.StatusConflict, fmt.Errorf("для фонового пошуку без вкладок потрібен Firefox-міст 1.16.0; перезавантаж розширення"))
			return
		}
	}
	now := time.Now()
	s.mu.Lock()
	if s.sourceSearches == nil {
		s.sourceSearches = make(map[string]*sourceSearchJob)
	}
	if !s.pruneSourceSearches(now) {
		s.mu.Unlock()
		writeError(w, http.StatusTooManyRequests, errTooManySearches)
		return
	}
	id := fmt.Sprintf("search-%d-%d", now.UnixNano(), bridgeCommandSeq.Add(1))
	job := &sourceSearchJob{ID: id, Provider: request.Provider, Query: request.Query, State: "queued", Items: []sourceSearchItem{}, CreatedAt: now}
	s.sourceSearches[id] = job
	s.bridgeQueue = append(s.bridgeQueue, &bridgeCommand{ID: id, Kind: sourceSearchCommand, URL: target, Provider: request.Provider, CreatedAt: now})
	copy := *job
	s.mu.Unlock()
	writeJSON(w, http.StatusAccepted, copy)
}

// Пошуки джерел і читання сторінок озвучок (media_catalog.go) ділять одні місця.
const (
	sourceSearchLimit   = 32
	sourceSearchTimeout = 5 * time.Minute  // Firefox не відповів — пошук провалено
	sourceSearchKeep    = 15 * time.Minute // результат ще можна забрати
)

var errTooManySearches = fmt.Errorf("забагато пошуків; повтори пізніше")

// expireSourceSearch позначає провалом пошук, який Firefox не завершив вчасно.
func expireSourceSearch(job *sourceSearchJob, now time.Time) {
	if now.Sub(job.CreatedAt) > sourceSearchTimeout && (job.State == "queued" || job.State == "running") {
		job.State, job.Error = "failed", "Firefox не завершив пошук за 5 хвилин. Перевір міст і повтори пошук."
	}
}

// pruneSourceSearches (під s.mu) звільняє місця: прибирає старі записи, завислі
// понад 5 хвилин рахує провалом (раніше вони тримали місце всі 15 хвилин і
// блокували пошук), а коли все одно тісно — віддає найстаріше завершене.
// true — місце для нового пошуку є.
func (s *server) pruneSourceSearches(now time.Time) bool {
	if s.sourceSearches == nil {
		s.sourceSearches = make(map[string]*sourceSearchJob)
	}
	for id, job := range s.sourceSearches {
		if now.Sub(job.CreatedAt) > sourceSearchKeep {
			delete(s.sourceSearches, id)
			continue
		}
		expireSourceSearch(job, now)
	}
	for len(s.sourceSearches) >= sourceSearchLimit {
		var oldestID string
		var oldestTime time.Time
		for id, job := range s.sourceSearches {
			if job.State != "done" && job.State != "failed" {
				continue
			}
			if oldestID == "" || job.CreatedAt.Before(oldestTime) {
				oldestID, oldestTime = id, job.CreatedAt
			}
		}
		if oldestID == "" {
			return false
		}
		delete(s.sourceSearches, oldestID)
	}
	return true
}

func sourceSearchVersion(version string) bool {
	var major, minor int
	if _, err := fmt.Sscanf(strings.TrimPrefix(version, "v"), "%d.%d", &major, &minor); err != nil {
		return false
	}
	return major > 1 || major == 1 && minor >= 14
}

func (s *server) getSourceSearch(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	job, ok := s.sourceSearches[r.PathValue("id")]
	if !ok {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, fmt.Errorf("пошук не знайдено; запусти його повторно"))
		return
	}
	expireSourceSearch(job, time.Now())
	copy := *job
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, copy)
}

func (s *server) reportSourceSearch(w http.ResponseWriter, r *http.Request) {
	var result struct {
		ID      string             `json:"id"`
		State   string             `json:"state"`
		Items   []sourceSearchItem `json:"items"`
		Catalog *mediaCatalog      `json:"catalog"`
		Error   string             `json:"error"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*1024*1024)).Decode(&result); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	job, ok := s.sourceSearches[result.ID]
	if ok && (job.State == "queued" || job.State == "running") {
		switch result.State {
		case "running":
			job.State = "running"
		case "done", "failed":
			job.State, job.Error = result.State, result.Error
			if job.Provider == "media" {
				job.Catalog = result.Catalog
			}
			job.Items = make([]sourceSearchItem, 0)
			for _, item := range result.Items {
				parsed, err := url.Parse(item.URL)
				if err != nil || parsed.Scheme != "https" || !sourceSearchHost(job.Provider, parsed.Hostname()) || strings.TrimSpace(item.Title) == "" {
					continue
				}
				job.Items = append(job.Items, item)
				if len(job.Items) >= 50 {
					break
				}
			}
		}
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": ok})
}

func sourceSearchHost(provider, host string) bool {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	// Захоплення потоку: адреса плейлиста на CDN плеєра, наперед невідомому.
	return provider == "rezka" && host == "rezka.ag" || provider == "uakino" && host == "uakino.best" || provider == "stream" && host != ""
}

// startStreamCapture — ReelFlow просить адресу потоку зі сторінки, де відео віддає
// лише вбудований плеєр (Moon на AnimeON). Firefox відкриває її у фоновій вкладці
// без звуку й повертає перший HLS-плейлист (див. runStreamCapture у service-worker.js).
// Результат — як у пошуку: GET /api/source-search/{id}, items[0].url — плейлист,
// items[0].title — адреса фрейму плеєра для Referer.
func (s *server) startStreamCapture(w http.ResponseWriter, r *http.Request) {
	var request struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	parsed, err := url.Parse(strings.TrimSpace(request.URL))
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || len(request.URL) > 4096 {
		writeError(w, http.StatusBadRequest, fmt.Errorf("некоректна адреса сторінки"))
		return
	}
	bridge := s.currentBridgeStatus()
	if !bridge.Connected {
		writeError(w, http.StatusConflict, errBridgeOffline)
		return
	}
	var major, minor int
	_, _ = fmt.Sscanf(strings.TrimPrefix(bridge.Version, "v"), "%d.%d", &major, &minor)
	if major < 1 || major == 1 && minor < 17 {
		writeError(w, http.StatusConflict, fmt.Errorf("для захоплення потоку потрібен Firefox-міст 1.17.0; перезавантаж розширення"))
		return
	}
	now := time.Now()
	s.mu.Lock()
	if !s.pruneSourceSearches(now) {
		s.mu.Unlock()
		writeError(w, http.StatusTooManyRequests, errTooManySearches)
		return
	}
	id := fmt.Sprintf("capture-%d-%d", now.UnixNano(), bridgeCommandSeq.Add(1))
	job := &sourceSearchJob{ID: id, Provider: "stream", Query: parsed.String(), State: "queued", Items: []sourceSearchItem{}, CreatedAt: now}
	s.sourceSearches[id] = job
	s.bridgeQueue = append(s.bridgeQueue, &bridgeCommand{ID: id, Kind: streamCaptureCommand, URL: parsed.String(), CreatedAt: now})
	copy := *job
	s.mu.Unlock()
	writeJSON(w, http.StatusAccepted, copy)
}

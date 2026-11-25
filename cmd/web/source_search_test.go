package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSourceSearchKeepsScanSessionAndEscapesQuery(t *testing.T) {
	s := &server{lastBridgeSeen: time.Now(), bridgeVersion: "1.14.0", bridgeSession: bridgeSession{Command: &bridgeCommand{ID: "scan-1"}, State: "ready", Title: "Existing scan"}}
	recorder := httptest.NewRecorder()
	s.startSourceSearch(recorder, httptest.NewRequest(http.MethodPost, "/api/source-search", strings.NewReader(`{"provider":"rezka","query":"Show & season 2"}`)))
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var job sourceSearchJob
	if err := json.Unmarshal(recorder.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if len(s.bridgeQueue) != 1 || !strings.Contains(s.bridgeQueue[0].URL, "Show+%26+season+2") {
		t.Fatalf("queue: %+v", s.bridgeQueue)
	}
	taken := httptest.NewRecorder()
	s.takeBridgeCommands(taken, httptest.NewRequest(http.MethodGet, "/api/bridge/commands", nil))
	if s.bridgeSession.State != "ready" || s.bridgeSession.Title != "Existing scan" {
		t.Fatal("source search changed the scan session")
	}
	result := `{"id":"` + job.ID + `","state":"done","items":[{"title":"Correct","url":"https://rezka.ag/animation/1-show.html"},{"title":"Wrong host","url":"https://example.com/1-show.html"}]}`
	s.reportSourceSearch(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/source-search/result", strings.NewReader(result)))
	if s.sourceSearches[job.ID].State != "done" || len(s.sourceSearches[job.ID].Items) != 1 {
		t.Fatal("invalid search result")
	}
}

func TestSourceSearchRequiresNewBridge(t *testing.T) {
	s := &server{lastBridgeSeen: time.Now(), bridgeVersion: "1.13.2"}
	recorder := httptest.NewRecorder()
	s.startSourceSearch(recorder, httptest.NewRequest(http.MethodPost, "/api/source-search", strings.NewReader(`{"provider":"uakino","query":"Фрірен"}`)))
	if recorder.Code != http.StatusConflict || len(s.bridgeQueue) != 0 {
		t.Fatalf("old bridge received a search: %d", recorder.Code)
	}
}

func TestCompletedSearchesDoNotBlockNewSearch(t *testing.T) {
	s := &server{lastBridgeSeen: time.Now(), bridgeVersion: "1.14.0", sourceSearches: make(map[string]*sourceSearchJob)}
	for index := 0; index < 32; index++ {
		id := fmt.Sprint(index)
		s.sourceSearches[id] = &sourceSearchJob{ID: id, State: "done", CreatedAt: time.Now()}
	}
	recorder := httptest.NewRecorder()
	s.startSourceSearch(recorder, httptest.NewRequest(http.MethodPost, "/api/source-search", strings.NewReader(`{"provider":"rezka","query":"Show"}`)))
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("completed searches blocked the new request: %d", recorder.Code)
	}
}

func TestMediaCatalogIsIndependentAndRequiresVersion115(t *testing.T) {
	s := &server{lastBridgeSeen: time.Now(), bridgeVersion: "1.14.0", bridgeSession: bridgeSession{Command: &bridgeCommand{ID: "scan-1"}, State: "ready", Title: "Existing scan"}}
	payload := `{"url":"https://rezka.ag/animation/1-show.html","voices":["42"]}`
	old := httptest.NewRecorder()
	s.startMediaCatalog(old, httptest.NewRequest(http.MethodPost, "/api/reelflow/catalog", strings.NewReader(payload)))
	if old.Code != http.StatusConflict || len(s.bridgeQueue) != 0 {
		t.Fatal("old bridge accepted media request")
	}
	s.bridgeVersion = "1.15.0"
	rec := httptest.NewRecorder()
	s.startMediaCatalog(rec, httptest.NewRequest(http.MethodPost, "/api/reelflow/catalog", strings.NewReader(payload)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var job sourceSearchJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if len(s.bridgeQueue) != 1 || s.bridgeQueue[0].Voices[0] != "42" {
		t.Fatal("voice selection lost")
	}
	s.takeBridgeCommands(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/bridge/commands", nil))
	result := `{"id":"` + job.ID + `","state":"done","catalog":{"title":"Test","voices":[{"id":"42","name":"UA"}],"episodes":[{"page_url":"https://rezka.ag/animation/1-show.html","translator_id":"42","voice":"UA","season":"2","number":26,"title":"Episode"}]}}`
	report := httptest.NewRecorder()
	s.reportSourceSearch(report, httptest.NewRequest(http.MethodPost, "/api/source-search/result", strings.NewReader(result)))
	saved := s.sourceSearches[job.ID]
	if saved.State != "done" || saved.Catalog == nil || saved.Catalog.Episodes[0].Number != 26 {
		t.Fatalf("catalog lost: %+v", saved)
	}
	if s.bridgeSession.State != "ready" || s.bridgeSession.Title != "Existing scan" {
		t.Fatal("media catalog changed normal scan")
	}
}

func TestBackgroundSearchAndCatalogNeverReachAnOldTabBasedBridge(t *testing.T) {
	for _, version := range []string{"1.15.2", "1.16.0"} {
		for _, catalog := range []bool{false, true} {
			s := &server{lastBridgeSeen: time.Now(), bridgeVersion: version}
			w := httptest.NewRecorder()
			if catalog {
				s.startMediaCatalog(w, httptest.NewRequest("POST", "/api/reelflow/catalog", strings.NewReader(`{"background":true,"url":"https://rezka.ag/1-show.html"}`)))
			} else {
				s.startSourceSearch(w, httptest.NewRequest("POST", "/api/source-search", strings.NewReader(`{"background":true,"provider":"rezka","query":"Show"}`)))
			}
			want := http.StatusAccepted
			if version == "1.15.2" {
				want = http.StatusConflict
			}
			if w.Code != want {
				t.Fatalf("version %s catalog %v: %d %s", version, catalog, w.Code, w.Body.String())
			}
			if version == "1.15.2" && len(s.bridgeQueue) != 0 {
				t.Fatal("old bridge received a tab-opening command")
			}
		}
	}
}

// Пошуки, які Firefox узяв і не завершив, раніше тримали місце 15 хвилин:
// 32 таких — і пошук на Rezka відмовляв «забагато пошуків». Тепер через 5 хвилин
// вони — провал і звільняють місце; свіжі незавершені й далі його тримають.
func TestStaleSearchesFreeTheirSlotAfterTimeout(t *testing.T) {
	s := &server{lastBridgeSeen: time.Now(), bridgeVersion: "1.16.0", sourceSearches: make(map[string]*sourceSearchJob)}
	for index := 0; index < sourceSearchLimit; index++ {
		id := fmt.Sprint(index)
		s.sourceSearches[id] = &sourceSearchJob{ID: id, State: "running", CreatedAt: time.Now().Add(-6 * time.Minute)}
	}
	recorder := httptest.NewRecorder()
	s.startSourceSearch(recorder, httptest.NewRequest(http.MethodPost, "/api/source-search", strings.NewReader(`{"provider":"rezka","query":"Show","background":true}`)))
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("stale searches still block: %d %s", recorder.Code, recorder.Body.String())
	}
	if s.sourceSearches["0"] != nil && s.sourceSearches["0"].State != "failed" {
		t.Fatalf("stale search not failed: %+v", s.sourceSearches["0"])
	}

	fresh := &server{lastBridgeSeen: time.Now(), bridgeVersion: "1.16.0", sourceSearches: make(map[string]*sourceSearchJob)}
	for index := 0; index < sourceSearchLimit; index++ {
		id := fmt.Sprint(index)
		fresh.sourceSearches[id] = &sourceSearchJob{ID: id, State: "running", CreatedAt: time.Now().Add(-time.Minute)}
	}
	busy := httptest.NewRecorder()
	fresh.startSourceSearch(busy, httptest.NewRequest(http.MethodPost, "/api/source-search", strings.NewReader(`{"provider":"rezka","query":"Show","background":true}`)))
	if busy.Code != http.StatusTooManyRequests {
		t.Fatalf("fresh running searches lost their slots: %d", busy.Code)
	}
	// Читання сторінки озвучок ділить ті самі місця й теж чекає, а не витісняє пошуки.
	catalog := httptest.NewRecorder()
	fresh.startMediaCatalog(catalog, httptest.NewRequest(http.MethodPost, "/api/reelflow/catalog", strings.NewReader(`{"url":"https://rezka.ag/animation/1-show.html","voices":["42"]}`)))
	if catalog.Code != http.StatusTooManyRequests || len(fresh.sourceSearches) != sourceSearchLimit {
		t.Fatalf("catalog read ignored the limit: %d, %d jobs", catalog.Code, len(fresh.sourceSearches))
	}
}

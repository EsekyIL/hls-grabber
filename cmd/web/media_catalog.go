package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type mediaEpisode struct {
	PageURL      string `json:"page_url"`
	TranslatorID string `json:"translator_id"`
	Voice        string `json:"voice"`
	Season       string `json:"season"`
	Number       int    `json:"number"`
	Title        string `json:"title"`
}

type mediaCatalog struct {
	Title    string             `json:"title"`
	Voices   []bridgeTranslator `json:"voices"`
	Episodes []mediaEpisode     `json:"episodes"`
	Notice   string             `json:"notice"`
}

func (s *server) startMediaCatalog(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Background bool     `json:"background"`
		URL        string   `json:"url"`
		Voices     []string `json:"voices"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	parsed, err := url.Parse(request.URL)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || len(request.URL) > 4096 || len(request.Voices) > 16 {
		writeError(w, http.StatusBadRequest, errors.New("некоректна сторінка або вибрано понад 16 озвучок"))
		return
	}
	bridge := s.currentBridgeStatus()
	if !bridge.Connected {
		writeError(w, http.StatusConflict, errBridgeOffline)
		return
	}
	var major, minor int
	_, _ = fmt.Sscanf(strings.TrimPrefix(bridge.Version, "v"), "%d.%d", &major, &minor)
	if major < 1 || major == 1 && minor < 15 {
		writeError(w, http.StatusConflict, errors.New("потрібен Firefox-міст 1.15.0 або новіший; онови його в Діагностиці грабера"))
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
	id := fmt.Sprintf("media-%d-%d", now.UnixNano(), bridgeCommandSeq.Add(1))
	s.mu.Lock()
	if !s.pruneSourceSearches(now) {
		s.mu.Unlock()
		writeError(w, http.StatusTooManyRequests, errTooManySearches)
		return
	}
	s.sourceSearches[id] = &sourceSearchJob{ID: id, Provider: "media", Query: request.URL, State: "queued", Items: []sourceSearchItem{}, CreatedAt: now}
	s.bridgeQueue = append(s.bridgeQueue, &bridgeCommand{ID: id, Kind: mediaCatalogCommand, URL: request.URL, Voices: request.Voices, CreatedAt: now})
	result := *s.sourceSearches[id]
	s.mu.Unlock()
	writeJSON(w, http.StatusAccepted, result)
}

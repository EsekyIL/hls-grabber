package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type managedDownload struct {
	Key          string `json:"key"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	PageURL      string `json:"page_url"`
	TranslatorID string `json:"translator_id"`
	Voice        string `json:"voice"`
	Season       string `json:"season"`
	Episode      int    `json:"episode"`
	Directory    string `json:"directory"`
	Filename     string `json:"filename"`
	Size         int64  `json:"size"`
}

var masterFilePath = regexp.MustCompile(`^/api/downloads/[0-9a-f]{40}/files/[0-9]+/content$`)

func (item managedDownload) validate() error {
	if !strings.HasPrefix(item.Key, "reelflow:") || len(item.Key) > 200 || strings.TrimSpace(item.Title) == "" {
		return errors.New("некоректна задача ReelFlow")
	}
	if !filepath.IsAbs(item.Directory) || filepath.Base(item.Filename) != item.Filename || item.Filename == "." || item.Filename == "" || strings.ContainsAny(item.Filename, `/\:*?"<>|`) {
		return errors.New("некоректний шлях призначення")
	}
	switch item.Kind {
	case "audio":
		parsed, err := url.Parse(item.PageURL)
		if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || item.TranslatorID == "" || item.Season == "" || item.Episode < 1 || !strings.HasSuffix(item.Filename, ".mka") {
			return errors.New("неповні дані аудіодоріжки")
		}
	case "file":
		parsed, err := url.Parse(item.URL)
		if err != nil {
			return err
		}
		ip := net.ParseIP(parsed.Hostname())
		if parsed.Scheme != "http" || (parsed.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback())) || parsed.User != nil || !masterFilePath.MatchString(parsed.Path) || parsed.RawQuery != "" || item.Size <= 0 {
			return errors.New("потрібна адреса готового файлу NekoDock через локальний тунель")
		}
	default:
		return errors.New("невідомий вид завантаження")
	}
	return nil
}

func (s *server) managedDownloads(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		owner := r.URL.Query().Get("owner")
		if owner == "" || strings.ContainsAny(owner, ":/\\") {
			writeError(w, http.StatusBadRequest, errors.New("некоректний ID тайтлу"))
			return
		}
		prefix := "reelflow:" + owner + ":"
		jobs := []*queueJob{}
		for _, job := range s.queue.snapshot() {
			if strings.HasPrefix(job.ClientKey, prefix) {
				jobs = append(jobs, job)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
		return
	}
	var request struct {
		Items []managedDownload `json:"items"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024*1024)).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	jobs, err := s.queue.enqueueManaged(request.Items)
	if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"jobs": jobs})
}

func (q *queueManager) enqueueManaged(items []managedDownload) ([]*queueJob, error) {
	if len(items) == 0 || len(items) > 1000 {
		return nil, errors.New("вибери від 1 до 1000 файлів")
	}
	for _, item := range items {
		if err := item.validate(); err != nil {
			return nil, err
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	result := make([]*queueJob, 0, len(items))
	created := make([]*queueJob, 0, len(items))
	byKey := map[string]*queueJob{}
	byPath := map[string]*queueJob{}
	for _, job := range q.jobs {
		if job.ClientKey != "" {
			byKey[job.ClientKey] = job
			byPath[strings.ToLower(job.FinalPath)] = job
		}
	}
	for _, item := range items {
		finalPath := filepath.Clean(filepath.Join(item.Directory, item.Filename))
		if existing := byKey[item.Key]; existing != nil {
			if existing.FinalPath != finalPath || existing.Mode != item.Kind || existing.PageURL != item.PageURL || existing.TranslatorID != item.TranslatorID || existing.Season != item.Season || existing.Episode != item.Episode || (item.Kind == "file" && (existing.URL != item.URL || existing.ExpectedSize != item.Size)) {
				return nil, errors.New("ключ завдання вже використовується іншими даними")
			}
			copy := *existing
			result = append(result, &copy)
			continue
		}
		if byPath[strings.ToLower(finalPath)] != nil {
			return nil, fmt.Errorf("файл уже зарезервований іншою задачею: %s", finalPath)
		}
		if _, err := os.Stat(finalPath); err == nil {
			return nil, fmt.Errorf("файл уже існує: %s", finalPath)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		job := &queueJob{ID: fmt.Sprintf("rf-%d-%d", time.Now().UnixNano(), len(created)), ClientKey: item.Key, Mode: item.Kind, URL: item.URL, PageURL: item.PageURL, TranslatorID: item.TranslatorID, Voice: item.Voice, Season: item.Season, Episode: item.Episode, OutputDir: item.Directory, FinalPath: finalPath, ExpectedSize: item.Size, Title: item.Title, State: "pending", CreatedAt: time.Now(), UpdatedAt: time.Now()}
		created = append(created, job)
		byKey[item.Key] = job
		byPath[strings.ToLower(finalPath)] = job
		copy := *job
		result = append(result, &copy)
	}
	oldLength := len(q.jobs)
	q.jobs = append(q.jobs, created...)
	if err := q.saveLocked(); err != nil {
		q.jobs = q.jobs[:oldLength]
		return nil, err
	}
	q.signal()
	return result, nil
}

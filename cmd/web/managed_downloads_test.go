package main

import (
	"context"
	"hls-grabber/internal/config"
	"os"
	"path/filepath"
	"testing"
)

func TestManagedQueueIsIdempotentAndRejectsPathCollision(t *testing.T) {
	root := t.TempDir()
	q := &queueManager{cfg: &config.Config{}, wake: make(chan struct{}, 1), path: filepath.Join(root, "queue.json")}
	item := managedDownload{Key: "reelflow:1:test", Kind: "audio", Title: "Title", PageURL: "https://rezka.ag/animation/1-title.html", TranslatorID: "19", Voice: "Voice", Season: "2", Episode: 1, Directory: root, Filename: "S02E01.mka"}
	first, err := q.enqueueManaged([]managedDownload{item})
	if err != nil {
		t.Fatal(err)
	}
	second, err := q.enqueueManaged([]managedDownload{item})
	if err != nil {
		t.Fatal(err)
	}
	if len(q.jobs) != 1 || first[0].ID != second[0].ID {
		t.Fatal("repeated request created duplicate jobs")
	}
	item.Key = "reelflow:1:another-source"
	if _, err = q.enqueueManaged([]managedDownload{item}); err == nil {
		t.Fatal("two sources claimed the same output file")
	}
	item.Filename = "../unsafe.mka"
	if _, err = q.enqueueManaged([]managedDownload{item}); err == nil {
		t.Fatal("path traversal was accepted")
	}
	if _, err = os.Stat(q.path); err != nil {
		t.Fatal(err)
	}
}

func TestManagedAudioResolvesBeforeFirstDownload(t *testing.T) {
	q := testQueue(t, 0, func(_ context.Context, _ *queueJob, url string) error {
		if url != "https://cdn.test/fresh.m3u8" {
			t.Fatalf("download started with unresolved URL %q", url)
		}
		return nil
	})
	q.refresh = func(context.Context, *queueJob) ([]string, error) {
		return []string{"https://cdn.test/fresh.m3u8"}, nil
	}
	job := &queueJob{Mode: "audio", PageURL: "https://rezka.ag/animation/1-title.html", TranslatorID: "19", Season: "2", Episode: 1}
	if err := q.runJob(context.Background(), job); err != nil {
		t.Fatal(err)
	}
}

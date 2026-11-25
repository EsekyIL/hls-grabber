package downloader

import (
	"context"
	"encoding/json"
	"fmt"
	"hls-grabber/internal/config"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMasterDownloadResumesAndHandlesIgnoredRange(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		t.Run(fmt.Sprint(ignore), func(t *testing.T) {
			data := "immutable master content"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Range") != "bytes=9-" {
					t.Errorf("wrong resume header %q", r.Header.Get("Range"))
				}
				if !ignore {
					w.Header().Set("Content-Range", fmt.Sprintf("bytes 9-%d/%d", len(data)-1, len(data)))
					w.WriteHeader(http.StatusPartialContent)
					fmt.Fprint(w, data[9:])
					return
				}
				fmt.Fprint(w, data)
			}))
			defer server.Close()
			target := filepath.Join(t.TempDir(), "master.mkv")
			if err := os.WriteFile(target+".part", []byte(data[:9]), 0600); err != nil {
				t.Fatal(err)
			}
			cfg := config.Default()
			d := New(&cfg)
			if err := d.DownloadFile(context.Background(), server.URL, "Master", target, int64(len(data))); err != nil {
				t.Fatal(err)
			}
			actual, err := os.ReadFile(target)
			if err != nil || string(actual) != data {
				t.Fatalf("master changed: %q %v", actual, err)
			}
		})
	}
}

func TestAudioPipelineWritesOnlyAudio(t *testing.T) {
	ytdlp := os.Getenv("REELFLOW_TEST_YTDLP")
	ffmpeg := os.Getenv("REELFLOW_TEST_FFMPEG")
	ffprobe := os.Getenv("REELFLOW_TEST_FFPROBE")
	if ytdlp == "" || ffmpeg == "" || ffprobe == "" {
		t.Skip("set REELFLOW_TEST_YTDLP, REELFLOW_TEST_FFMPEG and REELFLOW_TEST_FFPROBE for media integration test")
	}
	directory := t.TempDir()
	source := filepath.Join(directory, "clip.mp4")
	command := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=c=black:s=32x32:r=5", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "1", "-c:v", "mpeg4", "-c:a", "aac", "-shortest", source)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %s %v", output, err)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(directory)))
	defer server.Close()
	cfg := config.Default()
	cfg.Paths.YTDLPPath = ytdlp
	cfg.Paths.FFmpegPath = filepath.Dir(ffmpeg)
	target := filepath.Join(directory, "output", "S02E01.mka")
	if err := New(&cfg).DownloadAudio(context.Background(), server.URL+"/clip.mp4", "Test", target); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "stream=codec_type,codec_name:format_tags=title,comment", "-of", "json", target).Output()
	if err != nil {
		t.Fatal(err)
	}
	var probe struct {
		Format struct {
			Tags map[string]string `json:"tags"`
		} `json:"format"`
		Streams []struct {
			Type  string `json:"codec_type"`
			Codec string `json:"codec_name"`
		} `json:"streams"`
	}
	if err = json.Unmarshal(output, &probe); err != nil {
		t.Fatal(err)
	}
	if len(probe.Streams) != 1 || probe.Streams[0].Type != "audio" || probe.Streams[0].Codec != "aac" {
		t.Fatalf("audio was lost or re-encoded: %s", output)
	}
	brandTags := map[string]string{}
	for key, value := range probe.Format.Tags {
		brandTags[strings.ToLower(key)] = value
	}
	if brandTags["title"] != "Reel-Anime.net" || brandTags["comment"] != "Reel-Anime.net" {
		t.Fatalf("missing brand metadata: %s", output)
	}
	files, err := os.ReadDir(filepath.Dir(target))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasPrefix(file.Name(), ".reelflow-audio-") {
			t.Fatal("temporary audio directory was not cleaned")
		}
	}
}

func TestManagedAudioUsesConfiguredFragmentConcurrency(t *testing.T) {
	for _, value := range []int{1, 8, 24, 0, -1} {
		t.Run(fmt.Sprint(value), func(t *testing.T) {
			cfg := config.Default()
			cfg.YTDLP.ConcurrentFragments = value
			args := New(&cfg).audioDownloadArgs("https://example.test/audio.m3u8", "")
			values := map[string]string{}
			for i := 0; i < len(args)-1; i++ {
				if strings.HasPrefix(args[i], "-") {
					values[args[i]] = args[i+1]
				}
			}
			expected := value
			if expected < 1 {
				expected = 1
			}
			if values["--concurrent-fragments"] != fmt.Sprint(expected) {
				t.Fatalf("concurrency missing or changed: %v", args)
			}
			if values["-o"] != "-" || values["-f"] != "bestaudio/best" {
				t.Fatalf("audio streaming changed: %v", args)
			}
			if !strings.Contains(strings.Join(args, " "), "--abort-on-unavailable-fragments") {
				t.Fatal("incomplete fragments accepted")
			}
		})
	}
}

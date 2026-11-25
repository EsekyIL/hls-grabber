package downloader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"hls-grabber/internal/config"
)

var ErrTemporaryHTTP = errors.New("temporary download response")

// DownloadAudio streams yt-dlp's output to ffmpeg. Only the audio container
// is written to disk, including when the source has multiplexed video.
func (d *Downloader) DownloadAudio(ctx context.Context, url, title, finalPath string) error {
	ctx, finish, err := d.beginDownload(ctx)
	if err != nil {
		return err
	}
	defer finish()
	if err := d.cfg.ValidateForSeriesDirectDownloadTo(filepath.Dir(finalPath)); err != nil {
		return err
	}
	if _, err := os.Stat(finalPath); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0755); err != nil {
		return err
	}
	proxies, err := config.ParseProxies(d.cfg.YTDLP.Proxies)
	if err != nil {
		return err
	}
	if len(proxies) == 0 {
		proxies = []string{""}
	}
	var lastErr error
	for _, proxy := range d.proxyOrder(proxies) {
		lastErr = d.audioAttempt(ctx, url, title, finalPath, proxy)
		if lastErr == nil || ctx.Err() != nil {
			return lastErr
		}
	}
	return lastErr
}

func (d *Downloader) audioAttempt(ctx context.Context, url, title, finalPath, proxy string) error {
	tempDir, err := os.MkdirTemp(filepath.Dir(finalPath), ".reelflow-audio-")
	if err != nil {
		return err
	}
	d.registerTempDir(tempDir)
	defer func() { _ = removeAllWithRetry(tempDir); d.unregisterTempDir(tempDir) }()
	temporary := filepath.Join(tempDir, "audio.mka")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ffmpeg := exec.CommandContext(ctx, ffmpegExecutable(d.cfg.Paths.FFmpegPath), "-nostdin", "-hide_banner", "-loglevel", "error", "-i", "pipe:0", "-map", "0:a:0", "-vn", "-c:a", "copy", "-metadata", "title=Reel-Anime.net", "-metadata", "comment=Reel-Anime.net", "-f", "matroska", temporary)
	configureCommand(ffmpeg)
	input, err := ffmpeg.StdinPipe()
	if err != nil {
		return err
	}
	var ffmpegError bytes.Buffer
	ffmpeg.Stderr = &ffmpegError
	args := d.audioDownloadArgs(url, proxy)
	executable, err := filepath.Abs(d.cfg.Paths.YTDLPPath)
	if err != nil {
		return err
	}
	ytdlp := exec.CommandContext(ctx, executable, args...)
	// HLS may create short-lived fragment files even with stdout output.
	// Keep them inside the registered task temp directory for cancellation cleanup.
	ytdlp.Dir = tempDir
	configureCommand(ytdlp)
	ytdlp.Stdout = input
	stderr, err := ytdlp.StderrPipe()
	if err != nil {
		return err
	}
	if err = ffmpeg.Start(); err != nil {
		return err
	}
	if err = ytdlp.Start(); err != nil {
		_ = input.Close()
		cancel()
		_ = ffmpeg.Wait()
		return err
	}
	if err = d.setActiveCommand(ytdlp); err != nil {
		cancel()
		_ = ytdlp.Wait()
		_ = input.Close()
		_ = ffmpeg.Wait()
		return err
	}
	defer d.clearActiveCommand(ytdlp)
	var progress sync.WaitGroup
	progress.Add(1)
	go func() { defer progress.Done(); d.readProgressStream(ctx, stderr, title) }()
	d.emitProgress(ctx, DownloadStats{Status: "starting", Title: title, Message: "Завантаження звуку в MKA"})
	downloadErr := ytdlp.Wait()
	progress.Wait()
	_ = input.Close()
	if downloadErr != nil {
		cancel()
	}
	remuxErr := ffmpeg.Wait()
	if ctx.Err() != nil && downloadErr == nil {
		return ctx.Err()
	}
	if downloadErr != nil {
		return fmt.Errorf("отримання аудіопотоку: %w", downloadErr)
	}
	if remuxErr != nil {
		return fmt.Errorf("MKA: %s (%w)", strings.TrimSpace(ffmpegError.String()), remuxErr)
	}
	info, err := os.Stat(temporary)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return errors.New("порожній аудіофайл")
	}
	if _, err = os.Stat(finalPath); err == nil {
		return errors.New("файл призначення вже існує")
	}
	if err = os.Rename(temporary, finalPath); err != nil {
		return err
	}
	d.emitProgress(ctx, DownloadStats{Status: "finished", Title: title, Message: "MKA збережено", Percent: 100})
	return nil
}

// DownloadFile resumes an immutable NekoDock torrent file using HTTP Range.
func (d *Downloader) DownloadFile(ctx context.Context, url, title, finalPath string, expectedSize int64) error {
	ctx, finish, err := d.beginDownload(ctx)
	if err != nil {
		return err
	}
	defer finish()
	if expectedSize <= 0 {
		return errors.New("розмір файлу невідомий")
	}
	if info, err := os.Stat(finalPath); err == nil {
		if info.Size() == expectedSize {
			return nil
		}
		return errors.New("наявний файл має інший розмір")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(finalPath), 0755); err != nil {
		return err
	}
	partial := finalPath + ".part"
	output, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return err
	}
	defer output.Close()
	info, err := output.Stat()
	if err != nil {
		return err
	}
	offset := info.Size()
	if offset > expectedSize {
		return errors.New("частковий файл більший за джерело")
	}
	if offset < expectedSize {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		if offset > 0 {
			request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.ResponseHeaderTimeout = 30 * time.Second
		defer transport.CloseIdleConnections()
		response, err := (&http.Client{Transport: transport}).Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		switch response.StatusCode {
		case http.StatusPartialContent:
			prefix := "bytes " + strconv.FormatInt(offset, 10) + "-"
			if !strings.HasPrefix(response.Header.Get("Content-Range"), prefix) {
				return errors.New("сервер повернув неправильний діапазон файлу")
			}
		case http.StatusOK:
			offset = 0
			if err = output.Truncate(0); err != nil {
				return err
			}
		default:
			if response.StatusCode == 429 || response.StatusCode >= 500 {
				return fmt.Errorf("%w: HTTP %d", ErrTemporaryHTTP, response.StatusCode)
			}
			return fmt.Errorf("NekoDock: HTTP %d", response.StatusCode)
		}
		if _, err = output.Seek(offset, io.SeekStart); err != nil {
			return err
		}
		reader := &fileProgressReader{reader: response.Body, downloader: d, ctx: ctx, title: title, done: offset, total: expectedSize}
		_, err = io.Copy(output, io.LimitReader(reader, expectedSize-offset+1))
		if err != nil {
			return err
		}
		info, err = output.Stat()
		if err != nil {
			return err
		}
		if info.Size() != expectedSize {
			return fmt.Errorf("%w: отримано %d з %d байтів", io.ErrUnexpectedEOF, info.Size(), expectedSize)
		}
	}
	if err = output.Sync(); err != nil {
		return err
	}
	if err = output.Close(); err != nil {
		return err
	}
	if _, err = os.Stat(finalPath); err == nil {
		return errors.New("файл призначення вже існує")
	}
	if err = os.Rename(partial, finalPath); err != nil {
		return err
	}
	d.emitProgress(ctx, DownloadStats{Status: "finished", Title: title, Percent: 100, Message: "Майстер збережено"})
	return nil
}

type fileProgressReader struct {
	reader      io.Reader
	downloader  *Downloader
	ctx         context.Context
	title       string
	done, total int64
	last        time.Time
}

func (reader *fileProgressReader) Read(buffer []byte) (int, error) {
	for {
		reader.downloader.stateMu.Lock()
		paused := reader.downloader.paused
		reader.downloader.stateMu.Unlock()
		if !paused {
			break
		}
		select {
		case <-reader.ctx.Done():
			return 0, reader.ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	count, err := reader.reader.Read(buffer)
	reader.done += int64(count)
	if time.Since(reader.last) > 250*time.Millisecond {
		reader.last = time.Now()
		reader.downloader.emitProgress(reader.ctx, DownloadStats{Status: "downloading", Title: reader.title, DownloadedBytes: reader.done, TotalBytes: reader.total, Percent: float64(reader.done) * 100 / float64(reader.total)})
	}
	return count, err
}

// Keep managed MKA downloads at the same fragment parallelism as normal downloads.
func (d *Downloader) audioDownloadArgs(url, proxy string) []string {
	fragments := d.cfg.YTDLP.ConcurrentFragments
	if fragments < 1 {
		fragments = 1
	}
	args := []string{"--no-playlist", "--concurrent-fragments", strconv.Itoa(fragments), "--ffmpeg-location", d.cfg.Paths.FFmpegPath, "--no-part", "--newline", "--progress", "--progress-template", progressPrefix + "%(progress.downloaded_bytes)s|%(progress.total_bytes)s|%(progress.total_bytes_estimate)s|%(progress.speed)s|%(progress.eta)s|%(progress.fragment_index)s|%(progress.fragment_count)s", "--abort-on-unavailable-fragments", "--retries", fmt.Sprint(d.cfg.YTDLP.Retries), "--fragment-retries", fmt.Sprint(d.cfg.YTDLP.FragmentRetries), "-f", "bestaudio/best", "-o", "-"}
	if d.cfg.YTDLP.CookiesFromBrowser != "" {
		args = append(args, "--cookies-from-browser", d.cfg.YTDLP.CookiesFromBrowser)
	}
	if proxy != "" {
		args = append(args, "--proxy", proxy)
	}
	args = append(args, "--", url)
	return args
}

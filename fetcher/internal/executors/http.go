package executors

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/sanitize"
)

const defaultHTTPStallTimeout = 105 * time.Second

// HTTP — исполнитель рецепта http: скачивание через net/http с Range-резюмом и таймаутом.
type HTTP struct {
	CFG          config.HTTP
	MaxSize      int64
	Log          *slog.Logger
	HC           *http.Client
	StallTimeout time.Duration
}

// NewHTTP создаёт http-исполнителя с общим лимитом размера maxSize байт.
func NewHTTP(cfg config.HTTP, maxSize int64, log *slog.Logger) *HTTP {
	if maxSize <= 0 {
		maxSize = 4 << 30
	}
	timeout := cfg.Timeout.D()
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	return &HTTP{CFG: cfg, MaxSize: maxSize, Log: log, HC: &http.Client{Timeout: timeout}}
}

func (h *HTTP) httpClient() *http.Client {
	if h.HC != nil {
		return h.HC
	}
	return http.DefaultClient
}

// Fetch скачивает URL в workDir с докачкой по Range при наличии .part.
func (h *HTTP) Fetch(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
	report(progress, model.StatusSearching)
	rawURL := strings.TrimSpace(recipe.URL)
	if rawURL == "" {
		return model.FetchResult{}, errors.New("http-рецепт без url")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return model.FetchResult{}, fmt.Errorf("http-рецепт: некорректный URL %s", sanitize.URLString(rawURL))
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return model.FetchResult{}, fmt.Errorf("http-рецепт: неподдерживаемая схема %q", u.Scheme)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return model.FetchResult{}, fmt.Errorf("mkdir workdir: %w", err)
	}
	name := chooseHTTPName(u, track)
	finalPath := filepath.Join(workDir, name)
	partPath := finalPath + ".part"
	var offset int64
	if st, err := os.Stat(partPath); err == nil && st.Mode().IsRegular() {
		offset = st.Size()
	}

	timeout := h.CFG.Timeout.D()
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(waitCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return model.FetchResult{}, fmt.Errorf("http-рецепт: некорректный URL %s", sanitize.URL(u))
	}
	ua := h.CFG.UserAgent
	if ua == "" {
		ua = "ponify-fetcher/1"
	}
	req.Header.Set("User-Agent", ua)
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	if h.Log != nil {
		h.Log.Debug("http скачивание", "isrc", track.Label(), "url", sanitize.URL(u), "offset", offset)
	}
	report(progress, model.StatusDownloading)
	resp, err := h.httpClient().Do(req)
	if err != nil {
		if waitCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return model.FetchResult{}, fmt.Errorf("http: таймаут подключения (%s)", timeout)
		}
		if waitCtx.Err() == context.Canceled || ctx.Err() != nil {
			return model.FetchResult{}, waitCtx.Err()
		}
		return model.FetchResult{}, fmt.Errorf("http GET: %w", sanitize.HTTPError(u, err))
	}
	defer resp.Body.Close()

	maxSize := h.MaxSize
	if maxSize <= 0 {
		maxSize = 4 << 30
	}
	appendMode := false
	switch resp.StatusCode {
	case http.StatusPartialContent:
		if offset == 0 {
			return model.FetchResult{}, errors.New("http: неожиданный 206 без Range")
		}
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			start := parseContentRangeStart(cr)
			if start >= 0 && start != offset {
				return model.FetchResult{}, fmt.Errorf("http: Content-Range начинается с %d, ожидалось %d", start, offset)
			}
		}
		appendMode = true
	case http.StatusOK:
		// Сервер игнорирует Range — начинаем с нуля.
		offset = 0
	case http.StatusRequestedRangeNotSatisfiable:
		if offset > 0 {
			if total := parseContentRangeTotal(resp.Header.Get("Content-Range")); total >= 0 && total != offset {
				return model.FetchResult{}, fmt.Errorf("http: статус 416, но .part %d байт не совпадает с полным размером %d", offset, total)
			}
			// Файл уже скачан полностью.
			if err := os.Rename(partPath, finalPath); err != nil {
				return model.FetchResult{}, fmt.Errorf("http: rename готового .part: %w", err)
			}
			return model.FetchResult{Path: finalPath, SourceType: "http"}, nil
		}
		return model.FetchResult{}, errors.New("http: статус 416 при пустом запросе")
	default:
		return model.FetchResult{}, fmt.Errorf("http: статус %d", resp.StatusCode)
	}
	if resp.ContentLength >= 0 && offset+resp.ContentLength > maxSize {
		return model.FetchResult{}, fmt.Errorf("http: размер %d превышает лимит %d", offset+resp.ContentLength, maxSize)
	}

	flags := os.O_CREATE | os.O_WRONLY
	if appendMode {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(partPath, flags, 0o644)
	if err != nil {
		return model.FetchResult{}, fmt.Errorf("открытие .part: %w", err)
	}
	written := offset
	totalBytes := int64(-1)
	if resp.ContentLength >= 0 {
		totalBytes = offset + resp.ContentLength
	}
	stallTimeout := h.StallTimeout
	if stallTimeout <= 0 {
		stallTimeout = defaultHTTPStallTimeout
	}
	var stalled atomic.Bool
	stallTimer := time.AfterFunc(stallTimeout, func() {
		stalled.Store(true)
		cancel()
	})
	defer stallTimer.Stop()

	lastProgressLog := time.Now()
	buf := make([]byte, 1<<20)
	var copyErr error
	for {
		if err := waitCtx.Err(); err != nil {
			copyErr = err
			break
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stallTimer.Reset(stallTimeout)
			if written+int64(n) > maxSize {
				copyErr = fmt.Errorf("http: размер превышает лимит %d", maxSize)
				break
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				copyErr = werr
				break
			}
			written += int64(n)
			if h.Log != nil && time.Since(lastProgressLog) >= 5*time.Second {
				lastProgressLog = time.Now()
				h.Log.Info("http прогресс", "isrc", track.Label(), "bytes", written, "total", totalBytes)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			copyErr = rerr
			break
		}
	}
	stallTimer.Stop()
	if copyErr == nil {
		if err := f.Sync(); err != nil {
			copyErr = err
		}
	}
	cerr := f.Close()
	if copyErr == nil {
		copyErr = cerr
	}
	if copyErr != nil {
		if stalled.Load() && ctx.Err() == nil {
			return model.FetchResult{}, fmt.Errorf("http: нет прогресса %s (stall); частичный файл сохранён для докачки", stallTimeout)
		}
		if waitCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return model.FetchResult{}, fmt.Errorf("http: таймаут скачивания (%s); частичный файл сохранён для докачки", timeout)
		}
		return model.FetchResult{}, fmt.Errorf("http скачивание: %s; частичный файл сохранён для докачки", sanitize.TextURLs(copyErr.Error()))
	}
	if written == 0 {
		_ = os.Remove(partPath)
		return model.FetchResult{}, errors.New("http: получен пустой файл")
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		return model.FetchResult{}, fmt.Errorf("http: rename .part: %w", err)
	}
	if h.Log != nil {
		h.Log.Info("http скачан", "isrc", track.Label(), "bytes", written)
	}
	return model.FetchResult{Path: finalPath, SourceType: "http"}, nil
}

func parseContentRangeTotal(cr string) int64 {
	// "bytes */200"
	cr = strings.TrimSpace(cr)
	if cr == "" {
		return -1
	}
	low := strings.ToLower(cr)
	if !strings.HasPrefix(low, "bytes ") {
		return -1
	}
	rest := strings.TrimSpace(cr[len("bytes "):])
	if !strings.HasPrefix(rest, "*/") {
		return -1
	}
	v, err := strconv.ParseInt(strings.TrimSpace(rest[2:]), 10, 64)
	if err != nil || v < 0 {
		return -1
	}
	return v
}

func parseContentRangeStart(cr string) int64 {
	// "bytes 100-199/200"
	cr = strings.TrimSpace(cr)
	if !strings.HasPrefix(strings.ToLower(cr), "bytes ") {
		return -1
	}
	rest := strings.TrimSpace(cr[len("bytes "):])
	end := strings.IndexAny(rest, "-/ ")
	if end <= 0 {
		return -1
	}
	v, err := strconv.ParseInt(rest[:end], 10, 64)
	if err != nil {
		return -1
	}
	return v
}

func chooseHTTPName(u *url.URL, track model.Track) string {
	base := path.Base(u.Path)
	if decoded, err := url.PathUnescape(base); err == nil {
		base = decoded
	}
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == "/" {
		ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(track.Format)), ".")
		if ext == "" {
			ext = "bin"
		}
		id := track.ISRC
		if id == "" {
			id = track.ID
		}
		if id == "" {
			id = "download"
		}
		return sanitizeFileComponent(id) + "." + ext
	}
	return sanitizeFileComponent(base)
}

func sanitizeFileComponent(s string) string {
	s = strings.ReplaceAll(s, "/", "_")
	s = strings.ReplaceAll(s, "\\", "_")
	s = strings.ReplaceAll(s, "\x00", "_")
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return "download.bin"
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

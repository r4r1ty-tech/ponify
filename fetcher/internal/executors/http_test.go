package executors

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

func TestHTTPDownloadAndResume(t *testing.T) {
	content := "0123456789abcdefghij"
	var rangeHeader atomic.Value
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		rng := r.Header.Get("Range")
		rangeHeader.Store(rng)
		if rng == "bytes=10-" {
			w.Header().Set("Content-Range", "bytes 10-19/20")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte(content[10:]))
			return
		}
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	work := t.TempDir()
	// Заранее есть частично скачанный .part (первые 10 байт).
	part := filepath.Join(work, "file.flac.part")
	if err := os.WriteFile(part, []byte(content[:10]), 0o644); err != nil {
		t.Fatal(err)
	}
	h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, nil)
	res, err := h.Fetch(context.Background(), model.Track{ISRC: "T", Format: "flac"}, model.Recipe{Type: "http", URL: srv.URL + "/music/file.flac"}, work, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.SourceType != "http" || filepath.Base(res.Path) != "file.flac" {
		t.Fatalf("res=%+v", res)
	}
	data, _ := os.ReadFile(res.Path)
	if string(data) != content {
		t.Fatalf("содержимое=%q", data)
	}
	if rangeHeader.Load() != "bytes=10-" {
		t.Fatalf("Range=%v", rangeHeader.Load())
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf(".part не удалён после rename: %v", err)
	}
}

func TestHTTPServerIgnoresRange(t *testing.T) {
	content := "full-content"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "x.part"), []byte("old-partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, nil)
	res, err := h.Fetch(context.Background(), model.Track{Format: "mp3"}, model.Recipe{URL: srv.URL + "/x.mp3"}, work, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	data, _ := os.ReadFile(res.Path)
	if string(data) != content {
		t.Fatalf("сервер проигнорировал Range, файл должен быть перезаписан: %q", data)
	}
}

func TestHTTP416CompletePart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
	}))
	defer srv.Close()
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "done.flac.part"), []byte("complete"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, nil)
	res, err := h.Fetch(context.Background(), model.Track{}, model.Recipe{URL: srv.URL + "/done.flac"}, work, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	data, _ := os.ReadFile(res.Path)
	if string(data) != "complete" {
		t.Fatalf("data=%q", data)
	}
}

func TestHTTPErrors(t *testing.T) {
	t.Run("500", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()
		h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, nil)
		if _, err := h.Fetch(context.Background(), model.Track{}, model.Recipe{URL: srv.URL + "/a.flac"}, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "статус 500") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("превышен лимит размера", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", 100)))
		}))
		defer srv.Close()
		cfg := config.Default().HTTP
		h := NewHTTP(cfg, 10, nil)
		if _, err := h.Fetch(context.Background(), model.Track{}, model.Recipe{URL: srv.URL + "/big.flac"}, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "лимит") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("таймаут сохраняет .part", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte("partial"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
		}))
		defer srv.Close()
		cfg := config.Default().HTTP
		cfg.Timeout = config.Duration(120 * time.Millisecond)
		work := t.TempDir()
		h := NewHTTP(cfg, config.Default().MaxSizeBytes, nil)
		_, err := h.Fetch(context.Background(), model.Track{}, model.Recipe{URL: srv.URL + "/slow.flac"}, work, nil)
		if err == nil {
			t.Fatal("ожидалась ошибка таймаута")
		}
		st, serr := os.Stat(filepath.Join(work, "slow.flac.part"))
		if serr != nil || st.Size() == 0 {
			t.Fatalf("частичный файл должен сохраниться: %v", serr)
		}
	})
	t.Run("некорректная схема", func(t *testing.T) {
		h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, nil)
		if _, err := h.Fetch(context.Background(), model.Track{}, model.Recipe{URL: "ftp://example.org/a"}, t.TempDir(), nil); err == nil {
			t.Fatal("ожидалась ошибка схемы")
		}
	})
}

func TestHTTPFilenameFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("x"))
	}))
	defer srv.Close()
	work := t.TempDir()
	h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, nil)
	res, err := h.Fetch(context.Background(), model.Track{ISRC: "AB/CD", Format: "opus"}, model.Recipe{URL: srv.URL + "/"}, work, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if filepath.Dir(res.Path) != work || !strings.HasSuffix(res.Path, ".opus") {
		t.Fatalf("res=%q", res.Path)
	}
}

func TestHTTPErrorSanitizesQuerySecret(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, log)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Порт 1 закрыт: ошибка соединения содержит URL в *url.Error.
	_, err := h.Fetch(ctx, model.Track{ISRC: "S"}, model.Recipe{URL: "http://127.0.0.1:1/file.flac?token=SECRET123&sig=SECRET456"}, t.TempDir(), nil)
	if err == nil {
		t.Fatal("ожидалась ошибка соединения")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("секрет в тексте ошибки: %v", err)
	}
	if !strings.Contains(err.Error(), "http://127.0.0.1:1/file.flac") {
		t.Fatalf("санитизированный URL потерян: %v", err)
	}
	if strings.Contains(buf.String(), "SECRET") {
		t.Fatalf("секрет в логах: %s", buf.String())
	}
}

func TestHTTP416ChecksContentRangeTotal(t *testing.T) {
	withTotal := func(total string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if total != "" {
				w.Header().Set("Content-Range", "bytes */"+total)
			}
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		}))
	}
	t.Run("total совпадает", func(t *testing.T) {
		srv := withTotal("20")
		defer srv.Close()
		work := t.TempDir()
		if err := os.WriteFile(filepath.Join(work, "done.flac.part"), []byte("01234567890123456789"), 0o644); err != nil {
			t.Fatal(err)
		}
		h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, nil)
		if _, err := h.Fetch(context.Background(), model.Track{}, model.Recipe{URL: srv.URL + "/done.flac"}, work, nil); err != nil {
			t.Fatalf("Fetch: %v", err)
		}
	})
	t.Run("total не совпадает", func(t *testing.T) {
		srv := withTotal("20")
		defer srv.Close()
		work := t.TempDir()
		if err := os.WriteFile(filepath.Join(work, "done.flac.part"), []byte("0123456789"), 0o644); err != nil {
			t.Fatal(err)
		}
		h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, nil)
		_, err := h.Fetch(context.Background(), model.Track{}, model.Recipe{URL: srv.URL + "/done.flac"}, work, nil)
		if err == nil || !strings.Contains(err.Error(), "не совпадает с полным размером") {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestHTTPStallTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("chunk"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		time.Sleep(500 * time.Millisecond)
	}))
	defer srv.Close()
	h := NewHTTP(config.Default().HTTP, config.Default().MaxSizeBytes, nil)
	h.StallTimeout = 80 * time.Millisecond
	_, err := h.Fetch(context.Background(), model.Track{ISRC: "STALL"}, model.Recipe{URL: srv.URL + "/stall.flac"}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "stall") {
		t.Fatalf("ожидалась stall-ошибка, получено: %v", err)
	}
}

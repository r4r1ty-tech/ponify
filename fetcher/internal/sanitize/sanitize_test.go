package sanitize

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestURLAndTextURLs(t *testing.T) {
	u, err := url.Parse("https://user:pass@example.org/path/file.flac?token=SECRET&x=1#frag")
	if err != nil {
		t.Fatal(err)
	}
	got := URL(u)
	if got != "https://example.org/path/file.flac" || strings.Contains(got, "SECRET") || strings.Contains(got, "pass") {
		t.Fatalf("URL=%q", got)
	}
	text := "ERROR downloading https://example.org/v?token=SECRET&sig=SECRET2: 403 for user:pass@host/x"
	red := TextURLs(text)
	if strings.Contains(red, "SECRET") || !strings.Contains(red, "https://example.org/v") {
		t.Fatalf("TextURLs=%q", red)
	}
}

func TestHTTPErrorMasksURL(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1:9/file.flac?token=SECRET")
	inner := errors.New("connection refused")
	urlErr := &url.Error{Op: "Get", URL: u.String(), Err: inner}
	err := HTTPError(u, urlErr)
	if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "http://127.0.0.1:9/file.flac") {
		t.Fatalf("err=%v", err)
	}
	ctxErr := &url.Error{Op: "Get", URL: u.String(), Err: context.DeadlineExceeded}
	if err := HTTPError(u, ctxErr); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "SECRET") {
		t.Fatalf("ctx err=%v is=%v", err, errors.Is(err, context.DeadlineExceeded))
	}
}

func TestHTTPErrorPreservesUnwrapForNonURLError(t *testing.T) {
	sentinel := errors.New("dial failed for https://user:pass@example.org/x?token=SECRET")
	u, _ := url.Parse("http://example.org/x?token=SECRET")
	err := HTTPError(u, sentinel)
	if err == nil || !errors.Is(err, sentinel) {
		t.Fatalf("ожидался Unwrap к исходной ошибке: %v", err)
	}
	if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), "pass") {
		t.Fatalf("секрет в ошибке: %v", err)
	}
	if !strings.Contains(err.Error(), "https://example.org/x") {
		t.Fatalf("санитизированный URL потерян: %v", err)
	}
}

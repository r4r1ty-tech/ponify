package executors

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

func TestParseYTDLPProgress(t *testing.T) {
	p, ok := parseYTDLPProgress("[download]  47.2% of 5.12MiB at 1.20MiB/s ETA 00:03")
	if !ok {
		t.Fatalf("expected parseYTDLPProgress to match")
	}
	if p.percent != 47 {
		t.Fatalf("percent = %d, want 47", p.percent)
	}
	if p.totalBytes != 5368709 {
		t.Fatalf("totalBytes = %d, want 5368709", p.totalBytes)
	}
	if p.speedBps != 1258291 {
		t.Fatalf("speedBps = %d, want 1258291", p.speedBps)
	}
	if p.etaSec != 3 {
		t.Fatalf("etaSec = %d, want 3", p.etaSec)
	}

	p2, ok := parseYTDLPProgress("[download]  50.0% of ~ 10.00KiB at 500.00B/s ETA Unknown")
	if !ok {
		t.Fatalf("expected parseYTDLPProgress with ~ and Unknown ETA to match")
	}
	if p2.percent != 50 || p2.totalBytes != 10240 || p2.downloadedBytes != 5120 || p2.speedBps != 500 || p2.etaSec != 10 {
		t.Fatalf("unexpected fallback parse: %+v", p2)
	}

	if _, ok := parseYTDLPProgress("[ExtractAudio] Destination: foo.opus"); ok {
		t.Fatalf("non-progress line should not match")
	}
}

func TestProgressReaderEmitsStructuredProgress(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	track := model.Track{ID: "trk_1", ISRC: "USABC1234567"}
	reporter := newProgressReporter(log, track, "http")

	payload := strings.Repeat("a", 1024)
	pr := newProgressReader(strings.NewReader(payload), 0, 2048, reporter, nil)
	dst := make([]byte, 1024)
	if _, err := io.ReadFull(pr, dst); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	// Повторный вызов в пределах интервала троттлинга не должен писать вторую строку.
	reporter.emit(1536, 2048, 75, 1024, 1)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 throttled log line, got %d: %s", len(lines), buf.String())
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}
	if entry["msg"] != "прогресс загрузки" {
		t.Fatalf("msg = %v", entry["msg"])
	}
	if entry["isrc"] != "USABC1234567" || entry["recipe_type"] != "http" {
		t.Fatalf("unexpected metadata: %v", entry)
	}
	if int64(entry["downloaded_bytes"].(float64)) != 1024 || int64(entry["total_bytes"].(float64)) != 2048 {
		t.Fatalf("unexpected bytes: %v", entry)
	}
	if int(entry["percent"].(float64)) != 50 {
		t.Fatalf("percent = %v, want 50", entry["percent"])
	}
}

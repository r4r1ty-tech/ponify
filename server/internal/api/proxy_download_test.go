package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

func insertProxyTestTrack(t *testing.T, e *testEnv, trackID string, setBody string) {
	t.Helper()
	op := map[string]any{
		"op_id":   "op-" + trackID + "-" + fmt.Sprint(time.Now().UnixNano()),
		"ts":      "2026-12-29T12:00:00.000Z",
		"track_id": trackID,
		"set":     json.RawMessage(setBody),
	}
	raw, err := json.Marshal(map[string]any{"ops": []any{op}})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := e.request(http.MethodPost, "/v1/ops", e.token, raw)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("insert track %s failed: %d %s", trackID, resp.StatusCode, body)
	}
}

func TestProxyDownloadAuthAndValidation(t *testing.T) {
	e := newEnv(t)

	// Missing Authorization header -> 401
	resp, _ := e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_TEST00000001", "", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing auth: got %d, want 401", resp.StatusCode)
	}

	// Invalid Bearer token -> 401
	resp, _ = e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_TEST00000001", "wrong-token", nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token: got %d, want 401", resp.StatusCode)
	}

	// Method not allowed -> 405
	resp, _ = e.request(http.MethodPost, "/v1/proxy/download?track_id=trk_TEST00000001", e.token, nil)
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST method: got %d, want 405", resp.StatusCode)
	}

	// Missing track_id -> 400
	resp, body := e.request(http.MethodGet, "/v1/proxy/download", e.token, nil)
	if resp.StatusCode != http.StatusBadRequest || errorCode(t, body) != "invalid_query" {
		t.Fatalf("missing track_id: got %d %s", resp.StatusCode, body)
	}

	// Invalid quality -> 400
	resp, body = e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_TEST00000001&quality=ultra", e.token, nil)
	if resp.StatusCode != http.StatusBadRequest || errorCode(t, body) != "invalid_query" {
		t.Fatalf("invalid quality: got %d %s", resp.StatusCode, body)
	}
}

func TestProxyDownloadNotFoundAndNoSource(t *testing.T) {
	e := newEnv(t)

	// Unknown track_id -> 404
	resp, body := e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_UNKNOWN00001", e.token, nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, body) != "track_not_found" {
		t.Fatalf("unknown track: got %d %s", resp.StatusCode, body)
	}

	// Track with unsupported torrent source only -> 404
	insertProxyTestTrack(t, e, "trk_TORRENT00001", `{"add":{"title":"T","artists":["A"],"source":{"type":"torrent","infohash":"abc"}}}`)
	resp, body = e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_TORRENT00001", e.token, nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, body) != "source_not_found" {
		t.Fatalf("torrent-only track: got %d %s", resp.StatusCode, body)
	}

	// Deleted track -> 404
	insertProxyTestTrack(t, e, "trk_DELETED00001", `{"add":{"title":"D","artists":["A"],"source":{"type":"http","url":"https://example.invalid/d.flac"}}}`)
	insertProxyTestTrack(t, e, "trk_DELETED00001", `{"deleted":true,"deleted_at":"2026-12-29T12:00:01.000Z"}`)
	resp, body = e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_DELETED00001", e.token, nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, body) != "track_not_found" {
		t.Fatalf("deleted track: got %d %s", resp.StatusCode, body)
	}
}

func TestProxyDownloadZeroDiskAndRange(t *testing.T) {
	payload := make([]byte, 256*1024)
	for i := range payload {
		payload[i] = byte((i*31 + 7) % 251)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/flac")
		http.ServeContent(w, r, "track.flac", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer upstream.Close()

	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)
	t.Setenv("PONIFY_PROXY_ALLOW_PRIVATE_UPSTREAM", "1")

	opts := DefaultOptions()
	e := newEnvWithConfigure(t, opts, nil)

	insertProxyTestTrack(t, e, "trk_HTTP00000001", fmt.Sprintf(
		`{"add":{"title":"Track","artists":["Artist"],"source":{"type":"http","url":%q,"quality":"flac"}}}`,
		upstream.URL+"/track.flac",
	))

	// 1. Full 200 OK zero-disk streaming
	resp, got := e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_HTTP00000001", e.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("200 status=%d, body=%s", resp.StatusCode, got)
	}
	if resp.Header.Get("Content-Type") != "audio/flac" {
		t.Fatalf("Content-Type=%q, want audio/flac", resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("Accept-Ranges=%q, want bytes", resp.Header.Get("Accept-Ranges"))
	}
	if resp.Header.Get("Content-Length") != fmt.Sprint(len(payload)) {
		t.Fatalf("Content-Length=%q, want %d", resp.Header.Get("Content-Length"), len(payload))
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("streamed bytes mismatch: got %d bytes, want %d", len(got), len(payload))
	}

	// 2. Range: bytes=0-15 -> 206 Partial Content
	req, err := http.NewRequest(http.MethodGet, e.srv.URL+"/v1/proxy/download?track_id=trk_HTTP00000001", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Range", "bytes=0-15")
	rangeResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer rangeResp.Body.Close()
	rangeGot, err := io.ReadAll(rangeResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if rangeResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range status=%d, want 206, body=%s", rangeResp.StatusCode, rangeGot)
	}
	wantCR := fmt.Sprintf("bytes 0-15/%d", len(payload))
	if rangeResp.Header.Get("Content-Range") != wantCR {
		t.Fatalf("Content-Range=%q, want %q", rangeResp.Header.Get("Content-Range"), wantCR)
	}
	if rangeResp.Header.Get("Content-Length") != "16" {
		t.Fatalf("range Content-Length=%q, want 16", rangeResp.Header.Get("Content-Length"))
	}
	if rangeResp.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("range Accept-Ranges=%q, want bytes", rangeResp.Header.Get("Accept-Ranges"))
	}
	if rangeResp.Header.Get("Content-Type") != "audio/flac" {
		t.Fatalf("range Content-Type=%q, want audio/flac", rangeResp.Header.Get("Content-Type"))
	}
	if !bytes.Equal(rangeGot, payload[:16]) {
		t.Fatalf("range bytes=%x, want %x", rangeGot, payload[:16])
	}

	// 3. Verify no temporary files were created on disk.
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected zero temp files in TMPDIR, found %d", len(entries))
	}
}

func TestProxyDownloadQualitySelectionAndYouTube(t *testing.T) {
	flacBytes := []byte("FLAC-LOSSLESS-DATA")
	opusBytes := []byte("OPUS-YOUTUBE-DATA")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lossless.flac":
			w.Header().Set("Content-Type", "audio/flac")
			_, _ = w.Write(flacBytes)
		case "/yt.opus":
			w.Header().Set("Content-Type", "audio/opus")
			_, _ = w.Write(opusBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	binDir := t.TempDir()
	mockYtdlp := filepath.Join(binDir, "yt-dlp")
	script := fmt.Sprintf("#!/bin/sh\necho %q\n", upstream.URL+"/yt.opus")
	if err := os.WriteFile(mockYtdlp, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	opts := DefaultOptions()
	opts.ProxyAllowPrivateUpstream = true
	opts.ProxyYtdlpBin = mockYtdlp
	e := newEnvWithConfigure(t, opts, nil)

	insertProxyTestTrack(t, e, "trk_QUAL00000001", fmt.Sprintf(
		`{"add":{"title":"Q","artists":["A"],"source":{"type":"http","url":%q,"quality":"flac_16_44100"},"alt_sources":[{"type":"youtube","video_id":"dQw4w9WgXcQ","quality":"opus_128"}]}}`,
		upstream.URL+"/lossless.flac",
	))

	// best -> lossless http
	resp, got := e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_QUAL00000001&quality=best", e.token, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, flacBytes) {
		t.Fatalf("quality=best: %d %q", resp.StatusCode, got)
	}

	// lossless -> lossless http
	resp, got = e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_QUAL00000001&quality=lossless", e.token, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, flacBytes) {
		t.Fatalf("quality=lossless: %d %q", resp.StatusCode, got)
	}

	// lossy -> youtube via yt-dlp
	resp, got = e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_QUAL00000001&quality=lossy", e.token, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, opusBytes) {
		t.Fatalf("quality=lossy: %d %q", resp.StatusCode, got)
	}
	if resp.Header.Get("Content-Type") != "audio/opus" {
		t.Fatalf("youtube Content-Type=%q, want audio/opus", resp.Header.Get("Content-Type"))
	}

	// Ensure no temp files created during YouTube proxy streaming.
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected zero temp files in TMPDIR, found %d", len(entries))
	}
}

func TestProxyDownloadYouTubeErrors(t *testing.T) {
	// 1. Missing yt-dlp binary -> 503
	opts1 := DefaultOptions()
	opts1.ProxyAllowPrivateUpstream = true
	opts1.ProxyYtdlpBin = filepath.Join(t.TempDir(), "does-not-exist-yt-dlp")
	e1 := newEnvWithConfigure(t, opts1, nil)
	insertProxyTestTrack(t, e1, "trk_YT0000000001", `{"add":{"title":"Y","artists":["A"],"source":{"type":"youtube","video_id":"abc123"}}}`)

	resp, body := e1.request(http.MethodGet, "/v1/proxy/download?track_id=trk_YT0000000001", e1.token, nil)
	if resp.StatusCode != http.StatusServiceUnavailable || errorCode(t, body) != "ytdlp_unavailable" {
		t.Fatalf("missing yt-dlp: got %d %s", resp.StatusCode, body)
	}

	// 2. Failing yt-dlp binary -> 502
	failBin := filepath.Join(t.TempDir(), "yt-dlp-fail")
	if err := os.WriteFile(failBin, []byte("#!/bin/sh\necho 'boom' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts2 := DefaultOptions()
	opts2.ProxyAllowPrivateUpstream = true
	opts2.ProxyYtdlpBin = failBin
	e2 := newEnvWithConfigure(t, opts2, nil)
	insertProxyTestTrack(t, e2, "trk_YT0000000002", `{"add":{"title":"Y","artists":["A"],"source":{"type":"youtube","video_id":"abc123"}}}`)

	resp, body = e2.request(http.MethodGet, "/v1/proxy/download?track_id=trk_YT0000000002", e2.token, nil)
	if resp.StatusCode != http.StatusBadGateway || errorCode(t, body) != "ytdlp_failed" {
		t.Fatalf("failing yt-dlp: got %d %s", resp.StatusCode, body)
	}
}

func TestProxyDownloadSSRFProtection(t *testing.T) {
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("secret"))
	}))
	defer upstream.Close()

	// Ensure private upstream is blocked by default.
	t.Setenv("PONIFY_PROXY_ALLOW_PRIVATE_UPSTREAM", "")
	e := newEnv(t)
	insertProxyTestTrack(t, e, "trk_SSRF00000001", fmt.Sprintf(
		`{"add":{"title":"S","artists":["A"],"source":{"type":"http","url":%q}}}`,
		upstream.URL+"/secret.flac",
	))

	resp, body := e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_SSRF00000001&url=http://127.0.0.1:1/evil", e.token, nil)
	if resp.StatusCode != http.StatusBadGateway || errorCode(t, body) != "upstream_blocked" {
		t.Fatalf("expected 502 upstream_blocked, got %d %s", resp.StatusCode, body)
	}
	if hits.Load() != 0 {
		t.Fatalf("upstream should not have been contacted, got %d hits", hits.Load())
	}

	// YouTube source with non-YouTube URL must be rejected before yt-dlp is invoked.
	insertProxyTestTrack(t, e, "trk_SSRF00000002", `{"add":{"title":"S2","artists":["A"],"source":{"type":"youtube","url":"http://127.0.0.1:8080/evil"}}}`)
	resp, body = e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_SSRF00000002", e.token, nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, body) != "source_not_found" {
		t.Fatalf("non-youtube url in youtube source: got %d %s", resp.StatusCode, body)
	}
}

func TestProxyDownloadConcurrencyLimits(t *testing.T) {
	started := make(chan struct{}, 10)
	release := make(chan struct{})
	var closeOnce sync.Once
	defer closeOnce.Do(func() { close(release) })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		started <- struct{}{}
		select {
		case <-release:
			_, _ = w.Write([]byte("done"))
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()

	opts := DefaultOptions()
	opts.ProxyAllowPrivateUpstream = true
	opts.ProxyMaxGlobal = 4
	opts.ProxyMaxPerUser = 2
	e := newEnvWithConfigure(t, opts, nil)

	// Create 3 distinct users: u1 (with 2 devices), u2, u3.
	createUserDevice := func(chlID, tgID, devID, tok string) {
		t.Helper()
		if err := e.st.CreateChallenge(store.AuthChallenge{
			ChallengeID:     chlID,
			Kind:            store.ChallengeKindTelegram,
			PollTokenSHA256: protocol.HashToken("poll-" + chlID),
			DeviceID:        devID,
			DeviceName:      devID,
			Platform:        "linux",
			CreatedAt:       "2026-12-29T12:00:00.000Z",
			ExpiresAt:       "2026-12-29T12:10:00.000Z",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.ApproveTelegramChallenge(chlID, tgID, "User "+tgID, "user"+tgID, "2026-12-29T12:00:05.000Z"); err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.ConsumeChallenge(chlID, protocol.HashToken("poll-"+chlID), protocol.HashToken(tok), "2026-12-29T12:00:10.000Z"); err != nil {
			t.Fatal(err)
		}
	}

	tokU1A := "tok-u1-a-0123456789"
	tokU1B := "tok-u1-b-0123456789"
	tokU2 := "tok-u2-0123456789"
	tokU3 := "tok-u3-0123456789"
	createUserDevice("chl_u1a", "10001", "u1-dev-a", tokU1A)
	createUserDevice("chl_u1b", "10001", "u1-dev-b", tokU1B)
	createUserDevice("chl_u2", "10002", "u2-dev", tokU2)
	createUserDevice("chl_u3", "10003", "u3-dev", tokU3)

	insertProxyTestTrack(t, e, "trk_LIM000000001", fmt.Sprintf(
		`{"add":{"title":"L","artists":["A"],"source":{"type":"http","url":%q}}}`,
		upstream.URL+"/slow.mp3",
	))

	startStream := func(tok string) chan int {
		done := make(chan int, 1)
		go func() {
			req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/v1/proxy/download?track_id=trk_LIM000000001", nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				done <- 0
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			done <- resp.StatusCode
		}()
		return done
	}

	// Open 2 streams for user-1 (reaches per-user limit = 2).
	d1 := startStream(tokU1A)
	d2 := startStream(tokU1B)
	<-started
	<-started

	// 3rd stream for user-1 -> 429 + Retry-After
	resp, body := e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_LIM000000001", tokU1A, nil)
	if resp.StatusCode != http.StatusTooManyRequests || errorCode(t, body) != "too_many_streams" {
		t.Fatalf("per-user limit: got %d %s", resp.StatusCode, body)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429")
	}

	// Open 2 streams for user-2 (reaches global limit = 4).
	d3 := startStream(tokU2)
	d4 := startStream(tokU2)
	<-started
	<-started

	// Stream for user-3 -> 429 global limit + Retry-After
	resp, body = e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_LIM000000001", tokU3, nil)
	if resp.StatusCode != http.StatusTooManyRequests || errorCode(t, body) != "too_many_streams" {
		t.Fatalf("global limit: got %d %s", resp.StatusCode, body)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on global 429")
	}

	// Release all active streams and verify they finished with 200.
	closeOnce.Do(func() { close(release) })
	for i, ch := range []chan int{d1, d2, d3, d4} {
		if code := <-ch; code != http.StatusOK {
			t.Fatalf("stream %d status=%d, want 200", i+1, code)
		}
	}

	// Now user-3 can stream again (slots released).
	d5 := startStream(tokU3)
	<-started
	if code := <-d5; code != http.StatusOK {
		t.Fatalf("post-release stream status=%d, want 200", code)
	}
}

func TestProxyDownloadDisabledAndHealthz(t *testing.T) {
	opts := DefaultOptions()
	opts.ProxyDisabled = true
	e := newEnvWithConfigure(t, opts, nil)

	resp, body := e.request(http.MethodGet, "/healthz", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status %d", resp.StatusCode)
	}
	var h struct {
		Features []string `json:"features"`
	}
	if err := json.Unmarshal(body, &h); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(h.Features, "proxy_download") {
		t.Fatalf("expected proxy_download to be omitted when disabled, got %v", h.Features)
	}

	resp, body = e.request(http.MethodGet, "/v1/proxy/download?track_id=trk_TEST00000001", e.token, nil)
	if resp.StatusCode != http.StatusServiceUnavailable || errorCode(t, body) != "proxy_download_disabled" {
		t.Fatalf("disabled proxy: got %d %s", resp.StatusCode, body)
	}
}

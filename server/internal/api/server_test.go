package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

type testEnv struct {
	t      *testing.T
	st     *store.Store
	api    *Server
	srv    *httptest.Server
	logBuf *bytes.Buffer
	token  string
}

func newEnv(t *testing.T) *testEnv {
	return newEnvWithConfigure(t, DefaultOptions(), nil)
}

// newEnvWithConfigure builds the server; configure runs before httptest.Server
// starts so tests never mutate Server fields concurrently with handlers.
func newEnvWithConfigure(t *testing.T, opts Options, configure func(*Server, *store.Store)) *testEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "manifest.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	buf := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	token := "test-token-laptop-0123456789"
	if err := st.UpsertDeviceToken("laptop", protocol.HashToken(token), "2026-12-29T12:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertDeviceToken("phone", protocol.HashToken("test-token-phone-0123456789"), "2026-12-29T12:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	api := New(st, logger, "test-version", opts)
	// Fixed clock keeps tests independent of wall-clock date and TZ.
	fixedNow := time.Date(2026, 12, 29, 12, 0, 30, 0, time.UTC)
	api.now = func() time.Time { return fixedNow }
	if configure != nil {
		configure(api, st)
	}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return &testEnv{t: t, st: st, api: api, srv: srv, logBuf: buf, token: token}
}

func (e *testEnv) request(method, path, token string, body []byte) (*http.Response, []byte) {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rdr)
	if err != nil {
		e.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp, data
}

func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var env errorEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("not error envelope: %s", body)
	}
	return env.Error.Code
}

func TestHealthAndTimeWithoutAuth(t *testing.T) {
	e := newEnv(t)
	resp, body := e.request("GET", "/healthz", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("healthz status %d", resp.StatusCode)
	}
	var h map[string]any
	if err := json.Unmarshal(body, &h); err != nil || h["status"] != "ok" || h["version"] != "test-version" {
		t.Fatalf("bad healthz: %s", body)
	}
	if h["protocol"] != float64(2) {
		t.Fatalf("healthz protocol=%v, want 2: %s", h["protocol"], body)
	}
	features, ok := h["features"].([]any)
	want := []string{"album_completion", "artwork", "lyrics", "synced_lyrics", "auth", "connect", "stats", "auth_pair", "proxy_download"}
	if !ok || len(features) != len(want) {
		t.Fatalf("healthz features=%v, want %v: %s", h["features"], want, body)
	}
	for i, w := range want {
		if features[i] != w {
			t.Fatalf("healthz features[%d]=%v, want %q: %s", i, features[i], w, body)
		}
	}
	resp, body = e.request("GET", "/v1/time", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("time status %d", resp.StatusCode)
	}
	var tm struct {
		Time   string `json:"time"`
		UnixMS int64  `json:"unix_ms"`
	}
	if err := json.Unmarshal(body, &tm); err != nil || !protocol.ValidTS(tm.Time) || tm.UnixMS == 0 {
		t.Fatalf("bad time: %s", body)
	}
	resp, body = e.request("POST", "/healthz", "", nil)
	if resp.StatusCode != 405 || errorCode(t, body) != "method_not_allowed" {
		t.Fatalf("expected 405 JSON, got %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/nope", "", nil)
	if resp.StatusCode != 404 || errorCode(t, body) != "not_found" {
		t.Fatalf("expected 404 JSON, got %d %s", resp.StatusCode, body)
	}
}

func TestAuth(t *testing.T) {
	e := newEnv(t)
	resp, body := e.request("GET", "/v1/snapshot", "", nil)
	if resp.StatusCode != 401 || errorCode(t, body) != "unauthorized" {
		t.Fatalf("missing token: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", "wrong-token", nil)
	if resp.StatusCode != 401 || errorCode(t, body) != "unauthorized" {
		t.Fatalf("wrong token: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("valid token: %d %s", resp.StatusCode, body)
	}
	// Revoked device -> 403.
	if _, err := e.st.RevokeDevice("laptop"); err != nil {
		t.Fatal(err)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 403 || errorCode(t, body) != "token_revoked" {
		t.Fatalf("revoked token: %d %s", resp.StatusCode, body)
	}
	// Logs must never contain tokens.
	logs := e.logBuf.String()
	if strings.Contains(logs, e.token) || strings.Contains(logs, "test-token-phone") {
		t.Fatal("token leaked into logs")
	}
}

func TestPostOpsIdempotencyAndPagination(t *testing.T) {
	e := newEnv(t)
	batch := `{"ops":[
		{"op_id":"op-1","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"A","artists":["X"]}}},
		{"op_id":"op-2","track_id":"trk_B","ts":"2026-12-29T12:00:01.000Z","set":{"add":{"title":"B"}}},
		{"op_id":"op-3","track_id":"trk_A","ts":"2026-12-29T12:00:02.000Z","set":{"update":{"title":"A2"}}}
	]}`
	resp, body := e.request("POST", "/v1/ops", e.token, []byte(batch))
	if resp.StatusCode != 200 {
		t.Fatalf("post ops: %d %s", resp.StatusCode, body)
	}
	var res struct {
		Accepted   []string `json:"accepted"`
		Duplicates []string `json:"duplicates"`
		MaxSeq     int64    `json:"max_seq"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 3 || len(res.Duplicates) != 0 || res.MaxSeq != 3 {
		t.Fatalf("unexpected response: %s", body)
	}
	// Repeat: all duplicates, seq unchanged.
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(batch))
	if resp.StatusCode != 200 {
		t.Fatalf("repeat post: %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 0 || len(res.Duplicates) != 3 || res.MaxSeq != 3 {
		t.Fatalf("expected duplicates: %s", body)
	}
	// Device comes from token, not body.
	batchDev := `{"ops":[{"op_id":"op-4","device_id":"laptop","track_id":"trk_B","ts":"2026-12-29T12:00:03.000Z","set":{"update":{"path":"B/01.flac"}}}]}`
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(batchDev))
	if resp.StatusCode != 200 {
		t.Fatalf("post with matching device_id: %d %s", resp.StatusCode, body)
	}
	// Mismatched device_id -> 403.
	badDev := `{"ops":[{"op_id":"op-5","device_id":"phone","track_id":"trk_B","ts":"2026-12-29T12:00:04.000Z","set":{"restore":true}}]}`
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(badDev))
	if resp.StatusCode != 403 || errorCode(t, body) != "device_mismatch" {
		t.Fatalf("expected 403 mismatch: %d %s", resp.StatusCode, body)
	}

	// Pagination.
	resp, body = e.request("GET", "/v1/ops?since=0&limit=2", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("get ops: %d %s", resp.StatusCode, body)
	}
	var page struct {
		Ops     []protocol.StoredOp `json:"ops"`
		NextSeq int64               `json:"next_seq"`
		HasMore bool                `json:"has_more"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Ops) != 2 || page.NextSeq != 2 || !page.HasMore || page.Ops[0].DeviceID != "laptop" {
		t.Fatalf("bad page1: %s", body)
	}
	resp, body = e.request("GET", "/v1/ops?since=2&limit=2", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatal(string(body))
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Ops) != 2 || page.NextSeq != 4 || page.HasMore {
		t.Fatalf("bad page2: %s", body)
	}
	resp, body = e.request("GET", "/v1/ops?since=4", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatal(string(body))
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Ops) != 0 || page.NextSeq != 4 || page.HasMore {
		t.Fatalf("bad empty page: %s", body)
	}
	for _, bad := range []string{"/v1/ops?since=-1", "/v1/ops?since=x", "/v1/ops?limit=0", "/v1/ops?limit=501"} {
		resp, body = e.request("GET", bad, e.token, nil)
		if resp.StatusCode != 400 || errorCode(t, body) != "invalid_query" {
			t.Fatalf("%s: expected invalid_query, got %d %s", bad, resp.StatusCode, body)
		}
	}
}

func TestValidationAndLimits(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		name string
		body string
		code string
	}{
		{"invalid json", `{"ops":`, "invalid_json"},
		{"trailing batch", `{"ops":[]}{"ops":[]}`, "invalid_json"},
		{"empty batch", `{"ops":[]}`, "empty_batch"},
		{"unknown top field", `{"ops":[],"x":1}`, "invalid_json"},
		{"path traversal", `{"ops":[{"op_id":"op-1","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"X","path":"../x"}}}]}`, "invalid_op"},
		{"bad timestamp", `{"ops":[{"op_id":"op-1","track_id":"trk_A","ts":"2026-12-29T12:00:00Z","set":{"add":{"title":"X"}}}]}`, "invalid_op"},
		{"future timestamp", `{"ops":[{"op_id":"op-1","track_id":"trk_A","ts":"9999-12-31T23:59:59.999Z","set":{"add":{"title":"X"}}}]}`, "invalid_op"},
		{"future deleted_at", `{"ops":[{"op_id":"op-1","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"deleted":true,"deleted_at":"9999-12-31T23:59:59.999Z"}}]}`, "invalid_op"},
		{"secret in source", `{"ops":[{"op_id":"op-1","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"X","source":{"type":"torrent","cookie":"x"}}}}]}`, "invalid_op"},
		{"unknown set field", `{"ops":[{"op_id":"op-1","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"update":{"evil":1}}}]}`, "invalid_op"},
	}
	for _, tc := range cases {
		resp, body := e.request("POST", "/v1/ops", e.token, []byte(tc.body))
		if resp.StatusCode != 400 || errorCode(t, body) != tc.code {
			t.Errorf("%s: expected 400 %s, got %d %s", tc.name, tc.code, resp.StatusCode, body)
		}
	}
	// Too many ops.
	many := make([]string, 501)
	for i := range many {
		many[i] = `{"op_id":"op-many","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"restore":true}}`
	}
	resp, body := e.request("POST", "/v1/ops", e.token, []byte(`{"ops":[`+strings.Join(many, ",")+`]}`))
	if resp.StatusCode != 400 || errorCode(t, body) != "too_many_ops" {
		t.Fatalf("expected too_many_ops, got %d %s", resp.StatusCode, body)
	}
	// Body over 1 MiB -> 413 (both known Content-Length and chunked/unknown length).
	big := []byte(`{"ops":[{"op_id":"op-1","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"` + strings.Repeat("a", MaxBodyBytes) + `"}}}]}`)
	resp, body = e.request("POST", "/v1/ops", e.token, big)
	if resp.StatusCode != 413 || errorCode(t, body) != "payload_too_large" {
		t.Fatalf("expected 413, got %d %s", resp.StatusCode, body)
	}
	req, err := http.NewRequest("POST", e.srv.URL+"/v1/ops", io.NopCloser(bytes.NewReader(big)))
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = -1
	req.Header.Set("Authorization", "Bearer "+e.token)
	respChunked, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	chunkedBody, _ := io.ReadAll(respChunked.Body)
	respChunked.Body.Close()
	if respChunked.StatusCode != 413 || errorCode(t, chunkedBody) != "payload_too_large" {
		t.Fatalf("expected chunked 413, got %d %s", respChunked.StatusCode, chunkedBody)
	}
	// Bad include_deleted.
	resp, body = e.request("GET", "/v1/snapshot?include_deleted=maybe", e.token, nil)
	if resp.StatusCode != 400 || errorCode(t, body) != "invalid_query" {
		t.Fatalf("expected invalid_query, got %d %s", resp.StatusCode, body)
	}
	// Old timestamps (offline outbox) are accepted.
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(`{"ops":[{"op_id":"op-old","track_id":"trk_A","ts":"2020-01-01T00:00:00.000Z","set":{"add":{"title":"Old but valid"}}}]}`))
	if resp.StatusCode != 200 {
		t.Fatalf("past ts should be accepted: %d %s", resp.StatusCode, body)
	}
}

func TestBatchAtomicityAndDuplicateOpIDs(t *testing.T) {
	e := newEnv(t)
	// Batch with one valid and one invalid op must store nothing.
	batch := `{"ops":[
		{"op_id":"op-ok","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"OK"}}},
		{"op_id":"op-bad","track_id":"trk_A","ts":"2026-12-29T12:00:01.000Z","set":{"add":{"title":"BAD","path":"../evil"}}}
	]}`
	resp, body := e.request("POST", "/v1/ops", e.token, []byte(batch))
	if resp.StatusCode != 400 || errorCode(t, body) != "invalid_op" {
		t.Fatalf("expected invalid_op, got %d %s", resp.StatusCode, body)
	}
	seq, err := e.st.MaxSeq()
	if err != nil || seq != 0 {
		t.Fatalf("atomicity violated: max_seq=%d err=%v", seq, err)
	}
	// Duplicate op_id within one batch: first accepted, second duplicate.
	dup := `{"ops":[
		{"op_id":"op-dup","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"First"}}},
		{"op_id":"op-dup","track_id":"trk_A","ts":"2026-12-29T12:00:01.000Z","set":{"add":{"title":"Second"}}}
	]}`
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(dup))
	if resp.StatusCode != 200 {
		t.Fatalf("dup batch: %d %s", resp.StatusCode, body)
	}
	var res struct {
		Accepted   []string `json:"accepted"`
		Duplicates []string `json:"duplicates"`
		MaxSeq     int64    `json:"max_seq"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Accepted) != 1 || len(res.Duplicates) != 1 || res.MaxSeq != 1 {
		t.Fatalf("unexpected dup response: %s", body)
	}
	_, body = e.request("GET", "/v1/ops?since=0", e.token, nil)
	if !strings.Contains(string(body), `"title":"First"`) || strings.Contains(string(body), `"Second"`) {
		t.Fatalf("first op must be stored unchanged: %s", body)
	}
}

func TestTouchThrottleAndRetryAfterError(t *testing.T) {
	var current atomic.Int64
	current.Store(time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC).UnixMilli())
	var attempts atomic.Int32
	e := newEnvWithConfigure(t, DefaultOptions(), func(api *Server, st *store.Store) {
		api.now = func() time.Time { return time.UnixMilli(current.Load()).UTC() }
		api.touchFn = func(deviceID, ts string) error {
			n := attempts.Add(1)
			if n == 1 {
				return errors.New("transient db error")
			}
			return st.TouchDevice(deviceID, ts)
		}
	})
	// First GET: touch fails, must not be cached as touched.
	if resp, _ := e.request("GET", "/v1/snapshot", e.token, nil); resp.StatusCode != 200 {
		t.Fatalf("first GET status %d", resp.StatusCode)
	}
	d, _, err := e.st.LookupDeviceByTokenHash(protocol.HashToken(e.token))
	if err != nil {
		t.Fatal(err)
	}
	if d.LastSeenAt != nil {
		t.Fatalf("last_seen should still be nil after failed touch, got %v", *d.LastSeenAt)
	}
	// Immediate retry: since failure was not cached, touch is retried and succeeds.
	if resp, _ := e.request("GET", "/v1/snapshot", e.token, nil); resp.StatusCode != 200 {
		t.Fatalf("second GET status %d", resp.StatusCode)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected retry after failed touch, attempts=%d", attempts.Load())
	}
	d, _, err = e.st.LookupDeviceByTokenHash(protocol.HashToken(e.token))
	if err != nil || d.LastSeenAt == nil {
		t.Fatalf("last_seen not updated after successful touch: %+v err=%v", d, err)
	}
	// Within the same minute: throttled.
	current.Store(current.Load() + 30_000)
	if resp, _ := e.request("GET", "/v1/snapshot", e.token, nil); resp.StatusCode != 200 {
		t.Fatalf("third GET status %d", resp.StatusCode)
	}
	if attempts.Load() != 2 {
		t.Fatalf("touch should be throttled within a minute, attempts=%d", attempts.Load())
	}
	// After a minute: touched again.
	current.Store(current.Load() + 31_000)
	if resp, _ := e.request("GET", "/v1/snapshot", e.token, nil); resp.StatusCode != 200 {
		t.Fatalf("fourth GET status %d", resp.StatusCode)
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected touch after throttle window, attempts=%d", attempts.Load())
	}
}

func TestLastSeenUpdatedOnGETAndSnapshotCache(t *testing.T) {
	e := newEnv(t)
	resp, _ := e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("snapshot status %d", resp.StatusCode)
	}
	d, ok, err := e.st.LookupDeviceByTokenHash(protocol.HashToken(e.token))
	if err != nil || !ok || d.LastSeenAt == nil {
		t.Fatalf("last_seen_at not updated on GET: %+v ok=%v err=%v", d, ok, err)
	}
	if valid, seq := e.api.cacheState(); !valid || seq != 0 {
		t.Fatalf("snapshot cache not populated: valid=%v seq=%d", valid, seq)
	}
	// Post an op; next snapshot must reflect it and refresh cache seq.
	resp, body := e.request("POST", "/v1/ops", e.token, []byte(`{"ops":[{"op_id":"op-1","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"A"}}}]}`))
	if resp.StatusCode != 200 {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("snapshot: %d %s", resp.StatusCode, body)
	}
	var snap protocol.Snapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Seq != 1 || len(snap.Tracks) != 1 || snap.Tracks[0].Title == nil || *snap.Tracks[0].Title != "A" {
		t.Fatalf("bad snapshot after op: %s", body)
	}
	if valid, seq := e.api.cacheState(); !valid || seq != 1 {
		t.Fatalf("cache seq not refreshed: valid=%v seq=%d", valid, seq)
	}
}

func TestSnapshotConflictDeleteRestore(t *testing.T) {
	e := newEnv(t)
	phone := "test-token-phone-0123456789"
	laptopBatch := `{"ops":[
		{"op_id":"op-l1","track_id":"trk_A","ts":"2026-12-29T12:00:00.100Z","set":{"add":{"title":"Old","isrc":"AAAAAAAAAAAA","path":"A/old.flac"}}},
		{"op_id":"op-l2","track_id":"trk_B","ts":"2026-12-29T12:00:00.100Z","set":{"add":{"title":"B"}}}
	]}`
	resp, body := e.request("POST", "/v1/ops", e.token, []byte(laptopBatch))
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	phoneBatch := `{"ops":[
		{"op_id":"op-p1","track_id":"trk_A","ts":"2026-12-29T12:00:00.200Z","set":{"update":{"title":"New"}}},
		{"op_id":"op-p2","track_id":"trk_B","ts":"2026-12-29T12:00:00.200Z","set":{"deleted":true}}
	]}`
	resp, body = e.request("POST", "/v1/ops", phone, []byte(phoneBatch))
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	// Restore B from laptop, later ts.
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(`{"ops":[{"op_id":"op-l3","track_id":"trk_B","ts":"2026-12-29T12:00:00.300Z","set":{"restore":true}}]}`))
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var snap protocol.Snapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Seq != 5 || len(snap.Tracks) != 2 {
		t.Fatalf("unexpected snapshot seq=%d tracks=%d", snap.Seq, len(snap.Tracks))
	}
	if snap.Tracks[0].ID != "trk_A" || snap.Tracks[0].Title == nil || *snap.Tracks[0].Title != "New" || snap.Tracks[0].UpdatedBy != "phone" {
		t.Fatalf("bad trk_A: %+v", snap.Tracks[0])
	}
	if snap.Tracks[1].Deleted || snap.Tracks[1].UpdatedBy != "laptop" {
		t.Fatalf("bad trk_B: %+v", snap.Tracks[1])
	}
	// Delete B with higher ts -> hidden from default snapshot, visible with include_deleted=1.
	resp, body = e.request("POST", "/v1/ops", phone, []byte(`{"ops":[{"op_id":"op-p3","track_id":"trk_B","ts":"2026-12-29T12:00:00.400Z","set":{"deleted":true}}]}`))
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Tracks) != 1 || snap.Tracks[0].ID != "trk_A" {
		t.Fatalf("deleted track should be hidden: %+v", snap.Tracks)
	}
	resp, body = e.request("GET", "/v1/snapshot?include_deleted=1", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatal(string(body))
	}
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Tracks) != 2 || !snap.Tracks[1].Deleted || snap.Tracks[1].DeletedAt == nil {
		t.Fatalf("tombstone missing: %+v", snap.Tracks)
	}
	// /v1/tracks alias works.
	resp, body = e.request("GET", "/v1/tracks?include_deleted=0", e.token, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"trk_A"`) {
		t.Fatalf("tracks endpoint failed: %d %s", resp.StatusCode, body)
	}
}

func TestRequestLoggingFields(t *testing.T) {
	e := newEnv(t)
	resp, _ := e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	logs := e.logBuf.String()
	if !strings.Contains(logs, `"msg":"http_request"`) || !strings.Contains(logs, `"path":"/v1/snapshot"`) ||
		!strings.Contains(logs, `"device_id":"laptop"`) || !strings.Contains(logs, `"duration_ms"`) ||
		!strings.Contains(logs, `"status":200`) {
		t.Fatalf("missing log fields: %s", logs)
	}
	if strings.Contains(logs, e.token) || strings.Contains(logs, "Bearer") {
		t.Fatalf("secret leaked in logs: %s", logs)
	}
}

func TestAlbumCompletionAPI(t *testing.T) {
	e := newEnv(t)
	addBatch := `{"ops":[
		{"op_id":"op-ac-1","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"add":{
			"title":"A","artists":["Artist"],"album":"Album",
			"album_completion":{"album":"Album","album_artist":"Artist","complete":true,"expected_total":2,"expected_track_ids":["trk_B","trk_A"]}
		}}},
		{"op_id":"op-ac-2","track_id":"trk_B","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"B","artists":["Artist"]}}}
	]}`
	resp, body := e.request("POST", "/v1/ops", e.token, []byte(addBatch))
	if resp.StatusCode != 200 {
		t.Fatalf("post album completion batch: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("snapshot: %d %s", resp.StatusCode, body)
	}
	raw := string(body)
	if !strings.Contains(raw, `"album_completion":null`) {
		t.Fatalf("snapshot must contain album_completion:null for v1 tracks: %s", body)
	}
	if !strings.Contains(raw, `"expected_track_ids":["trk_A","trk_B"]`) {
		t.Fatalf("snapshot album_completion expected_track_ids not canonical: %s", body)
	}
	if !strings.Contains(raw, `"album_completion":{"album":"Album","album_artist":"Artist","complete":true,"expected_total":2,"expected_track_ids":["trk_A","trk_B"]}`) {
		t.Fatalf("snapshot album_completion key order/object mismatch: %s", body)
	}
	var snap protocol.Snapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Tracks) != 2 || snap.Tracks[0].AlbumCompletion == nil || snap.Tracks[1].AlbumCompletion != nil {
		t.Fatalf("unexpected snapshot tracks: %+v", snap.Tracks)
	}

	// update with album_completion:null clears the field.
	clearBatch := `{"ops":[{"op_id":"op-ac-3","track_id":"trk_A","ts":"2026-12-29T12:00:01.000Z","set":{"update":{"album_completion":null}}}]}`
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(clearBatch))
	if resp.StatusCode != 200 {
		t.Fatalf("clear album_completion: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("snapshot after clear: %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Tracks[0].AlbumCompletion != nil {
		t.Fatalf("album_completion must be cleared: %+v", snap.Tracks[0].AlbumCompletion)
	}

	// Invalid ops in a batch are rejected atomically (400 invalid_op, nothing stored).
	seqBefore, err := e.st.MaxSeq()
	if err != nil {
		t.Fatal(err)
	}
	atomicBatch := `{"ops":[
		{"op_id":"op-atomic-ok","track_id":"trk_C","ts":"2026-12-29T12:00:02.000Z","set":{"add":{"title":"C"}}},
		{"op_id":"op-atomic-bad","track_id":"trk_D","ts":"2026-12-29T12:00:02.000Z","set":{"update":{"album_completion":{"album":"A","complete":true,"expected_total":1,"expected_track_ids":["trk_D"]}}}}
	]}`
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(atomicBatch))
	if resp.StatusCode != 400 || errorCode(t, body) != "invalid_op" {
		t.Fatalf("expected 400 invalid_op, got %d %s", resp.StatusCode, body)
	}
	seqAfter, err := e.st.MaxSeq()
	if err != nil || seqAfter != seqBefore {
		t.Fatalf("atomic batch stored ops: seq before=%d after=%d err=%v", seqBefore, seqAfter, err)
	}

	invalidSets := []string{
		`{"album":"","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_X"]}`,
		`{"album":"A","album_artist":"","complete":true,"expected_total":1,"expected_track_ids":["trk_X"]}`,
		`{"album":"A","album_artist":null,"complete":"true","expected_total":1,"expected_track_ids":["trk_X"]}`,
		`{"album":"A","album_artist":null,"complete":true,"expected_total":0,"expected_track_ids":[]}`,
		`{"album":"A","album_artist":null,"complete":true,"expected_total":501,"expected_track_ids":["trk_X"]}`,
		`{"album":"A","album_artist":null,"complete":true,"expected_total":2,"expected_track_ids":["trk_X"]}`,
		`{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["bad"]}`,
		`{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_X"],"unknown":1}`,
	}
	for i, ac := range invalidSets {
		batch := `{"ops":[{"op_id":"op-invalid-` + string(rune('a'+i)) + `","track_id":"trk_INVALID","ts":"2026-12-29T12:00:03.000Z","set":{"add":{"title":"X","album_completion":` + ac + `}}}]}`
		resp, body = e.request("POST", "/v1/ops", e.token, []byte(batch))
		if resp.StatusCode != 400 || errorCode(t, body) != "invalid_op" {
			t.Errorf("invalid album_completion %d: expected 400 invalid_op, got %d %s", i, resp.StatusCode, body)
		}
	}
	if seqNow, _ := e.st.MaxSeq(); seqNow != seqBefore {
		t.Fatalf("invalid album_completion ops stored: seq=%d want %d", seqNow, seqBefore)
	}

	// album_artist:null is valid; delete preserves album_completion and
	// include_deleted=1 exposes the tombstone with it.
	nullArtist := `{"ops":[{"op_id":"op-ac-4","track_id":"trk_NULL","ts":"2026-12-29T12:00:04.000Z","set":{"add":{
		"title":"Null Artist","album":"Unknown",
		"album_completion":{"album":"Unknown","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_NULL"]}
	}}}]}`
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(nullArtist))
	if resp.StatusCode != 200 {
		t.Fatalf("null album_artist: %d %s", resp.StatusCode, body)
	}
	deleteBatch := `{"ops":[{"op_id":"op-ac-5","track_id":"trk_NULL","ts":"2026-12-29T12:00:05.000Z","set":{"deleted":true}}]}`
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(deleteBatch))
	if resp.StatusCode != 200 {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot?include_deleted=1", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("snapshot include_deleted: %d %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	var tomb *protocol.Track
	for i := range snap.Tracks {
		if snap.Tracks[i].ID == "trk_NULL" {
			tomb = &snap.Tracks[i]
		}
	}
	if tomb == nil || !tomb.Deleted || tomb.AlbumCompletion == nil || tomb.AlbumCompletion.AlbumArtist != nil {
		t.Fatalf("tombstone album_completion not preserved: %+v", tomb)
	}
	// Logs must not contain tokens.
	logs := e.logBuf.String()
	if strings.Contains(logs, e.token) || strings.Contains(logs, "test-token-phone") {
		t.Fatal("token leaked into logs")
	}
}

func assertPayloadTooLarge(t *testing.T, resp *http.Response, body []byte) {
	t.Helper()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status=%d, want 413; body=%s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type=%q, want application/json; charset=utf-8", ct)
	}
	var env errorEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("invalid error JSON: %v (%s)", err, body)
	}
	if env.Error.Code != "payload_too_large" || env.Error.Message != "request body exceeds 1 MiB" {
		t.Fatalf("unexpected error envelope: %+v", env.Error)
	}
}

func TestOversizeBody413NoConnectionReset(t *testing.T) {
	e := newEnv(t)
	client := &http.Client{Timeout: 10 * time.Second}
	sizes := []int{MaxBodyBytes + 1, 2 * MaxBodyBytes}
	const repeats = 15
	for _, size := range sizes {
		body := bytes.Repeat([]byte("a"), size)
		for i := 0; i < repeats; i++ {
			req, err := http.NewRequest("POST", e.srv.URL+"/v1/ops", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if req.ContentLength != int64(size) {
				t.Fatalf("test setup: ContentLength=%d, want %d", req.ContentLength, size)
			}
			req.Header.Set("Authorization", "Bearer "+e.token)
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("size=%d iteration=%d: request failed (possible RST): %v", size, i, err)
			}
			respBody, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				t.Fatalf("size=%d iteration=%d: read body: %v", size, i, readErr)
			}
			assertPayloadTooLarge(t, resp, respBody)
		}
	}
}

func TestOversizeChunkedBody413NoConnectionReset(t *testing.T) {
	e := newEnv(t)
	client := &http.Client{Timeout: 10 * time.Second}
	sizes := []int{MaxBodyBytes + 1, 2 * MaxBodyBytes}
	const repeats = 10
	for _, size := range sizes {
		body := bytes.Repeat([]byte("b"), size)
		for i := 0; i < repeats; i++ {
			pr, pw := io.Pipe()
			req, err := http.NewRequest("POST", e.srv.URL+"/v1/ops", pr)
			if err != nil {
				t.Fatal(err)
			}
			req.ContentLength = -1
			req.Header.Set("Authorization", "Bearer "+e.token)
			req.Header.Set("Content-Type", "application/json")
			writeErr := make(chan error, 1)
			go func() {
				_, err := pw.Write(body)
				if closeErr := pw.Close(); err == nil {
					err = closeErr
				}
				writeErr <- err
			}()
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("size=%d iteration=%d: chunked request failed (possible RST): %v", size, i, err)
			}
			respBody, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				t.Fatalf("size=%d iteration=%d: read body: %v", size, i, readErr)
			}
			assertPayloadTooLarge(t, resp, respBody)
			if werr := <-writeErr; werr != nil {
				t.Fatalf("size=%d iteration=%d: chunked writer failed: %v", size, i, werr)
			}
		}
	}
}

func readRawHTTPResponse(t *testing.T, conn net.Conn) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest("POST", "/v1/ops", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		t.Fatalf("read raw response: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read raw response body: %v", err)
	}
	return resp, body
}

func TestOversizeBodyDeclaredLengthDoSAndConnectionClose(t *testing.T) {
	e := newEnv(t)
	addr := e.srv.Listener.Addr().String()

	t.Run("huge content length returns immediately with connection close", func(t *testing.T) {
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = fmt.Fprintf(conn,
			"POST /v1/ops HTTP/1.1\r\nHost: test\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n",
			e.token, 10*MaxBodyBytes)
		if err != nil {
			t.Fatal(err)
		}
		resp, body := readRawHTTPResponse(t, conn)
		assertPayloadTooLarge(t, resp, body)
		if !resp.Close && !strings.EqualFold(resp.Header.Get("Connection"), "close") {
			t.Fatalf("expected Connection: close, resp.Close=%v header=%q", resp.Close, resp.Header.Get("Connection"))
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("huge Content-Length response took too long: %s", elapsed)
		}
	})

	t.Run("stalled moderate content length bounded by read deadline", func(t *testing.T) {
		conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = fmt.Fprintf(conn,
			"POST /v1/ops HTTP/1.1\r\nHost: test\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n",
			e.token, MaxBodyBytes+1)
		if err != nil {
			t.Fatal(err)
		}
		resp, body := readRawHTTPResponse(t, conn)
		assertPayloadTooLarge(t, resp, body)
		if !resp.Close && !strings.EqualFold(resp.Header.Get("Connection"), "close") {
			t.Fatalf("expected Connection: close after drain timeout, resp.Close=%v header=%q", resp.Close, resp.Header.Get("Connection"))
		}
		elapsed := time.Since(start)
		if elapsed > 3*time.Second {
			t.Fatalf("stalled body response took too long: %s", elapsed)
		}
	})
}

func TestBodyLimitBoundaryAndNormalRequests(t *testing.T) {
	e := newEnv(t)
	client := &http.Client{Timeout: 10 * time.Second}
	post := func(body []byte) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest("POST", e.srv.URL+"/v1/ops", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+e.token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		respBody, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		return resp, respBody
	}

	small := []byte(`{"ops":[{"op_id":"op-small","track_id":"trk_A","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"Small"}}}]}`)
	resp, body := post(small)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"accepted":["op-small"]`) {
		t.Fatalf("normal small request failed: %d %s", resp.StatusCode, body)
	}
	// Oversize request must not affect the following normal request.
	resp, body = post(bytes.Repeat([]byte("x"), MaxBodyBytes+1))
	assertPayloadTooLarge(t, resp, body)
	resp, body = post([]byte(`{"ops":[{"op_id":"op-after","track_id":"trk_B","ts":"2026-12-29T12:00:01.000Z","set":{"add":{"title":"After"}}}]}`))
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"accepted":["op-after"]`) {
		t.Fatalf("request after oversize failed: %d %s", resp.StatusCode, body)
	}

	prefix := `{"ops":[{"op_id":"op-limit","track_id":"trk_LIMIT","ts":"2026-12-29T12:00:02.000Z","set":{"add":{"title":"Limit"}}}]}`
	if len(prefix) >= MaxBodyBytes {
		t.Fatal("test prefix too large")
	}
	// Exactly 1 MiB of valid JSON + trailing whitespace is accepted.
	exact := append([]byte(prefix), bytes.Repeat([]byte(" "), MaxBodyBytes-len(prefix))...)
	if len(exact) != MaxBodyBytes {
		t.Fatalf("exact len=%d", len(exact))
	}
	resp, body = post(exact)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"accepted":["op-limit"]`) {
		t.Fatalf("exact 1 MiB request should be accepted: %d %s", resp.StatusCode, body)
	}
	// 1 MiB + 1 byte is rejected with 413 payload_too_large.
	over := append([]byte(prefix), bytes.Repeat([]byte(" "), MaxBodyBytes-len(prefix)+1)...)
	if len(over) != MaxBodyBytes+1 {
		t.Fatalf("over len=%d", len(over))
	}
	resp, body = post(over)
	assertPayloadTooLarge(t, resp, body)
	if MaxBodyBytes != 1<<20 {
		t.Fatalf("MaxBodyBytes changed: %d", MaxBodyBytes)
	}
}

func TestSnapshotContainsArtworkAndLyrics(t *testing.T) {
	e := newEnv(t)
	batch := `{"ops":[
		{"op_id":"op-meta-1","track_id":"trk_META1","ts":"2026-12-29T12:00:00.000Z","set":{"add":{
			"title":"Meta Track","artists":["Artist"],"label":"Label X",
			"artwork_url":"https://cdn-images.dzcdn.net/images/cover/a/500x500.jpg",
			"lyrics":"line1\nline2",
			"synced_lyrics":"[00:01.00] line1\n[00:02.00] line2"
		}}}
	]}`
	resp, body := e.request("POST", "/v1/ops", e.token, []byte(batch))
	if resp.StatusCode != 200 {
		t.Fatalf("post ops: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("snapshot: %d %s", resp.StatusCode, body)
	}
	var snap struct {
		Tracks []map[string]any `json:"tracks"`
	}
	if err := json.Unmarshal(body, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Tracks) != 1 {
		t.Fatalf("expected 1 track: %s", body)
	}
	tr := snap.Tracks[0]
	if tr["artwork_url"] != "https://cdn-images.dzcdn.net/images/cover/a/500x500.jpg" {
		t.Fatalf("artwork_url=%v", tr["artwork_url"])
	}
	if tr["lyrics"] != "line1\nline2" {
		t.Fatalf("lyrics=%v", tr["lyrics"])
	}
	if tr["synced_lyrics"] != "[00:01.00] line1\n[00:02.00] line2" {
		t.Fatalf("synced_lyrics=%v", tr["synced_lyrics"])
	}
	if tr["label"] != "Label X" {
		t.Fatalf("label=%v", tr["label"])
	}
	// Второй трек без значений: ключи присутствуют со значением null.
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(`{"ops":[{"op_id":"op-meta-2","track_id":"trk_META2","ts":"2026-12-29T12:00:01.000Z","set":{"add":{"title":"Bare"}}}]}`))
	if resp.StatusCode != 200 {
		t.Fatalf("post bare: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("snapshot2: %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"artwork_url":null`) || !strings.Contains(string(body), `"lyrics":null`) || !strings.Contains(string(body), `"synced_lyrics":null`) {
		t.Fatalf("snapshot must include null artwork_url/lyrics/synced_lyrics: %s", body)
	}
}

func TestSyncedLyricsOpsUpdateClearAndInvalid(t *testing.T) {
	e := newEnv(t)
	batch := `{"ops":[{"op_id":"op-sl-1","track_id":"trk_SL1","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"Synced","synced_lyrics":"[00:01.00] hello\n[00:02.00] world"}}}]}`
	resp, body := e.request("POST", "/v1/ops", e.token, []byte(batch))
	if resp.StatusCode != 200 {
		t.Fatalf("add synced_lyrics: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"synced_lyrics":"[00:01.00] hello\n[00:02.00] world"`) {
		t.Fatalf("snapshot missing synced_lyrics: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/ops", e.token, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"synced_lyrics":"[00:01.00] hello\n[00:02.00] world"`) {
		t.Fatalf("ops missing synced_lyrics: %d %s", resp.StatusCode, body)
	}
	// Invalid synced_lyrics is rejected atomically with 400 invalid_op.
	seqBefore, err := e.st.MaxSeq()
	if err != nil {
		t.Fatal(err)
	}
	bad := `{"ops":[{"op_id":"op-sl-bad","track_id":"trk_SL1","ts":"2026-12-29T12:00:01.000Z","set":{"update":{"synced_lyrics":"a\u0000b"}}}]}`
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(bad))
	if resp.StatusCode != 400 || !strings.Contains(string(body), "invalid_op") {
		t.Fatalf("invalid synced_lyrics: expected 400 invalid_op, got %d %s", resp.StatusCode, body)
	}
	if seqAfter, err := e.st.MaxSeq(); err != nil || seqAfter != seqBefore {
		t.Fatalf("invalid synced_lyrics must not change seq: before=%d after=%d err=%v", seqBefore, seqAfter, err)
	}
	// Newer null clears synced_lyrics.
	clr := `{"ops":[{"op_id":"op-sl-2","track_id":"trk_SL1","ts":"2026-12-29T12:00:02.000Z","set":{"update":{"synced_lyrics":null}}}]}`
	resp, body = e.request("POST", "/v1/ops", e.token, []byte(clr))
	if resp.StatusCode != 200 {
		t.Fatalf("clear synced_lyrics: %d %s", resp.StatusCode, body)
	}
	resp, body = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"synced_lyrics":null`) {
		t.Fatalf("synced_lyrics not cleared: %d %s", resp.StatusCode, body)
	}
}

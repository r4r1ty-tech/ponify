package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

func TestImportCatalogCLIIdempotent(t *testing.T) {
	catalog := filepath.Join("..", "..", "..", "catalog.jsonl")
	if _, err := os.Stat(catalog); err != nil {
		t.Skipf("catalog.jsonl not available: %v", err)
	}
	db := filepath.Join(t.TempDir(), "manifest.db")
	if err := cmdImportCatalog([]string{catalog, "--db", db}); err != nil {
		t.Fatalf("first import: %v", err)
	}
	if err := cmdImportCatalog([]string{catalog, "--db", db}); err != nil {
		t.Fatalf("second import: %v", err)
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	seq, err := st.MaxSeq()
	if err != nil || seq != 1745 {
		t.Fatalf("expected max_seq 1745 after idempotent import, got %d err=%v", seq, err)
	}
	ops, _, err := st.AllOpsWithSeq()
	if err != nil || len(ops) != 1745 {
		t.Fatalf("expected 1745 ops, got %d err=%v", len(ops), err)
	}
	// Catalog import must not spread timestamps into the future.
	now := time.Now().UTC()
	for _, op := range ops {
		ts, err := time.Parse(protocol.TSFormat, op.TS)
		if err != nil {
			t.Fatalf("bad op ts %q: %v", op.TS, err)
		}
		if ts.After(now.Add(time.Millisecond)) {
			t.Fatalf("catalog op ts %s is in the future (now %s)", op.TS, protocol.FormatTS(now))
		}
	}
	snap, err := protocol.Reduce(ops)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Tracks) != 1745 {
		t.Fatalf("expected 1745 tracks, got %d", len(snap.Tracks))
	}
	active := 0
	for _, tr := range snap.Tracks {
		if !tr.Deleted {
			active++
		}
	}
	if active != 1745 {
		t.Fatalf("expected 1745 active tracks, got %d", active)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func waitHealth(t *testing.T, base string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server at %s did not become healthy", base)
}

func snapshotStatus(t *testing.T, base, token string) int {
	t.Helper()
	req, err := http.NewRequest("GET", base+"/v1/snapshot", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

func TestRestartWithBootstrapTokensKeepsRevocation(t *testing.T) {
	db := filepath.Join(t.TempDir(), "manifest.db")
	addr := freeAddr(t)
	base := "http://" + addr
	const token = "bootstrap-secret-token-0123456789"
	args := []string{"--addr", addr, "--db", db, "--tokens", "laptop=" + token}

	ctx1, cancel1 := context.WithCancel(context.Background())
	done1 := make(chan error, 1)
	go func() { done1 <- serve(ctx1, args) }()
	waitHealth(t, base)
	if got := snapshotStatus(t, base, token); got != 200 {
		t.Fatalf("first run snapshot status = %d, want 200", got)
	}
	cancel1()
	select {
	case err := <-done1:
		if err != nil {
			t.Fatalf("first serve stopped with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first serve did not stop")
	}

	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if found, err := st.RevokeDevice("laptop"); err != nil || !found {
		t.Fatalf("revoke failed: found=%v err=%v", found, err)
	}
	_ = st.Close()

	// Restart with the same bootstrap tokens: revoked device must stay revoked.
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() { done2 <- serve(ctx2, args) }()
	waitHealth(t, base)
	if got := snapshotStatus(t, base, token); got != 403 {
		t.Fatalf("restart snapshot status = %d, want 403 for revoked device", got)
	}
	cancel2()
	select {
	case err := <-done2:
		if err != nil {
			t.Fatalf("second serve stopped with error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second serve did not stop")
	}
}

func TestCatalogImportTime(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	if got, future := catalogImportTime("", now); got != "2026-12-29T12:00:00.000Z" || future {
		t.Fatalf("empty last: got %q future=%v", got, future)
	}
	if got, future := catalogImportTime("2026-12-29T11:00:00.000Z", now); got != "2026-12-29T12:00:00.000Z" || future {
		t.Fatalf("old last: got %q future=%v", got, future)
	}
	if got, future := catalogImportTime("2026-12-29T12:00:00.000Z", now); got != "2026-12-29T12:00:00.001Z" || future {
		t.Fatalf("same-ms last: got %q future=%v", got, future)
	}
	if got, future := catalogImportTime("2030-01-01T00:00:00.000Z", now); got != "2030-01-01T00:00:00.001Z" || !future {
		t.Fatalf("future last must stay monotonic: got %q future=%v", got, future)
	}
}

func TestImportCatalogChangesRowAfterLegacyFutureOp(t *testing.T) {
	db := filepath.Join(t.TempDir(), "manifest.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	legacy := []protocol.OpInsert{{
		OpID:     "legacy-catalog-op",
		DeviceID: "catalog",
		TrackID:  "trk_AB12CD34EF56",
		TS:       "2030-01-01T00:00:00.000Z",
		Payload:  `{"add":{"isrc":"AB12CD34EF56","title":"Old","artists":["Old Artist"]}}`,
	}}
	if _, _, _, err := st.InsertOps(legacy, "2026-12-29T12:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	cat := filepath.Join(t.TempDir(), "catalog.jsonl")
	row := `{"id":"trk_AB12CD34EF56","isrc":"AB12CD34EF56","title":"New","artists":["New Artist"],"album":"","release_date":"","duration_ms":1,"label":"","spotify_uri":"spotify:track:new","spotify_track_id":"new","added_at":"2026-12-29T05:08:19Z","contexts":[],"aliases":[],"top_rank":null}`
	if err := os.WriteFile(cat, []byte(row+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdImportCatalog([]string{cat, "--db", db}); err != nil {
		t.Fatalf("import changed row: %v", err)
	}
	st2, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	lastTS, err := st2.MaxTSByDevice("catalog")
	if err != nil {
		t.Fatal(err)
	}
	if lastTS != "2030-01-01T00:00:00.001Z" {
		t.Fatalf("expected monotonic catalog ts 2030-...+1ms, got %s", lastTS)
	}
	ops, _, err := st2.AllOpsWithSeq()
	if err != nil {
		t.Fatal(err)
	}
	snap, err := protocol.Reduce(ops)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Tracks) != 1 || snap.Tracks[0].ID != "trk_AB12CD34EF56" {
		t.Fatalf("unexpected snapshot tracks: %+v", snap.Tracks)
	}
	tr := snap.Tracks[0]
	if tr.Title == nil || *tr.Title != "New" {
		t.Fatalf("changed catalog row did not win over legacy future op: title=%v", tr.Title)
	}
	if len(tr.Artists) != 1 || tr.Artists[0] != "New Artist" {
		t.Fatalf("changed catalog row artists not applied: %+v", tr.Artists)
	}
}

func TestTokenListRejectsExtraArgs(t *testing.T) {
	db := filepath.Join(t.TempDir(), "manifest.db")
	if err := cmdToken([]string{"list", "extra", "--db", db}); err == nil {
		t.Fatal("token list with extra argument should fail")
	}
	if err := cmdToken([]string{"revoke", "a", "b", "--db", db}); err == nil {
		t.Fatal("token revoke with extra argument should fail")
	}
}

func TestServeOptionsRateLimitsAndTrustedProxies(t *testing.T) {
	for _, key := range []string{
		"PONIFY_RATE_LIMIT_UNAUTH_PER_MIN",
		"PONIFY_RATE_LIMIT_DEVICE_PER_MIN",
		"PONIFY_RATE_LIMIT_BURST",
		"PONIFY_RATE_LIMIT_UNAUTH_BURST",
		"PONIFY_RATE_LIMIT_DEVICE_BURST",
		"PONIFY_TRUSTED_PROXIES",
	} {
		t.Setenv(key, "")
	}
	opts, err := serveOptions(map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if opts.UnauthPerMin != 60 || opts.DevicePerMin != 300 || opts.UnauthBurst != 20 || opts.DeviceBurst != 60 {
		t.Fatalf("unexpected defaults: %+v", opts)
	}
	if len(opts.TrustedProxies) != 2 {
		t.Fatalf("expected loopback trusted proxies by default, got %+v", opts.TrustedProxies)
	}
	opts, err = serveOptions(map[string]string{
		"rate-limit-unauth-per-min": "0",
		"rate-limit-device-per-min": "120",
		"rate-limit-burst":          "7",
		"rate-limit-device-burst":   "9",
		"trusted-proxies":           "10.0.0.0/8",
	})
	if err != nil {
		t.Fatal(err)
	}
	if opts.UnauthPerMin != 0 || opts.DevicePerMin != 120 || opts.UnauthBurst != 7 || opts.DeviceBurst != 9 {
		t.Fatalf("unexpected override: %+v", opts)
	}
	if len(opts.TrustedProxies) != 1 || opts.TrustedProxies[0].String() != "10.0.0.0/8" {
		t.Fatalf("unexpected trusted proxies: %+v", opts.TrustedProxies)
	}
	opts, err = serveOptions(map[string]string{"trusted-proxies": "none"})
	if err != nil || len(opts.TrustedProxies) != 0 {
		t.Fatalf("none should disable trusted proxies: %+v err=%v", opts.TrustedProxies, err)
	}
	if _, err := serveOptions(map[string]string{"trusted-proxies": "bad"}); err == nil {
		t.Fatal("expected error for malformed trusted-proxies")
	}
	if _, err := serveOptions(map[string]string{"rate-limit-unauth-burst": "-1"}); err == nil {
		t.Fatal("expected error for negative burst")
	}
	if opts, err := serveOptions(map[string]string{"rate-limit-burst": "0"}); err != nil || opts.UnauthBurst != 0 || opts.DeviceBurst != 0 {
		t.Fatalf("burst 0 should be passed through to limiter (clamped to 1 there): %+v err=%v", opts, err)
	}
}

func TestVersion040(t *testing.T) {
	if version != "0.4.0" {
		t.Fatalf("version=%q, want 0.4.0", version)
	}
}

func TestTgAPIBaseURLOption(t *testing.T) {
	t.Setenv("PONIFY_TG_API_BASE_URL", "http://127.0.0.1:19999")
	opts, err := serveOptions(map[string]string{})
	if err != nil {
		t.Fatalf("serveOptions env: %v", err)
	}
	if opts.TgAPIBaseURL != "http://127.0.0.1:19999" {
		t.Fatalf("TgAPIBaseURL from env=%q, want http://127.0.0.1:19999", opts.TgAPIBaseURL)
	}
	opts, err = serveOptions(map[string]string{"tg-api-base-url": "http://127.0.0.1:20000"})
	if err != nil {
		t.Fatalf("serveOptions flag: %v", err)
	}
	if opts.TgAPIBaseURL != "http://127.0.0.1:20000" {
		t.Fatalf("TgAPIBaseURL from flag=%q, want http://127.0.0.1:20000", opts.TgAPIBaseURL)
	}
}

func testAlbumCompletionJSONL(t *testing.T) string {
	t.Helper()
	line1 := `{"track_id":"trk_AB12CD34EF56","set":{"update":{"album_completion":{"album":"Album","album_artist":"Artist","complete":true,"expected_total":2,"expected_track_ids":["trk_AB12CD34EF56","trk_01ARZ3NDEKTSV4RRFFQ69G5FAV"]},"album_artist":"Artist"}}}`
	line2 := `{"track_id":"trk_01ARZ3NDEKTSV4RRFFQ69G5FAV","set":{"add":{"title":"Missing","artists":["Artist"],"album":"Album","album_artist":"Artist","duration_ms":120000,"contexts":["album_complete"],"album_completion":{"album":"Album","album_artist":"Artist","complete":true,"expected_total":2,"expected_track_ids":["trk_AB12CD34EF56","trk_01ARZ3NDEKTSV4RRFFQ69G5FAV"]}}}}`
	path := filepath.Join(t.TempDir(), "album-completion.jsonl")
	if err := os.WriteFile(path, []byte(line1+"\n"+line2+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestImportAlbumCompletionCLIIdempotent(t *testing.T) {
	path := testAlbumCompletionJSONL(t)
	db := filepath.Join(t.TempDir(), "manifest.db")
	var out bytes.Buffer
	if err := importAlbumCompletionFile(path, db, &out); err != nil {
		t.Fatalf("first import: %v", err)
	}
	var stats struct {
		Coverage   protocol.AlbumCompletionImportStats `json:"coverage"`
		Records    int                                 `json:"records"`
		Adds       int                                 `json:"adds"`
		Updates    int                                 `json:"updates"`
		Accepted   int                                 `json:"accepted"`
		Duplicates int                                 `json:"duplicates"`
		MaxSeq     int64                               `json:"max_seq"`
	}
	if err := json.Unmarshal(out.Bytes(), &stats); err != nil {
		t.Fatalf("stdout JSON: %v\n%s", err, out.String())
	}
	if stats.Records != 2 || stats.Adds != 1 || stats.Updates != 1 || stats.Accepted != 2 || stats.Duplicates != 0 || stats.MaxSeq != 2 {
		t.Fatalf("unexpected first stats: %+v", stats)
	}
	if stats.Coverage.Lines != 2 || stats.Coverage.Records != 2 || stats.Coverage.Adds != 1 || stats.Coverage.Updates != 1 {
		t.Fatalf("unexpected coverage: %+v", stats.Coverage)
	}
	out.Reset()
	if err := importAlbumCompletionFile(path, db, &out); err != nil {
		t.Fatalf("second import: %v", err)
	}
	if err := json.Unmarshal(out.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Accepted != 0 || stats.Duplicates != 2 || stats.MaxSeq != 2 {
		t.Fatalf("unexpected second stats: %+v", stats)
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ops, seq, err := st.AllOpsWithSeq()
	if err != nil || seq != 2 || len(ops) != 2 {
		t.Fatalf("expected 2 ops seq=2, got %d seq=%d err=%v", len(ops), seq, err)
	}
	now := time.Now().UTC()
	for _, op := range ops {
		if op.DeviceID != "catalog" {
			t.Fatalf("device_id=%q, want catalog", op.DeviceID)
		}
		if !strings.HasPrefix(op.OpID, "album-completion:"+op.TrackID+":") {
			t.Fatalf("unexpected op_id %q", op.OpID)
		}
		ts, err := time.Parse(protocol.TSFormat, op.TS)
		if err != nil || ts.After(now.Add(time.Millisecond)) {
			t.Fatalf("bad/future ts %q: %v", op.TS, err)
		}
	}
	snap, err := protocol.Reduce(ops)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Tracks) != 2 {
		t.Fatalf("expected 2 tracks, got %d", len(snap.Tracks))
	}
	for _, tr := range snap.Tracks {
		if tr.AlbumCompletion == nil {
			t.Fatalf("album_completion missing on %s", tr.ID)
		}
		if tr.AlbumCompletion.ExpectedTotal != 2 || len(tr.AlbumCompletion.ExpectedTrackIDs) != 2 {
			t.Fatalf("bad album_completion on %s: %+v", tr.ID, tr.AlbumCompletion)
		}
	}
}

func TestImportAlbumCompletionMonotonicWithCatalogLegacyFuture(t *testing.T) {
	db := filepath.Join(t.TempDir(), "manifest.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	legacy := []protocol.OpInsert{{
		OpID:     "legacy-catalog-op",
		DeviceID: "catalog",
		TrackID:  "trk_AB12CD34EF56",
		TS:       "2030-01-01T00:00:00.000Z",
		Payload:  `{"add":{"isrc":"AB12CD34EF56","title":"Old","artists":["Old Artist"]}}`,
	}}
	if _, _, _, err := st.InsertOps(legacy, "2026-12-29T12:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	path := testAlbumCompletionJSONL(t)
	var out bytes.Buffer
	if err := importAlbumCompletionFile(path, db, &out); err != nil {
		t.Fatalf("import: %v", err)
	}
	st2, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	lastTS, err := st2.MaxTSByDevice("catalog")
	if err != nil {
		t.Fatal(err)
	}
	if lastTS != "2030-01-01T00:00:00.001Z" {
		t.Fatalf("expected monotonic catalog ts 2030-...+1ms, got %s", lastTS)
	}
	ops, _, err := st2.AllOpsWithSeq()
	if err != nil {
		t.Fatal(err)
	}
	snap, err := protocol.Reduce(ops)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, tr := range snap.Tracks {
		if tr.ID == "trk_AB12CD34EF56" {
			found = true
			if tr.Title == nil || *tr.Title != "Old" {
				t.Fatalf("title should stay Old, got %v", tr.Title)
			}
			if tr.AlbumCompletion == nil || tr.AlbumArtist == nil || *tr.AlbumArtist != "Artist" {
				t.Fatalf("album completion/album_artist not applied: %+v", tr)
			}
		}
	}
	if !found {
		t.Fatal("track trk_AB12CD34EF56 not found")
	}
}

func TestImportAlbumCompletionMonotonicAfterCatalogImport(t *testing.T) {
	db := filepath.Join(t.TempDir(), "manifest.db")
	cat := filepath.Join(t.TempDir(), "catalog.jsonl")
	row := `{"id":"trk_AB12CD34EF56","isrc":"AB12CD34EF56","title":"T","artists":["A"],"album":"B","release_date":"","duration_ms":1,"label":"","spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z","contexts":[],"aliases":[],"top_rank":null}`
	if err := os.WriteFile(cat, []byte(row+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdImportCatalog([]string{cat, "--db", db}); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	catTS, err := st.MaxTSByDevice("catalog")
	_ = st.Close()
	if err != nil {
		t.Fatal(err)
	}
	path := testAlbumCompletionJSONL(t)
	var out bytes.Buffer
	if err := importAlbumCompletionFile(path, db, &out); err != nil {
		t.Fatal(err)
	}
	st2, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	newTS, err := st2.MaxTSByDevice("catalog")
	if err != nil {
		t.Fatal(err)
	}
	if newTS <= catTS {
		t.Fatalf("album-completion ts %s must be greater than catalog ts %s", newTS, catTS)
	}
}

func TestImportCatalogRejectsV2Input(t *testing.T) {
	path := testAlbumCompletionJSONL(t)
	if err := cmdImportCatalog([]string{path, "--db", filepath.Join(t.TempDir(), "manifest.db")}); err == nil {
		t.Fatal("import-catalog must reject album-completion JSONL")
	}
	// A v1 catalog row with album_completion is rejected as unknown field.
	badRow := `{"id":"trk_AB12CD34EF56","isrc":"AB12CD34EF56","title":"T","artists":["A"],"album":"B","release_date":"","duration_ms":1,"label":"","spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z","contexts":[],"aliases":[],"top_rank":null,"album_completion":null}`
	cat := filepath.Join(t.TempDir(), "catalog.jsonl")
	if err := os.WriteFile(cat, []byte(badRow+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cmdImportCatalog([]string{cat, "--db", filepath.Join(t.TempDir(), "manifest.db")}); err == nil {
		t.Fatal("import-catalog must reject album_completion field")
	}
}

func TestImportAlbumCompletionActualFile(t *testing.T) {
	path := filepath.Join("..", "..", "..", "album-completion.jsonl")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("album-completion.jsonl not available: %v", err)
	}
	db := filepath.Join(t.TempDir(), "manifest.db")
	var out bytes.Buffer
	if err := importAlbumCompletionFile(path, db, &out); err != nil {
		t.Fatalf("import actual file: %v", err)
	}
	var stats struct {
		Records    int `json:"records"`
		Adds       int `json:"adds"`
		Updates    int `json:"updates"`
		Accepted   int `json:"accepted"`
		Duplicates int `json:"duplicates"`
	}
	if err := json.Unmarshal(out.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Records != 416 || stats.Adds != 124 || stats.Updates != 292 || stats.Accepted != 416 || stats.Duplicates != 0 {
		t.Fatalf("unexpected real stats: %+v", stats)
	}
	out.Reset()
	if err := importAlbumCompletionFile(path, db, &out); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Accepted != 0 || stats.Duplicates != 416 {
		t.Fatalf("unexpected second real stats: %+v", stats)
	}
}

package protocol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type vectorFile struct {
	Version int `json:"version"`
	Cases   []struct {
		Name             string     `json:"name"`
		Ops              []StoredOp `json:"ops"`
		ExpectedSnapshot Snapshot   `json:"expected_snapshot"`
	} `json:"cases"`
}

func runVectorFile(t *testing.T, fileName string, wantVersion int) {
	t.Helper()
	path := filepath.Join("..", "..", "..", "docs", fileName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var vf vectorFile
	if err := json.Unmarshal(data, &vf); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}
	if vf.Version != wantVersion {
		t.Fatalf("%s: version %d, want %d", fileName, vf.Version, wantVersion)
	}
	if len(vf.Cases) == 0 {
		t.Fatal("no vector cases")
	}
	for _, tc := range vf.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			check := func(ops []StoredOp, label string) {
				t.Helper()
				got, err := Reduce(ops)
				if err != nil {
					t.Fatalf("%s: reduce: %v", label, err)
				}
				if !reflect.DeepEqual(got, tc.ExpectedSnapshot) {
					gb, _ := json.MarshalIndent(got, "", "  ")
					eb, _ := json.MarshalIndent(tc.ExpectedSnapshot, "", "  ")
					t.Fatalf("%s: snapshot mismatch\ngot:\n%s\nexpected:\n%s", label, gb, eb)
				}
			}
			check(tc.Ops, "forward")
			// Reduction must be order-independent: all permutations for <=4 ops,
			// forward/reverse pair for larger cases.
			work := append([]StoredOp(nil), tc.Ops...)
			if len(tc.Ops) <= 4 {
				count := 0
				permuteStoredOps(work, func(perm []StoredOp) {
					count++
					if t.Failed() {
						return
					}
					check(perm, "permutation")
				})
				if count == 0 {
					t.Fatal("no permutations checked")
				}
			} else {
				rev := make([]StoredOp, len(tc.Ops))
				for i := range tc.Ops {
					rev[len(tc.Ops)-1-i] = tc.Ops[i]
				}
				check(rev, "reversed")
			}
		})
	}
}

func permuteStoredOps(ops []StoredOp, visit func([]StoredOp)) {
	var rec func(int)
	rec = func(i int) {
		if i == len(ops) {
			visit(ops)
			return
		}
		for j := i; j < len(ops); j++ {
			ops[i], ops[j] = ops[j], ops[i]
			rec(i + 1)
			ops[i], ops[j] = ops[j], ops[i]
		}
	}
	rec(0)
}

func TestProtocolVectors(t *testing.T) {
	runVectorFile(t, "protocol-test-vectors.json", 1)
}

func TestProtocolVectorsV2(t *testing.T) {
	runVectorFile(t, "protocol-test-vectors-v2.json", 2)
}

func TestAlbumCompletionValidation(t *testing.T) {
	valid := []string{
		`{"update":{"album_completion":null}}`,
		`{"add":{"title":"X","album_completion":null}}`,
		`{"add":{"title":"X","album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":"Artist","complete":false,"expected_total":2,"expected_track_ids":["trk_B","trk_A"]}}}`,
	}
	for _, s := range valid {
		if _, err := ParseSet(json.RawMessage(s)); err != nil {
			t.Errorf("expected valid %s, got %v", s, err)
		}
	}
	invalid := []string{
		`{"update":{"album_completion":[]}}`,
		`{"update":{"album_completion":"x"}}`,
		`{"update":{"album_completion":123}}`,
		`{"update":{"album_completion":{"album":"A","complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_A"],"extra":1}}}`,
		`{"update":{"album_completion":{"album":"","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":"","complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":"true","expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":null,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":0,"expected_track_ids":[]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":501,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":1.5,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":"1","expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":null}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":"trk_A"}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":[1]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["bad"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":2,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":2,"expected_track_ids":["trk_A","trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"e\u0301","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A\u0000B","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":"e\u0301","complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"` + strings.Repeat("a", 1025) + `","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
		`{"update":{"album_completion":{"album":"A","album_artist":"` + strings.Repeat("a", 1025) + `","complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
	}
	for _, s := range invalid {
		if _, err := ParseSet(json.RawMessage(s)); err == nil {
			t.Errorf("expected error for %s", s)
		}
	}
	// Too many raw entries (even with duplicates) exceeds the 500 limit.
	ids := make([]string, 501)
	for i := range ids {
		ids[i] = "trk_A"
	}
	rawIDs, _ := json.Marshal(ids)
	tooMany := `{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":` + string(rawIDs) + `}}}`
	if _, err := ParseSet(json.RawMessage(tooMany)); err == nil {
		t.Fatal("expected error for >500 expected_track_ids entries")
	}
}

func TestAlbumCompletionErrorPrefix(t *testing.T) {
	validPrefix := `{"update":{"album_completion":`
	cases := []struct {
		name string
		set  string
		want string
	}{
		{
			name: "not an object",
			set:  validPrefix + `[]}}`,
			want: "album_completion: must be an object or null",
		},
		{
			name: "missing field",
			set:  validPrefix + `{"album":"A","complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
			want: `album_completion: missing field "album_artist"`,
		},
		{
			name: "unknown field",
			set:  validPrefix + `{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_A"],"extra":1}}}`,
			want: `album_completion: unknown field "extra"`,
		},
		{
			name: "empty album",
			set:  validPrefix + `{"album":"","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}`,
			want: "album_completion: album: string must not be empty",
		},
		{
			name: "bad complete",
			set:  validPrefix + `{"album":"A","album_artist":null,"complete":"true","expected_total":1,"expected_track_ids":["trk_A"]}}}`,
			want: "album_completion: complete: expected boolean",
		},
		{
			name: "bad expected_total",
			set:  validPrefix + `{"album":"A","album_artist":null,"complete":true,"expected_total":0,"expected_track_ids":[]}}}`,
			want: "album_completion: expected_total: integer out of range",
		},
		{
			name: "mismatch",
			set:  validPrefix + `{"album":"A","album_artist":null,"complete":true,"expected_total":2,"expected_track_ids":["trk_A"]}}}`,
			want: "album_completion: expected_total (2) must equal unique expected_track_ids count (1)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseSet(json.RawMessage(tc.set))
			if err == nil {
				t.Fatal("expected error")
			}
			if err.Error() != tc.want {
				t.Fatalf("error = %q, want %q", err.Error(), tc.want)
			}
			if strings.Contains(err.Error(), "album_completion: album_completion") {
				t.Fatalf("duplicate album_completion prefix: %q", err.Error())
			}
		})
	}
}

func TestAlbumCompletionCanonicalJSONAndTrackOrder(t *testing.T) {
	ps, err := ParseSet(json.RawMessage(`{"update":{"album_completion":{"expected_track_ids":["trk_B","trk_A","trk_B"],"expected_total":2,"complete":true,"album_artist":null,"album":"A"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	canon, err := ps.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":2,"expected_track_ids":["trk_A","trk_B"]}}}`
	if string(canon) != want {
		t.Fatalf("canonical set mismatch:\n got: %s\nwant: %s", canon, want)
	}
	tr := Track{ID: "trk_A"}
	b, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"album_completion":null`) {
		t.Fatalf("snapshot track must include album_completion:null: %s", b)
	}
	ac := &AlbumCompletion{Album: "A", AlbumArtist: nil, Complete: true, ExpectedTotal: 1, ExpectedTrackIDs: []string{"trk_A"}}
	tr.AlbumCompletion = ac
	b, err = json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	wantAC := `"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}`
	if !strings.Contains(string(b), wantAC) {
		t.Fatalf("album_completion key order mismatch: %s", b)
	}
}

func TestSyncedLyricsValidation(t *testing.T) {
	valid := []string{
		`{"update":{"synced_lyrics":null}}`,
		`{"add":{"title":"X","synced_lyrics":null}}`,
		`{"update":{"synced_lyrics":""}}`,
		`{"update":{"synced_lyrics":"[00:00.04] Не полночь\n[00:01.22] Что будет потом\r\n\t[00:02.75] Припев"}}`,
		`{"update":{"synced_lyrics":"` + strings.Repeat("я", 30000) + `"}}`,
		`{"update":{"synced_lyrics":"just plain text without LRC tags"}}`,
	}
	for _, set := range valid {
		if _, err := ParseSet(json.RawMessage(set)); err != nil {
			t.Errorf("expected valid %s, got %v", set, err)
		}
	}
	invalid := []string{
		`{"update":{"synced_lyrics":123}}`,
		`{"update":{"synced_lyrics":true}}`,
		`{"update":{"synced_lyrics":[]}}`,
		`{"update":{"synced_lyrics":"a\u0000b"}}`,
		`{"update":{"synced_lyrics":"a\u0001b"}}`,
		`{"update":{"synced_lyrics":"a\u000bb"}}`,
		`{"update":{"synced_lyrics":"a\u007fb"}}`,
		`{"update":{"synced_lyrics":"` + strings.Repeat("a", 65537) + `"}}`,
	}
	for _, set := range invalid {
		if _, err := ParseSet(json.RawMessage(set)); err == nil {
			t.Errorf("expected error for %s", set)
		}
	}
	// Value stored verbatim; empty string stays "" and differs from null.
	ps, err := ParseSet(json.RawMessage(`{"update":{"synced_lyrics":"[00:01.00]  line \n"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := ps.Fields["synced_lyrics"].(string); !ok || got != "[00:01.00]  line \n" {
		t.Fatalf("synced_lyrics not stored verbatim: %#v", ps.Fields["synced_lyrics"])
	}
	ps, err = ParseSet(json.RawMessage(`{"update":{"synced_lyrics":""}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := ps.Fields["synced_lyrics"].(string); !ok || got != "" {
		t.Fatalf("empty synced_lyrics should stay empty string: %#v", ps.Fields["synced_lyrics"])
	}
	ps, err = ParseSet(json.RawMessage(`{"update":{"synced_lyrics":null}}`))
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := ps.Fields["synced_lyrics"]; !ok || v != nil {
		t.Fatalf("null synced_lyrics should be stored as nil: %#v", ps.Fields["synced_lyrics"])
	}
}

func TestSyncedLyricsLWWCanonicalJSONAndTrackOrder(t *testing.T) {
	ps, err := ParseSet(json.RawMessage(`{"update":{"synced_lyrics":"[00:01.00] b","lyrics":"a","artwork_url":"https://cdn.example/c.jpg"}}`))
	if err != nil {
		t.Fatal(err)
	}
	canon, err := ps.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"update":{"artwork_url":"https://cdn.example/c.jpg","lyrics":"a","synced_lyrics":"[00:01.00] b"}}`
	if string(canon) != want {
		t.Fatalf("canonical mismatch:\n got: %s\nwant: %s", canon, want)
	}
	ps, err = ParseSet(json.RawMessage(`{"update":{"synced_lyrics":null}}`))
	if err != nil {
		t.Fatal(err)
	}
	canon, err = ps.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if string(canon) != `{"update":{"synced_lyrics":null}}` {
		t.Fatalf("canonical null mismatch: %s", canon)
	}

	ops := []StoredOp{
		{Seq: 1, OpID: "op-1", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z",
			Set: json.RawMessage(`{"add":{"title":"T","lyrics":"old","synced_lyrics":"[00:01.00] old"}}`)},
		{Seq: 2, OpID: "op-2", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:01.000Z",
			Set: json.RawMessage(`{"update":{"synced_lyrics":"[00:02.00] new"}}`)},
		// Older ts loses despite later seq.
		{Seq: 3, OpID: "op-3", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T11:59:59.000Z",
			Set: json.RawMessage(`{"update":{"synced_lyrics":"[00:00.00] stale"}}`)},
		// Same ts, bigger device wins (clears synced_lyrics only).
		{Seq: 4, OpID: "op-4", DeviceID: "b", TrackID: "trk_A", TS: "2026-12-29T12:00:02.000Z",
			Set: json.RawMessage(`{"update":{"synced_lyrics":null}}`)},
		// delete/restore do not touch lyrics/synced_lyrics.
		{Seq: 5, OpID: "op-5", DeviceID: "c", TrackID: "trk_A", TS: "2026-12-29T12:00:03.000Z",
			Set: json.RawMessage(`{"deleted":true}`)},
		{Seq: 6, OpID: "op-6", DeviceID: "d", TrackID: "trk_A", TS: "2026-12-29T12:00:04.000Z",
			Set: json.RawMessage(`{"restore":true}`)},
	}
	snap, err := Reduce(ops)
	if err != nil {
		t.Fatal(err)
	}
	tr := snap.Tracks[0]
	if tr.SyncedLyrics != nil {
		t.Fatalf("synced_lyrics should be cleared by newer null, got %q", *tr.SyncedLyrics)
	}
	if tr.Lyrics == nil || *tr.Lyrics != "old" {
		t.Fatalf("lyrics must stay independent of synced_lyrics, got %v", tr.Lyrics)
	}
	if tr.Deleted {
		t.Fatalf("track should be restored")
	}
	// Old null must not clear a newer value.
	ops2 := []StoredOp{
		{Seq: 1, OpID: "op-1", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:01.000Z",
			Set: json.RawMessage(`{"update":{"synced_lyrics":"[00:03.00] fresh"}}`)},
		{Seq: 2, OpID: "op-2", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z",
			Set: json.RawMessage(`{"update":{"synced_lyrics":null}}`)},
	}
	snap2, err := Reduce(ops2)
	if err != nil {
		t.Fatal(err)
	}
	if tr2 := snap2.Tracks[0]; tr2.SyncedLyrics == nil || *tr2.SyncedLyrics != "[00:03.00] fresh" {
		t.Fatalf("old null overwrote newer synced_lyrics: %+v", tr2)
	}
	// Tie-break by op_id when ts and device_id are equal.
	tieOps := []StoredOp{
		{Seq: 1, OpID: "op-a1", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z",
			Set: json.RawMessage(`{"update":{"synced_lyrics":"[00:01.00] one"}}`)},
		{Seq: 2, OpID: "op-a2", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z",
			Set: json.RawMessage(`{"update":{"synced_lyrics":"[00:02.00] two"}}`)},
	}
	tieSnap, err := Reduce(tieOps)
	if err != nil {
		t.Fatal(err)
	}
	if tr := tieSnap.Tracks[0]; tr.SyncedLyrics == nil || *tr.SyncedLyrics != "[00:02.00] two" {
		t.Fatalf("tie-break op_id wrong: %v", tr.SyncedLyrics)
	}
	// Track JSON always has synced_lyrics key (null if unset) and canonical order.
	var bare Track
	b, err := json.Marshal(bare)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"lyrics":null,"synced_lyrics":null,"deleted":false`) {
		t.Fatalf("bare track must include synced_lyrics:null after lyrics: %s", b)
	}
	full := Track{ID: "trk_A", ArtworkURL: StringPtr("https://cdn.example/c.jpg"), Lyrics: StringPtr("text"), SyncedLyrics: StringPtr("[00:01.00] lrc")}
	b, err = json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"artwork_url":"https://cdn.example/c.jpg","lyrics":"text","synced_lyrics":"[00:01.00] lrc","deleted":false`) {
		t.Fatalf("unexpected canonical track JSON: %s", b)
	}
}

func TestProtocolConstants(t *testing.T) {
	if ProtocolVersion != 2 {
		t.Fatalf("ProtocolVersion=%d, want 2", ProtocolVersion)
	}
	want := []string{"album_completion", "artwork", "lyrics", "synced_lyrics"}
	if len(ProtocolFeatures) != len(want) {
		t.Fatalf("unexpected ProtocolFeatures: %v", ProtocolFeatures)
	}
	for i := range want {
		if ProtocolFeatures[i] != want[i] {
			t.Fatalf("ProtocolFeatures[%d]=%q, want %q", i, ProtocolFeatures[i], want[i])
		}
	}
}

func TestParseSetValidation(t *testing.T) {
	valid := []string{
		`{"add":{"title":"X"}}`,
		`{"update":{"path":"A/B/01 - X.flac"}}`,
		`{"update":{"sha256":"` + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + `"}}`,
		`{"deleted":true}`,
		`{"deleted":true,"deleted_at":"2026-12-29T12:00:00.000Z"}`,
		`{"restore":true}`,
		`{"update":{"source":{"type":"torrent","infohash":"abc"},"alt_sources":[{"type":"youtube","video_id":"v"}],"ids":{"deezer_id":null}}}`,
	}
	for _, s := range valid {
		if _, err := ParseSet(json.RawMessage(s)); err != nil {
			t.Errorf("expected valid %s, got %v", s, err)
		}
	}
	invalid := []string{
		`{}`,
		`{"add":{}}`,
		`{"add":{"title":""}}`,
		`{"add":{"unknown":1}}`,
		`{"add":{"path":"../etc/passwd"},"update":{"title":"X"}}`,
		`{"update":{"path":"/abs/path"}}`,
		`{"update":{"path":"a/../../b"}}`,
		`{"update":{"path":"a\\b"}}`,
		`{"update":{"sha256":"NOTHEX"}}`,
		`{"update":{"title":5}}`,
		`{"update":{"source":{"type":"torrent","cookie":"secret"}}}`,
		`{"update":{"source":{"type":"torrent","nested":{"token":"x"}}}}`,
		`{"deleted":false}`,
		`{"deleted":true,"deleted_at":"bad"}`,
		`{"restore":false}`,
		`{"restore":true,"add":{"title":"X"}}`,
	}
	for _, set := range invalid {
		if _, err := ParseSet(json.RawMessage(set)); err == nil {
			t.Errorf("expected error for %s", set)
		}
	}
}

func TestSetFieldErrorIncludesName(t *testing.T) {
	_, err := ParseSet(json.RawMessage(`{"add":{"title":""}}`))
	if err == nil || !strings.Contains(err.Error(), "title") {
		t.Fatalf("expected field name in error, got %v", err)
	}
	_, err = ParseSet(json.RawMessage(`{"update":{"path":"../x"}}`))
	if err == nil || !strings.Contains(err.Error(), "path") {
		t.Fatalf("expected path in error, got %v", err)
	}
}

func TestNextHLC(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 123456789, time.UTC)
	got := NextHLC("", now)
	if got != "2026-12-29T12:00:00.123Z" {
		t.Fatalf("unexpected ts %s", got)
	}
	next := NextHLC(got, now.Add(-time.Hour))
	if next != "2026-12-29T12:00:00.124Z" {
		t.Fatalf("expected +1ms, got %s", next)
	}
	later := NextHLC(next, now.Add(time.Second))
	if later != "2026-12-29T12:00:01.123Z" {
		t.Fatalf("expected server time, got %s", later)
	}
}

func TestParseWireOp(t *testing.T) {
	raw := json.RawMessage(`{"op_id":"op-1","track_id":"trk_TEST00000001","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"X"}}}`)
	w, ps, canon, err := ParseWireOp(raw)
	if err != nil {
		t.Fatal(err)
	}
	if w.OpID != "op-1" || ps.Action != SetAdd || canon == "" {
		t.Fatalf("unexpected parse result: %+v %+v", w, ps)
	}
	for _, bad := range []string{
		`{"op_id":"op-1","track_id":"bad","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"X"}}}`,
		`{"op_id":"op-1","track_id":"trk_x","ts":"2026-12-29T12:00:00Z","set":{"add":{"title":"X"}}}`,
		`{"op_id":"op 1","track_id":"trk_x","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"X"}}}`,
		`{"op_id":"op-1","track_id":"trk_x","ts":"2026-12-29T12:00:00.000Z","set":{"add":{"title":"X"}},"extra":1}`,
	} {
		if _, _, _, err := ParseWireOp(json.RawMessage(bad)); err == nil {
			t.Errorf("expected error for %s", bad)
		}
	}
}

func TestAliasMergeWithinOneOp(t *testing.T) {
	set := `{"update":{"aliases":[
		{"spotify_uri":"spotify:track:B","title":"B","contexts":["liked"]},
		{"spotify_uri":"spotify:track:A","title":"First","artists":["X"],"contexts":["top2026"]},
		{"spotify_uri":"spotify:track:A","title":"Second","contexts":["liked"]}
	]}}`
	ps, err := ParseSet(json.RawMessage(set))
	if err != nil {
		t.Fatal(err)
	}
	aliases, ok := ps.Fields["aliases"].([]Alias)
	if !ok || len(aliases) != 2 {
		t.Fatalf("expected 2 merged aliases, got %#v", ps.Fields["aliases"])
	}
	if aliases[0].SpotifyURI != "spotify:track:A" || aliases[1].SpotifyURI != "spotify:track:B" {
		t.Fatalf("aliases not sorted by spotify_uri: %+v", aliases)
	}
	a := aliases[0]
	if a.Title == nil || *a.Title != "Second" {
		t.Fatalf("later duplicate title must win, got %+v", a.Title)
	}
	if len(a.Artists) != 1 || a.Artists[0] != "X" {
		t.Fatalf("artists lost during merge: %+v", a.Artists)
	}
	if len(a.Contexts) != 2 || a.Contexts[0] != "liked" || a.Contexts[1] != "top2026" {
		t.Fatalf("contexts not unioned/sorted: %+v", a.Contexts)
	}
	if aliases[1].Title == nil || *aliases[1].Title != "B" {
		t.Fatalf("unexpected B alias: %+v", aliases[1])
	}
}

func TestDecodeStrictTrailing(t *testing.T) {
	var m map[string]any
	if err := DecodeStrict([]byte(`{"a":1}{"a":2}`), &m); err == nil {
		t.Fatal("expected trailing JSON error")
	}
	if err := DecodeStrict([]byte("{\"a\":1} \n\t"), &m); err != nil {
		t.Fatalf("whitespace should be allowed: %v", err)
	}
}

func TestCheckTSNotFuture(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	if err := CheckTSNotFuture("2026-12-29T12:05:00.000Z", now); err != nil {
		t.Fatalf("exactly +5m should be allowed: %v", err)
	}
	if err := CheckTSNotFuture("2026-12-29T12:05:00.001Z", now); err == nil {
		t.Fatal("expected error for +5m1ms")
	}
	if err := CheckTSNotFuture("2025-01-01T00:00:00.000Z", now); err != nil {
		t.Fatalf("past timestamps must be allowed: %v", err)
	}
	if err := CheckTSNotFuture("9999-12-31T23:59:59.999Z", now); err == nil {
		t.Fatal("expected error for year 9999")
	}
}

func TestValidPath(t *testing.T) {
	ok := []string{
		"Artist/Album/01 - Track.flac",
		"й/ё/трек.opus",
	}
	for _, p := range ok {
		if err := ValidPath(p); err != nil {
			t.Errorf("expected valid path %q: %v", p, err)
		}
	}
	bad := []string{
		"",
		"/abs/path",
		"a/../b",
		"a/./b",
		"a//b",
		"a\\b",
		"a\x7fb",
		"a\x1fb",
		"a/re\u0301sume\u0301.flac", // NFD (not NFC)
		"a/" + strings.Repeat("x", 256),
	}
	for _, p := range bad {
		if err := ValidPath(p); err == nil {
			t.Errorf("expected invalid path %q", p)
		}
	}
}

func TestArtworkURLValidation(t *testing.T) {
	valid := []string{
		`{"update":{"artwork_url":null}}`,
		`{"add":{"title":"X","artwork_url":null}}`,
		`{"update":{"artwork_url":"https://cdn-images.dzcdn.net/images/cover/abc/500x500-000000-80-0-0.jpg"}}`,
		`{"update":{"artwork_url":"http://example.com/cover.jpg?size=600#x"}}`,
		`{"update":{"artwork_url":"https://example.com:443/cover.jpg"}}`,
	}
	for _, set := range valid {
		if _, err := ParseSet(json.RawMessage(set)); err != nil {
			t.Errorf("expected valid %s, got %v", set, err)
		}
	}
	invalid := []string{
		`{"update":{"artwork_url":"ftp://example.com/cover.jpg"}}`,
		`{"update":{"artwork_url":"https://user:pass@example.com/cover.jpg"}}`,
		`{"update":{"artwork_url":"https://user@example.com/cover.jpg"}}`,
		`{"update":{"artwork_url":""}}`,
		`{"update":{"artwork_url":"https://example.com/" + strings.Repeat("a", 2049)}}`,
		`{"update":{"artwork_url":" https://example.com/cover.jpg"}}`,
		`{"update":{"artwork_url":"https://example.com/cover.jpg "}}`,
		`{"update":{"artwork_url":"https://example.com/cover.jpg\n"}}`,
		`{"update":{"artwork_url":"https://example.com/co\u0000ver.jpg"}}`,
		`{"update":{"artwork_url":"https://example.com/co\u0001ver.jpg"}}`,
		`{"update":{"artwork_url":"https:///cover.jpg"}}`,
		`{"update":{"artwork_url":"https://:443/cover.jpg"}}`,
		`{"update":{"artwork_url":"/relative/cover.jpg"}}`,
		`{"update":{"artwork_url":"https://exa mple.com/cover.jpg"}}`,
		`{"update":{"artwork_url":123}}`,
		`{"update":{"artwork_url":true}}`,
	}
	for _, set := range invalid {
		if _, err := ParseSet(json.RawMessage(set)); err == nil {
			t.Errorf("expected error for %s", set)
		}
	}
}

func TestLyricsValidation(t *testing.T) {
	valid := []string{
		`{"update":{"lyrics":null}}`,
		`{"add":{"title":"X","lyrics":null}}`,
		`{"update":{"lyrics":""}}`,
		`{"update":{"lyrics":"line 1\nline 2\r\n\tchorus"}}`,
		`{"update":{"lyrics":"` + strings.Repeat("я", 30000) + `"}}`,
	}
	for _, set := range valid {
		if _, err := ParseSet(json.RawMessage(set)); err != nil {
			t.Errorf("expected valid %s, got %v", set, err)
		}
	}
	invalid := []string{
		`{"update":{"lyrics":123}}`,
		`{"update":{"lyrics":true}}`,
		`{"update":{"lyrics":"a\u0000b"}}`,
		`{"update":{"lyrics":"a\u0001b"}}`,
		`{"update":{"lyrics":"a\u000bb"}}`,
		`{"update":{"lyrics":"a\u007fb"}}`,
		`{"update":{"lyrics":"` + strings.Repeat("a", 65537) + `"}}`,
	}
	for _, set := range invalid {
		if _, err := ParseSet(json.RawMessage(set)); err == nil {
			t.Errorf("expected error for %s", set)
		}
	}
	// Valid set stores lyrics verbatim (no trimming, empty string stays "").
	ps, err := ParseSet(json.RawMessage(`{"update":{"lyrics":"  line\n"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := ps.Fields["lyrics"].(string); !ok || got != "  line\n" {
		t.Fatalf("lyrics not stored verbatim: %#v", ps.Fields["lyrics"])
	}
	ps, err = ParseSet(json.RawMessage(`{"update":{"lyrics":""}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := ps.Fields["lyrics"].(string); !ok || got != "" {
		t.Fatalf("empty lyrics should stay empty string: %#v", ps.Fields["lyrics"])
	}
}

func TestArtworkAndLyricsLWNAndCanonicalJSON(t *testing.T) {
	// Canonical set includes null for clearing and sorted keys.
	ps, err := ParseSet(json.RawMessage(`{"update":{"lyrics":"a\nb","artwork_url":"https://cdn.example/cover.jpg"}}`))
	if err != nil {
		t.Fatal(err)
	}
	canon, err := ps.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"update":{"artwork_url":"https://cdn.example/cover.jpg","lyrics":"a\nb"}}`
	if string(canon) != want {
		t.Fatalf("canonical mismatch:\n got: %s\nwant: %s", canon, want)
	}
	ps, err = ParseSet(json.RawMessage(`{"update":{"artwork_url":null,"lyrics":null}}`))
	if err != nil {
		t.Fatal(err)
	}
	canon, err = ps.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if string(canon) != `{"update":{"artwork_url":null,"lyrics":null}}` {
		t.Fatalf("canonical null mismatch: %s", canon)
	}

	ops := []StoredOp{
		{Seq: 1, OpID: "op-1", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z",
			Set: json.RawMessage(`{"add":{"title":"T","artwork_url":"https://cdn.example/111.jpg","lyrics":"old"}}`)},
		{Seq: 2, OpID: "op-2", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:01.000Z",
			Set: json.RawMessage(`{"update":{"artwork_url":"https://cdn.example/222.jpg","lyrics":"new"}}`)},
		// Older ts loses despite later seq (order-independent tie-break).
		{Seq: 3, OpID: "op-3", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T11:59:59.000Z",
			Set: json.RawMessage(`{"update":{"artwork_url":"https://cdn.example/old.jpg","lyrics":"stale"}}`)},
		// Same ts, bigger device wins; lyrics cleared by newer null.
		{Seq: 4, OpID: "op-4", DeviceID: "b", TrackID: "trk_A", TS: "2026-12-29T12:00:02.000Z",
			Set: json.RawMessage(`{"update":{"lyrics":null}}`)},
		// delete/restore do not touch artwork_url/lyrics.
		{Seq: 5, OpID: "op-5", DeviceID: "c", TrackID: "trk_A", TS: "2026-12-29T12:00:03.000Z",
			Set: json.RawMessage(`{"deleted":true}`)},
		{Seq: 6, OpID: "op-6", DeviceID: "d", TrackID: "trk_A", TS: "2026-12-29T12:00:04.000Z",
			Set: json.RawMessage(`{"restore":true}`)},
	}
	snap, err := Reduce(ops)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Tracks) != 1 {
		t.Fatalf("expected 1 track, got %d", len(snap.Tracks))
	}
	tr := snap.Tracks[0]
	if tr.ArtworkURL == nil || *tr.ArtworkURL != "https://cdn.example/222.jpg" {
		t.Fatalf("artwork_url=%v", tr.ArtworkURL)
	}
	if tr.Lyrics != nil {
		t.Fatalf("lyrics should be cleared by newer null, got %q", *tr.Lyrics)
	}
	if tr.Deleted {
		t.Fatalf("track should be restored")
	}
	// Old null must not clear a newer value.
	ops2 := []StoredOp{
		{Seq: 1, OpID: "op-1", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:01.000Z",
			Set: json.RawMessage(`{"update":{"lyrics":"new","artwork_url":"https://cdn.example/new.jpg"}}`)},
		{Seq: 2, OpID: "op-2", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z",
			Set: json.RawMessage(`{"update":{"lyrics":null,"artwork_url":null}}`)},
	}
	snap2, err := Reduce(ops2)
	if err != nil {
		t.Fatal(err)
	}
	tr2 := snap2.Tracks[0]
	if tr2.Lyrics == nil || *tr2.Lyrics != "new" || tr2.ArtworkURL == nil || *tr2.ArtworkURL != "https://cdn.example/new.jpg" {
		t.Fatalf("old null overwrote newer value: %+v", tr2)
	}
	// Tie-break по device_id/op_id: при одинаковом ts побеждает больший device_id.
	tieOps := []StoredOp{
		{Seq: 1, OpID: "op-a1", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z",
			Set: json.RawMessage(`{"add":{"title":"T","artwork_url":"https://cdn.example/a.jpg","lyrics":"from-a"}}`)},
		{Seq: 2, OpID: "op-b1", DeviceID: "b", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z",
			Set: json.RawMessage(`{"update":{"artwork_url":"https://cdn.example/b.jpg","lyrics":"from-b"}}`)},
		{Seq: 3, OpID: "op-a2", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z",
			Set: json.RawMessage(`{"update":{"artwork_url":"https://cdn.example/a2.jpg","lyrics":"from-a2"}}`)},
	}
	tieSnap, err := Reduce(tieOps)
	if err != nil {
		t.Fatal(err)
	}
	if tieSnap.Tracks[0].ArtworkURL == nil || *tieSnap.Tracks[0].ArtworkURL != "https://cdn.example/b.jpg" ||
		tieSnap.Tracks[0].Lyrics == nil || *tieSnap.Tracks[0].Lyrics != "from-b" {
		t.Fatalf("tie-break wrong: artwork=%v lyrics=%v", tieSnap.Tracks[0].ArtworkURL, tieSnap.Tracks[0].Lyrics)
	}
	// Snapshot JSON always includes artwork_url/lyrics keys (null when unset).
	var bare Track
	b, err := json.Marshal(bare)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"artwork_url":null`) || !strings.Contains(string(b), `"lyrics":null`) {
		t.Fatalf("snapshot track must include artwork_url/lyrics null: %s", b)
	}
	// Canonical snapshot with values has expected key order around album_completion.
	ac := &AlbumCompletion{Album: "A", Complete: true, ExpectedTotal: 1, ExpectedTrackIDs: []string{"trk_A"}}
	full := Track{ID: "trk_A", AlbumCompletion: ac, ArtworkURL: StringPtr("https://cdn.example/c.jpg"), Lyrics: StringPtr("text")}
	b, err = json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"album_completion":{`) ||
		!strings.Contains(string(b), `"artwork_url":"https://cdn.example/c.jpg","lyrics":"text","synced_lyrics":null,"deleted":false`) {
		t.Fatalf("unexpected canonical track JSON: %s", b)
	}
}

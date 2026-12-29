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

func TestProtocolConstants(t *testing.T) {
	if ProtocolVersion != 2 {
		t.Fatalf("ProtocolVersion=%d, want 2", ProtocolVersion)
	}
	if len(ProtocolFeatures) != 1 || ProtocolFeatures[0] != "album_completion" {
		t.Fatalf("unexpected ProtocolFeatures: %v", ProtocolFeatures)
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

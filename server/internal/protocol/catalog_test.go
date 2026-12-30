package protocol

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCatalogActualFile(t *testing.T) {
	path := filepath.Join("..", "..", "..", "catalog.jsonl")
	f, err := os.Open(path)
	if err != nil {
		t.Skipf("catalog.jsonl not available: %v", err)
	}
	defer f.Close()
	tracks, stats, err := ParseCatalog(f)
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	if stats.Tracks != 1745 || len(tracks) != 1745 {
		t.Fatalf("expected 1745 tracks, got %d", stats.Tracks)
	}
	if stats.UniqueISRC != 1745 {
		t.Fatalf("expected 1745 unique ISRC, got %d", stats.UniqueISRC)
	}
	if stats.AliasEntries != 168 || stats.TracksWithAliases != 151 {
		t.Fatalf("unexpected alias coverage: %+v", stats)
	}
	if stats.TopRank != 99 {
		t.Fatalf("expected 99 top_rank, got %d", stats.TopRank)
	}
	if stats.Contexts["liked"] != 1743 || stats.Contexts["top2026"] != 99 {
		t.Fatalf("unexpected contexts: %+v", stats.Contexts)
	}
	first := tracks[0]
	if !strings.HasPrefix(first.OpID, "catalog:"+first.TrackID+":") {
		t.Fatalf("unexpected op id %q", first.OpID)
	}
	// Deterministic op ids for idempotent re-import.
	tracks2, _, err := ParseCatalog(mustOpen(t, path))
	if err != nil {
		t.Fatal(err)
	}
	for i := range tracks {
		if tracks[i].OpID != tracks2[i].OpID || string(tracks[i].Set) != string(tracks2[i].Set) {
			t.Fatalf("catalog parse is not deterministic at %d", i)
		}
	}
}

func mustOpen(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestParseCatalogRejectsBadRows(t *testing.T) {
	line := `{"id":"trk_BAD","isrc":"BAD","title":"","artists":[],"album":"","release_date":"","duration_ms":1,"label":"","spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z","contexts":[],"aliases":[],"top_rank":null}`
	if _, _, err := ParseCatalog(strings.NewReader(line)); err == nil {
		t.Fatal("expected error for invalid isrc/id")
	}
	dup := `{"id":"trk_AAAAAAAAAAAA","isrc":"AAAAAAAAAAAA","title":"T","artists":["A"],"album":"","release_date":"","duration_ms":1,"label":"","spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z","contexts":[],"aliases":[],"top_rank":null}`
	if _, _, err := ParseCatalog(strings.NewReader(dup + "\n" + dup)); err == nil {
		t.Fatal("expected duplicate id error")
	}
}

func TestParseCatalogRejectsV2FieldsAndULID(t *testing.T) {
	base := `{"id":"trk_AB12CD34EF56","isrc":"AB12CD34EF56","title":"T","artists":["A"],"album":"B","release_date":"","duration_ms":1,"label":"","spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z","contexts":[],"aliases":[],"top_rank":null`
	v2Fields := []string{
		`,"album_completion":null`,
		`,"album_artist":"A"`,
		`,"track_no":1`,
		`,"disc_no":1`,
		`,"path":"A/B/01.flac"`,
		`,"format":"flac"`,
		`,"size_bytes":1`,
		`,"sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`,
		`,"source":{"type":"http","url":"https://example.invalid/x"}`,
		`,"alt_sources":[]`,
	}
	for _, extra := range v2Fields {
		row := base + extra + "}"
		if _, _, err := ParseCatalog(strings.NewReader(row)); err == nil {
			t.Errorf("ParseCatalog must reject v2 field %s", extra)
		}
	}
	// A v1-shaped row with trk_<ULID> is rejected (bad ISRC or id mismatch).
	ulidRow := `{"id":"trk_01ARZ3NDEKTSV4RRFFQ69G5FAV","isrc":"AB12CD34EF56","title":"T","artists":["A"],"album":"B","release_date":"","duration_ms":1,"label":"","spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z","contexts":[],"aliases":[],"top_rank":null}`
	if _, _, err := ParseCatalog(strings.NewReader(ulidRow)); err == nil {
		t.Error("ParseCatalog must reject trk_<ULID> row")
	}
	// Every line of generated album-completion.jsonl is rejected by v1 ParseCatalog.
	acPath := filepath.Join("..", "..", "..", "album-completion.jsonl")
	acFile, err := os.Open(acPath)
	if err != nil {
		t.Skipf("album-completion.jsonl not available: %v", err)
	}
	defer acFile.Close()
	if _, _, err := ParseCatalog(acFile); err == nil {
		t.Error("ParseCatalog must reject album-completion.jsonl")
	}
}

func TestParseCatalogNormalizationAndErrors(t *testing.T) {
	// Lowercase + whitespace ISRC is normalized, id must match normalized form.
	row := `{"id":"trk_AB12CD34EF56","isrc":" ab12cd34ef56 ","title":"T","album":"","release_date":"","duration_ms":1,"label":"","spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z"}`
	tracks, stats, err := ParseCatalog(strings.NewReader(row))
	if err != nil {
		t.Fatalf("normalized row should pass: %v", err)
	}
	if stats.Tracks != 1 || stats.UniqueISRC != 1 || len(tracks) != 1 {
		t.Fatalf("unexpected stats %+v", stats)
	}
	setJSON := string(tracks[0].Set)
	for _, want := range []string{`"isrc":"AB12CD34EF56"`, `"artists":[]`, `"contexts":[]`, `"aliases":[]`} {
		if !strings.Contains(setJSON, want) {
			t.Errorf("expected %s in %s", want, setJSON)
		}
	}
	if strings.Contains(setJSON, `"artists":null`) || strings.Contains(setJSON, `"contexts":null`) || strings.Contains(setJSON, `"aliases":null`) {
		t.Fatalf("empty slices must be initialized: %s", setJSON)
	}

	cases := []struct{ name, input, want string }{
		{"id/isrc mismatch", `{"id":"trk_WRONG0000000","isrc":"AB12CD34EF56","title":"T","duration_ms":1,"spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z"}`, "field id"},
		{"empty title", `{"id":"trk_AB12CD34EF56","isrc":"AB12CD34EF56","title":"","duration_ms":1,"spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z"}`, "line 1"},
		{"bad isrc", `{"id":"trk_AB12CD34EF","isrc":"AB12CD34EF","title":"T","duration_ms":1,"spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z"}`, "field isrc"},
		{"trailing object", row + `{"id":"trk_ZZZZZZZZZZZZ"}`, "trailing data"},
		{"line 2 error", row + "\n" + `{"id":"trk_CD12CD34EF56","isrc":"CD12CD34EF56","title":"","duration_ms":1,"spotify_uri":"spotify:track:y","spotify_track_id":"y","added_at":"2026-12-29T05:08:19Z"}`, "line 2"},
	}
	for _, tc := range cases {
		_, _, err := ParseCatalog(strings.NewReader(tc.input))
		if err == nil {
			t.Errorf("%s: expected error", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not contain %q", tc.name, err, tc.want)
		}
	}
}

func TestParseCatalogArtworkAndLyrics(t *testing.T) {
	base := `{"id":"trk_AB12CD34EF56","isrc":"AB12CD34EF56","title":"T","artists":["A"],"album":"B","release_date":"","duration_ms":1,"label":"L","spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z","contexts":[],"aliases":[],"top_rank":null`
	// Absent fields: not present in add payload.
	tracks, _, err := ParseCatalog(strings.NewReader(base + "}"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(tracks[0].Set), `"artwork_url"`) || strings.Contains(string(tracks[0].Set), `"lyrics"`) || strings.Contains(string(tracks[0].Set), `"synced_lyrics"`) {
		t.Fatalf("absent optional fields must not appear in add: %s", tracks[0].Set)
	}
	// Present non-null values are validated and included.
	row := base + `,"artwork_url":"https://cdn-images.dzcdn.net/cover/500x500.jpg","lyrics":"line1\nline2","synced_lyrics":"[00:01.00] line1\n[00:02.00] line2"}`
	tracks, _, err = ParseCatalog(strings.NewReader(row))
	if err != nil {
		t.Fatalf("row with artwork_url/lyrics/synced_lyrics rejected: %v", err)
	}
	setJSON := string(tracks[0].Set)
	if !strings.Contains(setJSON, `"artwork_url":"https://cdn-images.dzcdn.net/cover/500x500.jpg"`) {
		t.Fatalf("artwork_url missing in add: %s", setJSON)
	}
	if !strings.Contains(setJSON, `"lyrics":"line1\nline2"`) {
		t.Fatalf("lyrics missing in add: %s", setJSON)
	}
	if !strings.Contains(setJSON, `"synced_lyrics":"[00:01.00] line1\n[00:02.00] line2"`) {
		t.Fatalf("synced_lyrics missing in add: %s", setJSON)
	}
	// artwork_url:null и lyrics:null принимаются, но симметрично опускаются из add
	// (явный null в строке каталога не должен менять состояние add-операцией).
	tracks, _, err = ParseCatalog(strings.NewReader(base + `,"artwork_url":null,"lyrics":null,"synced_lyrics":null}`))
	if err != nil {
		t.Fatalf("null optional fields rejected: %v", err)
	}
	if strings.Contains(string(tracks[0].Set), `"artwork_url"`) {
		t.Fatalf("artwork_url:null must be omitted from add: %s", tracks[0].Set)
	}
	if strings.Contains(string(tracks[0].Set), `"lyrics"`) {
		t.Fatalf("lyrics:null must be omitted from add: %s", tracks[0].Set)
	}
	if strings.Contains(string(tracks[0].Set), `"synced_lyrics"`) {
		t.Fatalf("synced_lyrics:null must be omitted from add: %s", tracks[0].Set)
	}
	// Invalid values rejected with line/field context.
	bad := []struct{ extra, want string }{
		{`,"artwork_url":"ftp://x/y.jpg"`, "field artwork_url"},
		{`,"artwork_url":"https://user@example.com/x.jpg"`, "field artwork_url"},
		{`,"artwork_url":"not-a-url"`, "field artwork_url"},
		{`,"artwork_url":1`, "field artwork_url"},
		{`,"lyrics":1`, "field lyrics"},
		{`,"lyrics":"a\u0000b"`, "field lyrics"},
		{`,"lyrics":"a\u0001b"`, "field lyrics"},
		{`,"synced_lyrics":1`, "field synced_lyrics"},
		{`,"synced_lyrics":"a\u0000b"`, "field synced_lyrics"},
		{`,"synced_lyrics":"a\u0001b"`, "field synced_lyrics"},
	}
	for _, tc := range bad {
		if _, _, err := ParseCatalog(strings.NewReader(base + tc.extra + "}")); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("extra %s: expected error containing %q, got %v", tc.extra, tc.want, err)
		}
	}
}

func TestParseCatalogLabelArtworkLyricsReachSnapshot(t *testing.T) {
	row := `{"id":"trk_AB12CD34EF56","isrc":"AB12CD34EF56","title":"T","artists":["A"],"album":"B","release_date":"","duration_ms":1,"label":"Label X","spotify_uri":"spotify:track:x","spotify_track_id":"x","added_at":"2026-12-29T05:08:19Z","contexts":[],"aliases":[],"top_rank":null,"artwork_url":"https://cdn-images.dzcdn.net/x/500x500.jpg","lyrics":"line1\nline2","synced_lyrics":"[00:01.00] line1\n[00:02.00] line2"}`
	tracks, _, err := ParseCatalog(strings.NewReader(row))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := Reduce([]StoredOp{{
		Seq: 1, OpID: tracks[0].OpID, DeviceID: "catalog", TrackID: tracks[0].TrackID,
		TS: "2026-12-29T12:00:00.000Z", Set: tracks[0].Set,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Tracks) != 1 {
		t.Fatalf("expected 1 track, got %d", len(snap.Tracks))
	}
	tr := snap.Tracks[0]
	if tr.Label == nil || *tr.Label != "Label X" {
		t.Fatalf("label lost: %v", tr.Label)
	}
	if tr.ArtworkURL == nil || *tr.ArtworkURL != "https://cdn-images.dzcdn.net/x/500x500.jpg" {
		t.Fatalf("artwork_url lost: %v", tr.ArtworkURL)
	}
	if tr.Lyrics == nil || *tr.Lyrics != "line1\nline2" {
		t.Fatalf("lyrics lost: %v", tr.Lyrics)
	}
	if tr.SyncedLyrics == nil || *tr.SyncedLyrics != "[00:01.00] line1\n[00:02.00] line2" {
		t.Fatalf("synced_lyrics lost: %v", tr.SyncedLyrics)
	}
}

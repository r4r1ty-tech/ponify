package protocol

import (
	"strings"
	"testing"
)

func TestParseAlbumCompletionRecordsValid(t *testing.T) {
	input := strings.Join([]string{
		`{"track_id":"trk_AB12CD34EF56","set":{"add":{"isrc":" ab12cd34ef56 ","title":"Track","artists":["Artist"],"album":"Album","album_artist":"Artist","contexts":["album_complete"],"album_completion":{"album":"Album","album_artist":"Artist","complete":true,"expected_total":2,"expected_track_ids":["trk_AB12CD34EF56","trk_01ARZ3NDEKTSV4RRFFQ69G5FAV"]}}}}`,
		`{"track_id":"trk_01ARZ3NDEKTSV4RRFFQ69G5FAV","set":{"add":{"title":"Missing","artists":["Artist"],"album":"Album","duration_ms":120000,"contexts":["album_complete"],"album_completion":{"album":"Album","album_artist":"Artist","complete":true,"expected_total":2,"expected_track_ids":["trk_AB12CD34EF56","trk_01ARZ3NDEKTSV4RRFFQ69G5FAV"]}}}}`,
		`{"track_id":"trk_CD12CD34EF56","set":{"update":{"album_completion":null}}}`,
		`{"track_id":"trk_EF12CD34EF56","set":{"update":{"album_artist":"Canonical"}}}`,
		``,
	}, "\n")
	records, stats, err := ParseAlbumCompletionRecords(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if stats.Lines != 4 || stats.Records != 4 || stats.Adds != 2 || stats.Updates != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if len(records) != 4 {
		t.Fatalf("expected 4 records, got %d", len(records))
	}
	// Records are sorted by track_id for deterministic imports.
	if records[0].TrackID != "trk_01ARZ3NDEKTSV4RRFFQ69G5FAV" || records[0].Action != SetAdd {
		t.Fatalf("unexpected first record: %+v", records[0])
	}
	for _, rec := range records {
		if !strings.HasPrefix(rec.OpID, "album-completion:"+rec.TrackID+":") || len(rec.OpID) != len("album-completion:")+len(rec.TrackID)+1+16 {
			t.Fatalf("unexpected op_id %q", rec.OpID)
		}
		ps, err := ParseSet(rec.Set)
		if err != nil {
			t.Fatalf("canonical set does not parse: %v (%s)", err, rec.Set)
		}
		canon2, err := ps.Canonical()
		if err != nil || string(canon2) != string(rec.Set) {
			t.Fatalf("set not canonical/stable: %s vs %s (%v)", rec.Set, canon2, err)
		}
	}
	// ISRC was normalized and stored.
	var isrcRec *AlbumCompletionRecord
	for i := range records {
		if records[i].TrackID == "trk_AB12CD34EF56" {
			isrcRec = &records[i]
		}
	}
	if isrcRec == nil || !strings.Contains(string(isrcRec.Set), `"isrc":"AB12CD34EF56"`) {
		t.Fatalf("isrc not normalized: %+v", isrcRec)
	}
	// Deterministic repeat parse.
	records2, stats2, err := ParseAlbumCompletionRecords(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if stats2 != stats {
		t.Fatalf("stats not deterministic: %+v vs %+v", stats, stats2)
	}
	for i := range records {
		if records[i].OpID != records2[i].OpID || string(records[i].Set) != string(records2[i].Set) {
			t.Fatalf("record %d not deterministic", i)
		}
	}
}

func TestParseAlbumCompletionRecordsErrors(t *testing.T) {
	validAdd := `{"track_id":"trk_AB12CD34EF56","set":{"add":{"isrc":"AB12CD34EF56","title":"T","artists":["A"],"album":"B"}}}`
	cases := []struct {
		name     string
		input    string
		contains []string
	}{
		{
			"add isrc null",
			`{"track_id":"trk_AB12CD34EF56","set":{"add":{"isrc":null,"title":"T"}}}`,
			[]string{"line 1", "trk_AB12CD34EF56", "field isrc"},
		},
		{
			"add ulid with isrc",
			`{"track_id":"trk_AB12CD34EF56","set":{"add":{"isrc":"CD12CD34EF56","title":"T"}}}`,
			[]string{"line 1", "trk_AB12CD34EF56", "field track_id"},
		},
		{
			"add no isrc with isrc-like id",
			`{"track_id":"trk_AB12CD34EF56","set":{"add":{"title":"T"}}}`,
			[]string{"line 1", "trk_AB12CD34EF56", "field track_id", "ULID"},
		},
		{
			"add bad ulid",
			`{"track_id":"trk_0000000000000000000000000I","set":{"add":{"title":"T"}}}`,
			[]string{"line 1", "trk_0000000000000000000000000I", "field track_id", "ULID"},
		},
		{
			"add bad isrc letters",
			`{"track_id":"trk_AB12CD34EF5","set":{"add":{"isrc":"AB12CD34EF5","title":"T"}}}`,
			[]string{"line 1", "field isrc"},
		},
		{
			"update empty fields",
			`{"track_id":"trk_AB12CD34EF56","set":{"update":{}}}`,
			[]string{"line 1", "trk_AB12CD34EF56", "empty"},
		},
		{
			"delete rejected",
			`{"track_id":"trk_AB12CD34EF56","set":{"deleted":true}}`,
			[]string{"line 1", "trk_AB12CD34EF56", "field set", "add or update"},
		},
		{
			"restore rejected",
			`{"track_id":"trk_AB12CD34EF56","set":{"restore":true}}`,
			[]string{"line 1", "trk_AB12CD34EF56", "field set", "add or update"},
		},
		{
			"trailing data",
			validAdd + validAdd,
			[]string{"line 1", "trailing"},
		},
		{
			"unknown top field",
			`{"track_id":"trk_AB12CD34EF56","set":{"restore":true},"extra":1}`,
			[]string{"line 1", "unknown field"},
		},
		{
			"invalid track id",
			`{"track_id":"bad","set":{"update":{"title":"X"}}}`,
			[]string{"line 1", "field track_id"},
		},
		{
			"missing set",
			`{"track_id":"trk_AB12CD34EF56"}`,
			[]string{"line 1", "trk_AB12CD34EF56", "field set"},
		},
		{
			"add empty title",
			`{"track_id":"trk_AB12CD34EF56","set":{"add":{"isrc":"AB12CD34EF56","title":""}}}`,
			[]string{"line 1", "trk_AB12CD34EF56", "title"},
		},
		{
			"bad album_completion",
			`{"track_id":"trk_AB12CD34EF56","set":{"update":{"album_completion":{"album":"A","album_artist":null,"complete":true,"expected_total":2,"expected_track_ids":["trk_A"]}}}}`,
			[]string{"line 1", "trk_AB12CD34EF56", "album_completion: expected_total (2) must equal unique expected_track_ids count (1)"},
		},
		{
			"album_completion missing field",
			`{"track_id":"trk_AB12CD34EF56","set":{"update":{"album_completion":{"album":"A","complete":true,"expected_total":1,"expected_track_ids":["trk_A"]}}}}`,
			[]string{"line 1", "trk_AB12CD34EF56", `album_completion: missing field "album_artist"`},
		},
		{
			"secret source key",
			`{"track_id":"trk_AB12CD34EF56","set":{"update":{"source":{"type":"torrent","cookie":"x"}}}}`,
			[]string{"line 1", "trk_AB12CD34EF56", "secret"},
		},
		{
			"duplicate track id",
			validAdd + "\n" + `{"track_id":"trk_AB12CD34EF56","set":{"update":{"title":"U"}}}`,
			[]string{"line 2", "trk_AB12CD34EF56", "duplicate track_id", "line 1"},
		},
		{
			"line 2 error",
			validAdd + "\n" + `{"track_id":"trk_CD12CD34EF56","set":{"deleted":true}}`,
			[]string{"line 2", "trk_CD12CD34EF56"},
		},
		{
			"malformed json",
			`{"track_id":`,
			[]string{"line 1"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ParseAlbumCompletionRecords(strings.NewReader(tc.input))
			if err == nil {
				t.Fatal("expected error")
			}
			for _, want := range tc.contains {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err.Error(), want)
				}
			}
		})
	}
}

func TestParseAlbumCompletionRecordsRejectsInvalidULIDWithISRCPresent(t *testing.T) {
	// Lowercase ISRC normalizes and matches the track id.
	line := `{"track_id":"trk_AB12CD34EF56","set":{"add":{"isrc":"  ab12cd34ef56  ","title":"T","artists":["A"],"album":"B"}}}`
	records, stats, err := ParseAlbumCompletionRecords(strings.NewReader(line))
	if err != nil {
		t.Fatal(err)
	}
	if stats.Adds != 1 || len(records) != 1 {
		t.Fatalf("unexpected result: %+v", stats)
	}
	// Explicit isrc key with wrong id fails with field track_id.
	bad := `{"track_id":"trk_01ARZ3NDEKTSV4RRFFQ69G5FAV","set":{"add":{"isrc":"AB12CD34EF56","title":"T"}}}`
	if _, _, err := ParseAlbumCompletionRecords(strings.NewReader(bad)); err == nil || !strings.Contains(err.Error(), "field track_id") {
		t.Fatalf("expected track_id mismatch, got %v", err)
	}
}

func TestParseAlbumCompletionRecordsAcceptsUpdateNullClear(t *testing.T) {
	line := `{"track_id":"trk_01ARZ3NDEKTSV4RRFFQ69G5FAV","set":{"update":{"album_completion":null}}}`
	records, stats, err := ParseAlbumCompletionRecords(strings.NewReader(line))
	if err != nil {
		t.Fatal(err)
	}
	if stats.Updates != 1 || len(records) != 1 || records[0].Action != SetUpdate {
		t.Fatalf("unexpected result: %+v %+v", stats, records)
	}
	if string(records[0].Set) != `{"update":{"album_completion":null}}` {
		t.Fatalf("unexpected canonical set: %s", records[0].Set)
	}
}

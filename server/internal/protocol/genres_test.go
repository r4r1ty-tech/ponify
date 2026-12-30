package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGenresValidationAndLWW(t *testing.T) {
	valid := []string{
		`{"update":{"genres":null}}`,
		`{"add":{"title":"X","genres":null}}`,
		`{"update":{"genres":[]}}`,
		`{"update":{"genres":["indie","rock","рок"]}}`,
		`{"update":{"genres":["` + strings.Repeat("a", 64) + `"]}}`,
		`{"update":{"genres":["g1","g2","g3","g4","g5","g6","g7","g8","g9","g10","g11","g12","g13","g14","g15","g16"]}}`,
	}
	for _, s := range valid {
		if _, err := ParseSet(json.RawMessage(s)); err != nil {
			t.Errorf("expected valid %s, got %v", s, err)
		}
	}
	invalid := []string{
		`{"update":{"genres":"rock"}}`,
		`{"update":{"genres":[""]}}`,
		`{"update":{"genres":[123]}}`,
		`{"update":{"genres":["` + strings.Repeat("a", 65) + `"]}}`,
		`{"update":{"genres":["` + strings.Repeat("я", 33) + `"]}}`, // 66 bytes UTF-8
		`{"update":{"genres":["g1","g2","g3","g4","g5","g6","g7","g8","g9","g10","g11","g12","g13","g14","g15","g16","g17"]}}`,
	}
	for _, s := range invalid {
		if _, err := ParseSet(json.RawMessage(s)); err == nil {
			t.Errorf("expected error for %s", s)
		}
	}

	// omitempty: bare Track JSON has no "genres" key.
	bare, err := json.Marshal(Track{ID: "trk_A"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bare), `"genres"`) {
		t.Fatalf("empty genres must be omitted: %s", bare)
	}

	// LWW reduce: set, update, clear with null.
	ops := []StoredOp{
		{Seq: 1, OpID: "op-1", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-30T12:00:00.000Z",
			Set: json.RawMessage(`{"add":{"title":"T","genres":["rock","indie","rock"]}}`)},
		{Seq: 2, OpID: "op-2", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-30T12:00:01.000Z",
			Set: json.RawMessage(`{"update":{"genres":["jazz"]}}`)},
		{Seq: 3, OpID: "op-3", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-30T11:59:59.000Z",
			Set: json.RawMessage(`{"update":{"genres":["old"]}}`)},
	}
	snap, err := Reduce(ops)
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.Tracks[0].Genres; len(got) != 1 || got[0] != "jazz" {
		t.Fatalf("genres=%v, want [jazz]", got)
	}
	b, err := json.Marshal(snap.Tracks[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"genres":["jazz"]`) {
		t.Fatalf("expected genres in JSON: %s", b)
	}

	ops = append(ops, StoredOp{
		Seq: 4, OpID: "op-4", DeviceID: "a", TrackID: "trk_A", TS: "2026-12-30T12:00:02.000Z",
		Set: json.RawMessage(`{"update":{"genres":null}}`),
	})
	snap, err = Reduce(ops)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Tracks[0].Genres != nil {
		t.Fatalf("expected nil genres after null clear, got %v", snap.Tracks[0].Genres)
	}
}

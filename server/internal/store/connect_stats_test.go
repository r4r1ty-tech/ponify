package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
)

func TestMigrateV2ToV3Idempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v2.db")
	db, err := sql.Open("sqlite", "file:"+escapeDSNPath(path))
	if err != nil {
		t.Fatal(err)
	}
	v2SQL := schema + authSchema + `
ALTER TABLE devices ADD COLUMN user_id TEXT REFERENCES users(user_id);
ALTER TABLE devices ADD COLUMN device_name TEXT NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN platform TEXT NOT NULL DEFAULT '';
ALTER TABLE devices ADD COLUMN created_by TEXT NOT NULL DEFAULT 'cli';
INSERT OR IGNORE INTO users(user_id, display_name, created_at, disabled) VALUES ('usr_default', 'Default', '2026-12-29T10:00:00.000Z', 0);
INSERT OR REPLACE INTO meta(key, value) VALUES ('schema_version', '2');
`
	if _, err := db.Exec(v2SQL); err != nil {
		t.Fatal(err)
	}
	h := protocol.HashToken("v2-device-token-0123456789abcdef")
	if _, err := db.Exec(`INSERT INTO devices(device_id, user_id, token_sha256, created_at, revoked) VALUES ('dev_v2', 'usr_default', ?, '2026-12-29T10:00:00.000Z', 0)`, h); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open v2 db: %v", err)
	}
	ver, err := st.SchemaVersion()
	if err != nil || ver != "3" {
		t.Fatalf("schema_version=%q err=%v, want 3", ver, err)
	}
	if err := st.UpsertDevicePushEndpoint("dev_v2", "https://ntfy.example/up123", "2026-12-30T10:00:00.000Z"); err != nil {
		t.Fatalf("upsert push endpoint: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen again: migration must be idempotent and keep data intact.
	st2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen v3 db: %v", err)
	}
	defer st2.Close()
	ver, err = st2.SchemaVersion()
	if err != nil || ver != "3" {
		t.Fatalf("schema_version after reopen=%q err=%v, want 3", ver, err)
	}
	ep, ok, err := st2.GetDevicePushEndpoint("dev_v2")
	if err != nil || !ok || ep != "https://ntfy.example/up123" {
		t.Fatalf("push endpoint lost: ep=%q ok=%v err=%v", ep, ok, err)
	}
}

func TestConnectPendingCommandsClaimAndExpiry(t *testing.T) {
	st, _ := openTest(t)
	if err := st.InsertPendingCommand(PendingCommand{
		CmdID:          "cmd_exp",
		UserID:         "usr_a",
		TargetDeviceID: "dev_1",
		FromDeviceID:   "dev_2",
		CommandJSON:    `{"type":"play"}`,
		CreatedAt:      "2026-12-30T10:00:00.000Z",
		ExpiresAt:      "2026-12-30T10:01:30.000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertPendingCommand(PendingCommand{
		CmdID:          "cmd_ok",
		UserID:         "usr_a",
		TargetDeviceID: "dev_1",
		FromDeviceID:   "dev_2",
		CommandJSON:    `{"type":"pause"}`,
		CreatedAt:      "2026-12-30T10:02:00.000Z",
		ExpiresAt:      "2026-12-30T10:03:30.000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertPendingCommand(PendingCommand{
		CmdID:          "cmd_other_user",
		UserID:         "usr_b",
		TargetDeviceID: "dev_1",
		FromDeviceID:   "dev_3",
		CommandJSON:    `{"type":"next"}`,
		CreatedAt:      "2026-12-30T10:02:00.000Z",
		ExpiresAt:      "2026-12-30T10:03:30.000Z",
	}); err != nil {
		t.Fatal(err)
	}

	got, err := st.ClaimPendingCommands("usr_a", "dev_1", "2026-12-30T10:02:30.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].CmdID != "cmd_ok" {
		t.Fatalf("claimed=%+v, want only cmd_ok", got)
	}
	// Second claim returns empty.
	got2, err := st.ClaimPendingCommands("usr_a", "dev_1", "2026-12-30T10:02:31.000Z")
	if err != nil || len(got2) != 0 {
		t.Fatalf("second claim=%+v err=%v, want empty", got2, err)
	}
	deleted, err := st.CleanupExpiredCommands("2026-12-30T10:02:00.000Z")
	if err != nil || deleted != 1 {
		t.Fatalf("cleanup deleted=%d err=%v, want 1", deleted, err)
	}
}

func TestListeningEventsIdempotencySummaryAndTopCap(t *testing.T) {
	st, _ := openTest(t)
	var events []ListeningEvent
	for i := 0; i < 60; i++ {
		events = append(events, ListeningEvent{
			EventID:    fmt.Sprintf("ev_%03d", i),
			UserID:     "usr_a",
			DeviceID:   "laptop",
			TrackID:    fmt.Sprintf("trk_%03d", i),
			Title:      fmt.Sprintf("Track %03d", i),
			Artists:    []string{fmt.Sprintf("Artist %03d", i)},
			Album:      fmt.Sprintf("Album %03d", i),
			Genres:     []string{"rock", fmt.Sprintf("sub_%03d", i)},
			StartedAt:  "2026-12-29T12:00:00.000Z",
			ListenedMS: int64(1000 * (i + 1)),
			DurationMS: 180000,
			Completed:  true,
		})
	}
	acc, dup, err := st.InsertListeningEvents(events, "2026-12-29T12:05:00.000Z")
	if err != nil || acc != 60 || dup != 0 {
		t.Fatalf("first insert acc=%d dup=%d err=%v", acc, dup, err)
	}
	acc, dup, err = st.InsertListeningEvents(events[:5], "2026-12-29T12:05:01.000Z")
	if err != nil || acc != 0 || dup != 5 {
		t.Fatalf("duplicate insert acc=%d dup=%d err=%v", acc, dup, err)
	}
	sum, err := st.GetStatsSummary("usr_a", "2026-12-28T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if sum.TotalPlays != 60 || len(sum.TopTracks) != 50 || len(sum.TopArtists) != 50 || len(sum.TopAlbums) != 50 || len(sum.TopGenres) != 50 {
		t.Fatalf("unexpected summary counts: plays=%d tracks=%d artists=%d albums=%d genres=%d",
			sum.TotalPlays, len(sum.TopTracks), len(sum.TopArtists), len(sum.TopAlbums), len(sum.TopGenres))
	}
	if sum.TopTracks[0].TrackID != "trk_059" {
		t.Fatalf("top track=%s, want trk_059", sum.TopTracks[0].TrackID)
	}
	if sum.TopGenres[0].Name != "rock" || sum.TopGenres[0].Plays != 60 {
		t.Fatalf("top genre=%+v, want rock with 60 plays", sum.TopGenres[0])
	}
	// Isolation: usr_b can insert the exact same event_id without colliding or leaking existence.
	accB, dupB, err := st.InsertListeningEvents([]ListeningEvent{{
		EventID:    "ev_000",
		UserID:     "usr_b",
		DeviceID:   "phone_b",
		TrackID:    "trk_b",
		Title:      "B Track",
		StartedAt:  "2026-12-29T12:00:00.000Z",
		ListenedMS: 42000,
		DurationMS: 120000,
	}}, "2026-12-29T12:05:02.000Z")
	if err != nil || accB != 1 || dupB != 0 {
		t.Fatalf("usr_b same event_id insert acc=%d dup=%d err=%v, want acc=1 dup=0", accB, dupB, err)
	}
	sumB, err := st.GetStatsSummary("usr_b", "")
	if err != nil || sumB.TotalPlays != 1 || sumB.TotalListenedMS != 42000 {
		t.Fatalf("usr_b summary=%+v err=%v", sumB, err)
	}
	deleted, err := st.DeleteListeningEventsForUser("usr_a")
	if err != nil || deleted != 60 {
		t.Fatalf("delete=%d err=%v", deleted, err)
	}
	// usr_b's row with the same event_id must remain intact.
	sumBAfter, err := st.GetStatsSummary("usr_b", "")
	if err != nil || sumBAfter.TotalPlays != 1 {
		t.Fatalf("usr_b summary after usr_a delete=%+v err=%v", sumBAfter, err)
	}
}

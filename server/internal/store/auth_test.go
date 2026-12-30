package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
)

func TestMigrateV1ToV2Idempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	db, err := sql.Open("sqlite", "file:"+escapeDSNPath(path))
	if err != nil {
		t.Fatal(err)
	}
	v1Schema := `
CREATE TABLE ops (
  seq         INTEGER PRIMARY KEY AUTOINCREMENT,
  op_id       TEXT NOT NULL UNIQUE,
  device_id   TEXT NOT NULL,
  track_id    TEXT NOT NULL,
  ts          TEXT NOT NULL,
  payload     TEXT NOT NULL,
  received_at TEXT NOT NULL
);
CREATE TABLE devices (
  device_id    TEXT PRIMARY KEY,
  token_sha256 TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  last_seen_at TEXT,
  revoked      INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX devices_token ON devices(token_sha256);
CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
INSERT INTO meta(key, value) VALUES ('schema_version', '1');
`
	if _, err := db.Exec(v1Schema); err != nil {
		t.Fatal(err)
	}
	legacyHash := protocol.HashToken("legacy-token-0123456789abcdef")
	if _, err := db.Exec(`INSERT INTO devices(device_id, token_sha256, created_at, revoked) VALUES ('legacy-laptop', ?, '2026-12-29T10:00:00.000Z', 0)`, legacyHash); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open v1 db: %v", err)
	}
	ver, err := st.SchemaVersion()
	if err != nil || ver != "3" {
		t.Fatalf("schema_version=%q err=%v, want 3", ver, err)
	}
	dev, ok, err := st.LookupDeviceByTokenHash(legacyHash)
	if err != nil || !ok {
		t.Fatalf("lookup legacy device failed: ok=%v err=%v", ok, err)
	}
	if dev.UserID != defaultUserID {
		t.Fatalf("legacy device user_id=%q, want %q", dev.UserID, defaultUserID)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen again to verify migration is idempotent.
	st2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen v2 db: %v", err)
	}
	defer st2.Close()
	ver, err = st2.SchemaVersion()
	if err != nil || ver != "3" {
		t.Fatalf("schema_version after reopen=%q err=%v, want 3", ver, err)
	}
	devs, err := st2.ListDevicesForUser(defaultUserID)
	if err != nil || len(devs) != 1 || devs[0].DeviceID != "legacy-laptop" {
		t.Fatalf("ListDevicesForUser=%+v err=%v", devs, err)
	}
}

func TestCleanupExpiredChallenges(t *testing.T) {
	st, _ := openTest(t)
	if err := st.CreateChallenge(AuthChallenge{
		ChallengeID:     "chl_old",
		Kind:            ChallengeKindPair,
		PollTokenSHA256: protocol.HashToken("p1"),
		DeviceID:        "dev_1",
		CreatedAt:       "2026-12-30T10:00:00.000Z",
		ExpiresAt:       "2026-12-30T10:10:00.000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateChallenge(AuthChallenge{
		ChallengeID:     "chl_recent_exp",
		Kind:            ChallengeKindPair,
		PollTokenSHA256: protocol.HashToken("p2"),
		DeviceID:        "dev_2",
		CreatedAt:       "2026-12-30T11:40:00.000Z",
		ExpiresAt:       "2026-12-30T11:50:00.000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateChallenge(AuthChallenge{
		ChallengeID:     "chl_active",
		Kind:            ChallengeKindPair,
		PollTokenSHA256: protocol.HashToken("p3"),
		DeviceID:        "dev_3",
		CreatedAt:       "2026-12-30T11:55:00.000Z",
		ExpiresAt:       "2026-12-30T12:05:00.000Z",
	}); err != nil {
		t.Fatal(err)
	}

	deleted, err := st.CleanupExpiredChallenges("2026-12-30T12:00:00.000Z", "2026-12-30T11:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Fatalf("deleted=%d, want 1", deleted)
	}
	if _, found, err := st.GetChallenge("chl_old"); err != nil || found {
		t.Fatalf("chl_old should be deleted: found=%v err=%v", found, err)
	}
	chRecent, found, err := st.GetChallenge("chl_recent_exp")
	if err != nil || !found || chRecent.Status != ChallengeStatusExpired {
		t.Fatalf("chl_recent_exp=%+v found=%v err=%v", chRecent, found, err)
	}
	chActive, found, err := st.GetChallenge("chl_active")
	if err != nil || !found || chActive.Status != ChallengeStatusPending {
		t.Fatalf("chl_active=%+v found=%v err=%v", chActive, found, err)
	}
}

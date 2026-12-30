// Package store persists the ponify operation log, devices and metadata in SQLite.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
)

// Store wraps the SQLite database.
type Store struct {
	db   *sql.DB
	path string
}

// Device is a registered sync client.
type Device struct {
	DeviceID    string  `json:"device_id"`
	UserID      string  `json:"user_id"`
	DeviceName  string  `json:"device_name"`
	Platform    string  `json:"platform"`
	CreatedBy   string  `json:"created_by,omitempty"`
	TokenSHA256 string  `json:"-"`
	CreatedAt   string  `json:"created_at"`
	LastSeenAt  *string `json:"last_seen_at"`
	Revoked     bool    `json:"revoked"`
}

const defaultUserID = "usr_default"

const schema = `
CREATE TABLE IF NOT EXISTS ops (
  seq         INTEGER PRIMARY KEY AUTOINCREMENT,
  op_id       TEXT NOT NULL UNIQUE,
  device_id   TEXT NOT NULL,
  track_id    TEXT NOT NULL,
  ts          TEXT NOT NULL,
  payload     TEXT NOT NULL,
  received_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ops_track ON ops(track_id);
CREATE TABLE IF NOT EXISTS devices (
  device_id    TEXT PRIMARY KEY,
  token_sha256 TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  last_seen_at TEXT,
  revoked      INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS devices_token ON devices(token_sha256);
CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
INSERT OR IGNORE INTO meta(key, value) VALUES ('schema_version', '1');
`

const authSchema = `
CREATE TABLE IF NOT EXISTS users (
  user_id      TEXT PRIMARY KEY,
  display_name TEXT NOT NULL DEFAULT '',
  created_at   TEXT NOT NULL,
  disabled     INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS auth_identities (
  identity_id  TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(user_id),
  provider     TEXT NOT NULL,
  subject      TEXT NOT NULL,
  username     TEXT NOT NULL DEFAULT '',
  verified_at  TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  UNIQUE(provider, subject)
);
CREATE TABLE IF NOT EXISTS auth_challenges (
  challenge_id      TEXT PRIMARY KEY,
  kind              TEXT NOT NULL,
  status            TEXT NOT NULL,
  poll_token_sha256 TEXT NOT NULL,
  pair_code_sha256  TEXT NOT NULL DEFAULT '',
  user_id           TEXT REFERENCES users(user_id),
  device_id         TEXT NOT NULL,
  device_name       TEXT NOT NULL DEFAULT '',
  platform          TEXT NOT NULL DEFAULT '',
  tg_user_id        TEXT NOT NULL DEFAULT '',
  created_ip        TEXT NOT NULL DEFAULT '',
  created_at        TEXT NOT NULL,
  expires_at        TEXT NOT NULL,
  consumed_at       TEXT
);
CREATE INDEX IF NOT EXISTS auth_challenges_expires ON auth_challenges(expires_at);
`

const connectStatsSchema = `
CREATE TABLE IF NOT EXISTS device_push_endpoints (
  device_id  TEXT PRIMARY KEY REFERENCES devices(device_id),
  endpoint   TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS connect_pending_commands (
  cmd_id           TEXT PRIMARY KEY,
  user_id          TEXT NOT NULL,
  target_device_id TEXT NOT NULL,
  from_device_id   TEXT NOT NULL,
  command_json     TEXT NOT NULL,
  created_at       TEXT NOT NULL,
  expires_at       TEXT NOT NULL,
  delivered_at     TEXT
);
CREATE INDEX IF NOT EXISTS connect_pending_target ON connect_pending_commands(target_device_id, delivered_at, expires_at);
CREATE TABLE IF NOT EXISTS listening_events (
  event_id       TEXT NOT NULL,
  user_id        TEXT NOT NULL,
  device_id      TEXT NOT NULL,
  track_id       TEXT NOT NULL,
  title          TEXT NOT NULL DEFAULT '',
  artists_json   TEXT NOT NULL DEFAULT '[]',
  album          TEXT NOT NULL DEFAULT '',
  genres_json    TEXT NOT NULL DEFAULT '[]',
  started_at     TEXT NOT NULL,
  listened_ms    INTEGER NOT NULL,
  duration_ms    INTEGER NOT NULL DEFAULT 0,
  completed      INTEGER NOT NULL DEFAULT 0,
  source_context TEXT NOT NULL DEFAULT '',
  received_at    TEXT NOT NULL,
  PRIMARY KEY (user_id, event_id)
);
CREATE INDEX IF NOT EXISTS listening_events_user_started ON listening_events(user_id, started_at);
CREATE INDEX IF NOT EXISTS listening_events_user_track ON listening_events(user_id, track_id);
`

// Open opens (creating if needed) the SQLite database and applies the schema.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("empty database path")
	}
	if path != ":memory:" {
		if dir := filepath.Dir(path); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, fmt.Errorf("create db dir: %w", err)
			}
		}
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, fmt.Errorf("create db file: %w", err)
		}
		if err := f.Close(); err != nil {
			return nil, fmt.Errorf("close db file: %w", err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return nil, fmt.Errorf("chmod db file: %w", err)
		}
	}
	dsn := "file:" + escapeDSNPath(path) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	if path == ":memory:" {
		dsn = "file::memory:?_pragma=busy_timeout(5000)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// A single connection serializes writes and keeps memory usage low.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := migrateV1ToV2(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate v1->v2: %w", err)
	}
	if err := migrateV2ToV3(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate v2->v3: %w", err)
	}
	if path != ":memory:" {
		for _, p := range []string{path, path + "-wal", path + "-shm"} {
			if _, err := os.Stat(p); err == nil {
				if err := os.Chmod(p, 0o600); err != nil {
					_ = db.Close()
					return nil, fmt.Errorf("chmod %s: %w", p, err)
				}
			}
		}
	}
	return &Store{db: db, path: path}, nil
}

// escapeDSNPath percent-encodes characters special in SQLite file: URIs
// (?, #, %) while keeping path separators intact.
func escapeDSNPath(path string) string {
	escaped := url.PathEscape(filepath.ToSlash(path))
	return strings.ReplaceAll(escaped, "%2F", "/")
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// UpsertDeviceToken registers a device or rotates its token hash.
func (s *Store) UpsertDeviceToken(deviceID, tokenHash, now string) error {
	if !protocol.ValidDeviceID(deviceID) {
		return errors.New("invalid device_id")
	}
	if len(tokenHash) != 64 {
		return errors.New("invalid token hash")
	}
	_, err := s.db.Exec(`
INSERT INTO devices(device_id, user_id, token_sha256, created_at, revoked, created_by)
VALUES (?, ?, ?, ?, 0, 'cli')
ON CONFLICT(device_id) DO UPDATE SET
  token_sha256 = excluded.token_sha256,
  revoked = 0`, deviceID, defaultUserID, tokenHash, now)
	if err != nil {
		return fmt.Errorf("upsert device: %w", err)
	}
	return nil
}

// BootstrapDeviceToken inserts a device only if it does not exist yet.
// Existing records (including revoked ones and their token hash) are left untouched.
func (s *Store) BootstrapDeviceToken(deviceID, tokenHash, now string) (bool, error) {
	if !protocol.ValidDeviceID(deviceID) {
		return false, errors.New("invalid device_id")
	}
	if len(tokenHash) != 64 {
		return false, errors.New("invalid token hash")
	}
	res, err := s.db.Exec(`
INSERT INTO devices(device_id, user_id, token_sha256, created_at, revoked, created_by)
VALUES (?, ?, ?, ?, 0, 'cli')
ON CONFLICT(device_id) DO NOTHING`, deviceID, defaultUserID, tokenHash, now)
	if err != nil {
		return false, fmt.Errorf("bootstrap device: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// LookupDeviceByTokenHash finds a device by sha256(token) hex.
func (s *Store) LookupDeviceByTokenHash(hash string) (Device, bool, error) {
	var d Device
	var last sql.NullString
	var revoked int
	err := s.db.QueryRow(`SELECT device_id, COALESCE(user_id, 'usr_default'), COALESCE(device_name, ''), COALESCE(platform, ''), COALESCE(created_by, 'cli'), token_sha256, created_at, last_seen_at, revoked FROM devices WHERE token_sha256 = ?`, hash).
		Scan(&d.DeviceID, &d.UserID, &d.DeviceName, &d.Platform, &d.CreatedBy, &d.TokenSHA256, &d.CreatedAt, &last, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, false, nil
	}
	if err != nil {
		return Device{}, false, fmt.Errorf("lookup device: %w", err)
	}
	if last.Valid {
		v := last.String
		d.LastSeenAt = &v
	}
	d.Revoked = revoked != 0
	return d, true, nil
}

// TouchDevice updates last_seen_at.
func (s *Store) TouchDevice(deviceID, now string) error {
	_, err := s.db.Exec(`UPDATE devices SET last_seen_at = ? WHERE device_id = ?`, now, deviceID)
	return err
}

// RevokeDevice marks a device revoked; returns false if not found.
func (s *Store) RevokeDevice(deviceID string) (bool, error) {
	res, err := s.db.Exec(`UPDATE devices SET revoked = 1 WHERE device_id = ?`, deviceID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ListDevices returns all devices (without token hashes in JSON output).
func (s *Store) ListDevices() ([]Device, error) {
	rows, err := s.db.Query(`SELECT device_id, COALESCE(user_id, 'usr_default'), COALESCE(device_name, ''), COALESCE(platform, ''), COALESCE(created_by, 'cli'), created_at, last_seen_at, revoked FROM devices ORDER BY device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Device
	for rows.Next() {
		var d Device
		var last sql.NullString
		var revoked int
		if err := rows.Scan(&d.DeviceID, &d.UserID, &d.DeviceName, &d.Platform, &d.CreatedBy, &d.CreatedAt, &last, &revoked); err != nil {
			return nil, err
		}
		if last.Valid {
			v := last.String
			d.LastSeenAt = &v
		}
		d.Revoked = revoked != 0
		out = append(out, d)
	}
	return out, rows.Err()
}

// InsertOps inserts operations in one transaction, skipping duplicate op_ids.
func (s *Store) InsertOps(ins []protocol.OpInsert, now string) (accepted, duplicates []string, maxSeq int64, err error) {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	exists, err := tx.Prepare(`SELECT 1 FROM ops WHERE op_id = ?`)
	if err != nil {
		return nil, nil, 0, err
	}
	defer exists.Close()
	insert, err := tx.Prepare(`INSERT INTO ops(op_id, device_id, track_id, ts, payload, received_at) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return nil, nil, 0, err
	}
	defer insert.Close()
	accepted = []string{}
	duplicates = []string{}
	for _, op := range ins {
		var one int
		switch scanErr := exists.QueryRow(op.OpID).Scan(&one); {
		case scanErr == nil:
			duplicates = append(duplicates, op.OpID)
			continue
		case !errors.Is(scanErr, sql.ErrNoRows):
			err = scanErr
			return nil, nil, 0, fmt.Errorf("check op: %w", err)
		}
		if _, err = insert.Exec(op.OpID, op.DeviceID, op.TrackID, op.TS, op.Payload, now); err != nil {
			return nil, nil, 0, fmt.Errorf("insert op: %w", err)
		}
		accepted = append(accepted, op.OpID)
	}
	if err = tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM ops`).Scan(&maxSeq); err != nil {
		return nil, nil, 0, fmt.Errorf("max seq: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, 0, fmt.Errorf("commit: %w", err)
	}
	return accepted, duplicates, maxSeq, nil
}

func scanOps(rows *sql.Rows, limit int) ([]protocol.StoredOp, error) {
	ops := []protocol.StoredOp{}
	for rows.Next() {
		var op protocol.StoredOp
		var payload string
		if err := rows.Scan(&op.Seq, &op.OpID, &op.DeviceID, &op.TrackID, &op.TS, &payload, &op.ReceivedAt); err != nil {
			return nil, err
		}
		op.Set = json.RawMessage(payload)
		ops = append(ops, op)
		if limit > 0 && len(ops) >= limit {
			break
		}
	}
	return ops, rows.Err()
}

// ListOpsSince returns up to limit ops with seq > since plus has_more and next_seq.
func (s *Store) ListOpsSince(since int64, limit int) (ops []protocol.StoredOp, hasMore bool, nextSeq int64, err error) {
	rows, err := s.db.Query(`SELECT seq, op_id, device_id, track_id, ts, payload, received_at FROM ops WHERE seq > ? ORDER BY seq ASC LIMIT ?`, since, limit+1)
	if err != nil {
		return nil, false, 0, err
	}
	defer rows.Close()
	ops, err = scanOps(rows, 0)
	if err != nil {
		return nil, false, 0, err
	}
	if len(ops) > limit {
		ops = ops[:limit]
		hasMore = true
	}
	nextSeq = since
	if len(ops) > 0 {
		nextSeq = ops[len(ops)-1].Seq
	}
	return ops, hasMore, nextSeq, nil
}

// AllOpsWithSeq returns a consistent snapshot of all ops and the max seq.
func (s *Store) AllOpsWithSeq() (ops []protocol.StoredOp, seq int64, err error) {
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(`SELECT seq, op_id, device_id, track_id, ts, payload, received_at FROM ops ORDER BY seq ASC`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	ops, err = scanOps(rows, 0)
	if err != nil {
		return nil, 0, err
	}
	if len(ops) > 0 {
		seq = ops[len(ops)-1].Seq
	}
	return ops, seq, nil
}

// MaxSeq returns the last assigned seq (0 if empty).
func (s *Store) MaxSeq() (int64, error) {
	var seq int64
	err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM ops`).Scan(&seq)
	return seq, err
}

// MaxTSByDevice returns the max timestamp written by a device, or "".
func (s *Store) MaxTSByDevice(deviceID string) (string, error) {
	var ts sql.NullString
	err := s.db.QueryRow(`SELECT MAX(ts) FROM ops WHERE device_id = ?`, deviceID).Scan(&ts)
	if err != nil {
		return "", err
	}
	return ts.String, nil
}

// BackupTo writes a consistent SQLite backup via VACUUM INTO into a temp file,
// fsyncs it and atomically renames it to dst with mode 0600.
func (s *Store) BackupTo(dst string) error {
	if dst == "" {
		return errors.New("empty backup path")
	}
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("backup destination exists: %s", dst)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create backup dir: %w", err)
	}
	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp backup: %w", err)
	}
	tmp := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Remove(tmp); err != nil {
		return fmt.Errorf("prepare temp backup: %w", err)
	}
	defer func() { _ = os.Remove(tmp) }()
	quoted := "'" + strings.ReplaceAll(tmp, "'", "''") + "'"
	if _, err := s.db.Exec(`VACUUM INTO ` + quoted); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return fmt.Errorf("chmod backup: %w", err)
	}
	f, err := os.OpenFile(tmp, os.O_RDONLY, 0)
	if err != nil {
		return fmt.Errorf("open backup: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("fsync backup: %w", err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	// os.Link publishes the finished file atomically and fails if dst appeared
	// concurrently (no TOCTOU overwrite, unlike plain rename).
	if err := os.Link(tmp, dst); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("backup destination exists: %s", dst)
		}
		return fmt.Errorf("link backup: %w", err)
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

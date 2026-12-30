package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
)

const (
	ChallengeKindTelegram = "telegram"
	ChallengeKindPair     = "pair"

	ChallengeStatusPending  = "pending"
	ChallengeStatusApproved = "approved"
	ChallengeStatusConsumed = "consumed"
	ChallengeStatusDenied   = "denied"
	ChallengeStatusExpired  = "expired"
)

var (
	ErrChallengeNotFound    = errors.New("challenge not found")
	ErrChallengeUnavailable = errors.New("challenge unavailable or expired")
	ErrChallengeConsumed    = errors.New("challenge already consumed")
	ErrInvalidPollToken     = errors.New("invalid poll token")
	ErrInvalidPairCode      = errors.New("invalid pair code")
	ErrUserDisabled         = errors.New("user is disabled")
)

// AuthChallenge represents a pending or completed login/pairing challenge.
type AuthChallenge struct {
	ChallengeID     string
	Kind            string
	Status          string
	PollTokenSHA256 string
	PairCodeSHA256  string
	UserID          string
	DeviceID        string
	DeviceName      string
	Platform        string
	TgUserID        string
	CreatedIP       string
	CreatedAt       string
	ExpiresAt       string
	ConsumedAt      string
}

// ConsumeResult is returned by ConsumeChallenge.
type ConsumeResult struct {
	Status    string
	DeviceID  string
	UserID    string
	ExpiresAt string
}

func migrateV1ToV2(db *sql.DB) error {
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if _, err = tx.Exec(authSchema); err != nil {
		return fmt.Errorf("apply auth schema: %w", err)
	}

	now := protocol.FormatTS(time.Now().UTC())
	if _, err = tx.Exec(
		`INSERT OR IGNORE INTO users(user_id, display_name, created_at, disabled) VALUES (?, ?, ?, 0)`,
		defaultUserID, "Default User", now,
	); err != nil {
		return fmt.Errorf("insert default user: %w", err)
	}

	cols, err := tableColumnsTx(tx, "devices")
	if err != nil {
		return fmt.Errorf("inspect devices columns: %w", err)
	}
	alters := []struct {
		col string
		ddl string
	}{
		{"user_id", `ALTER TABLE devices ADD COLUMN user_id TEXT REFERENCES users(user_id)`},
		{"device_name", `ALTER TABLE devices ADD COLUMN device_name TEXT NOT NULL DEFAULT ''`},
		{"platform", `ALTER TABLE devices ADD COLUMN platform TEXT NOT NULL DEFAULT ''`},
		{"created_by", `ALTER TABLE devices ADD COLUMN created_by TEXT NOT NULL DEFAULT 'cli'`},
	}
	for _, a := range alters {
		if !cols[a.col] {
			if _, err = tx.Exec(a.ddl); err != nil {
				return fmt.Errorf("alter devices add %s: %w", a.col, err)
			}
		}
	}

	if _, err = tx.Exec(`UPDATE devices SET user_id = ? WHERE user_id IS NULL OR user_id = ''`, defaultUserID); err != nil {
		return fmt.Errorf("backfill devices user_id: %w", err)
	}
	if _, err = tx.Exec(`CREATE INDEX IF NOT EXISTS devices_user ON devices(user_id)`); err != nil {
		return fmt.Errorf("create devices_user index: %w", err)
	}
	var curVer string
	_ = tx.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&curVer)
	if curVer == "" || curVer == "1" {
		if _, err = tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES ('schema_version', '2')`); err != nil {
			return fmt.Errorf("update schema_version: %w", err)
		}
	}

	return tx.Commit()
}

func migrateV2ToV3(db *sql.DB) error {
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if _, err = tx.Exec(connectStatsSchema); err != nil {
		return fmt.Errorf("apply connect/stats schema: %w", err)
	}
	if _, err = tx.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES ('schema_version', '3')`); err != nil {
		return fmt.Errorf("update schema_version: %w", err)
	}

	return tx.Commit()
}

func tableColumnsTx(tx *sql.Tx, table string) (map[string]bool, error) {
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

func randomID(prefix string, numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

// SchemaVersion returns the current schema_version from meta.
func (s *Store) SchemaVersion() (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v)
	return v, err
}

// CreateChallenge inserts a new pending auth_challenges row.
func (s *Store) CreateChallenge(ch AuthChallenge) error {
	_, err := s.db.Exec(`
INSERT INTO auth_challenges(
  challenge_id, kind, status, poll_token_sha256, pair_code_sha256,
  user_id, device_id, device_name, platform, tg_user_id,
  created_ip, created_at, expires_at
) VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?)`,
		ch.ChallengeID, ch.Kind, ChallengeStatusPending, ch.PollTokenSHA256, ch.PairCodeSHA256,
		ch.UserID, ch.DeviceID, ch.DeviceName, ch.Platform, ch.TgUserID,
		ch.CreatedIP, ch.CreatedAt, ch.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("create challenge: %w", err)
	}
	return nil
}

// GetChallenge returns a challenge by ID.
func (s *Store) GetChallenge(challengeID string) (AuthChallenge, bool, error) {
	var ch AuthChallenge
	var userID, consumedAt sql.NullString
	err := s.db.QueryRow(`
SELECT challenge_id, kind, status, poll_token_sha256, pair_code_sha256,
       user_id, device_id, device_name, platform, tg_user_id,
       created_ip, created_at, expires_at, consumed_at
FROM auth_challenges WHERE challenge_id = ?`, challengeID).Scan(
		&ch.ChallengeID, &ch.Kind, &ch.Status, &ch.PollTokenSHA256, &ch.PairCodeSHA256,
		&userID, &ch.DeviceID, &ch.DeviceName, &ch.Platform, &ch.TgUserID,
		&ch.CreatedIP, &ch.CreatedAt, &ch.ExpiresAt, &consumedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return AuthChallenge{}, false, nil
	}
	if err != nil {
		return AuthChallenge{}, false, fmt.Errorf("get challenge: %w", err)
	}
	ch.UserID = userID.String
	ch.ConsumedAt = consumedAt.String
	return ch, true, nil
}

// ApproveTelegramChallenge finds or creates a user for tgUserID and marks the
// pending telegram challenge as approved.
func (s *Store) ApproveTelegramChallenge(challengeID, tgUserID, displayName, username, now string) (AuthChallenge, error) {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return AuthChallenge{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var ch AuthChallenge
	var existingUser sql.NullString
	err = tx.QueryRow(`
SELECT challenge_id, kind, status, device_id, device_name, platform, created_ip, expires_at, user_id
FROM auth_challenges WHERE challenge_id = ?`, challengeID).Scan(
		&ch.ChallengeID, &ch.Kind, &ch.Status, &ch.DeviceID, &ch.DeviceName, &ch.Platform, &ch.CreatedIP, &ch.ExpiresAt, &existingUser,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrChallengeNotFound
		return AuthChallenge{}, err
	}
	if err != nil {
		return AuthChallenge{}, err
	}
	if ch.Kind != ChallengeKindTelegram || ch.Status != ChallengeStatusPending || ch.ExpiresAt <= now {
		err = ErrChallengeUnavailable
		return AuthChallenge{}, err
	}

	var userID string
	var disabled int
	err = tx.QueryRow(`
SELECT u.user_id, u.disabled
FROM auth_identities ai
JOIN users u ON u.user_id = ai.user_id
WHERE ai.provider = 'telegram' AND ai.subject = ?`, tgUserID).Scan(&userID, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		userID, err = randomID("usr_", 12)
		if err != nil {
			return AuthChallenge{}, err
		}
		identID, err := randomID("idn_", 12)
		if err != nil {
			return AuthChallenge{}, err
		}
		if displayName == "" {
			if username != "" {
				displayName = "@" + username
			} else {
				displayName = "tg:" + tgUserID
			}
		}
		if _, err = tx.Exec(
			`INSERT INTO users(user_id, display_name, created_at, disabled) VALUES (?, ?, ?, 0)`,
			userID, displayName, now,
		); err != nil {
			return AuthChallenge{}, fmt.Errorf("create user: %w", err)
		}
		if _, err = tx.Exec(
			`INSERT INTO auth_identities(identity_id, user_id, provider, subject, username, verified_at, created_at)
			 VALUES (?, ?, 'telegram', ?, ?, ?, ?)`,
			identID, userID, tgUserID, username, now, now,
		); err != nil {
			return AuthChallenge{}, fmt.Errorf("create identity: %w", err)
		}
	} else if err != nil {
		return AuthChallenge{}, fmt.Errorf("lookup telegram identity: %w", err)
	} else if disabled != 0 {
		err = ErrUserDisabled
		return AuthChallenge{}, err
	}

	res, err := tx.Exec(`
UPDATE auth_challenges
SET status = ?, user_id = ?, tg_user_id = ?
WHERE challenge_id = ? AND kind = ? AND status = ? AND expires_at > ?`,
		ChallengeStatusApproved, userID, tgUserID,
		challengeID, ChallengeKindTelegram, ChallengeStatusPending, now,
	)
	if err != nil {
		return AuthChallenge{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return AuthChallenge{}, err
	}
	if n == 0 {
		err = ErrChallengeUnavailable
		return AuthChallenge{}, err
	}

	if err = tx.Commit(); err != nil {
		return AuthChallenge{}, err
	}
	ch.Status = ChallengeStatusApproved
	ch.UserID = userID
	ch.TgUserID = tgUserID
	return ch, nil
}

// DenyChallenge marks a pending challenge as denied.
func (s *Store) DenyChallenge(challengeID, kind, now string) (bool, error) {
	res, err := s.db.Exec(`
UPDATE auth_challenges
SET status = ?
WHERE challenge_id = ? AND kind = ? AND status = ? AND expires_at > ?`,
		ChallengeStatusDenied, challengeID, kind, ChallengeStatusPending, now,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ApprovePairChallenge marks a pending pair challenge as approved for userID.
// If pairCodeHash is non-empty, it must match the stored pair_code_sha256.
func (s *Store) ApprovePairChallenge(challengeID, pairCodeHash, userID, now string) error {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var kind, status, storedCodeHash, expiresAt string
	err = tx.QueryRow(`
SELECT kind, status, pair_code_sha256, expires_at
FROM auth_challenges WHERE challenge_id = ?`, challengeID).Scan(&kind, &status, &storedCodeHash, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrChallengeNotFound
		return err
	}
	if err != nil {
		return err
	}
	if kind != ChallengeKindPair || status != ChallengeStatusPending || expiresAt <= now {
		err = ErrChallengeUnavailable
		return err
	}
	if storedCodeHash != "" {
		if pairCodeHash == "" || subtle.ConstantTimeCompare([]byte(storedCodeHash), []byte(pairCodeHash)) != 1 {
			err = ErrInvalidPairCode
			return err
		}
	}

	res, err := tx.Exec(`
UPDATE auth_challenges
SET status = ?, user_id = ?
WHERE challenge_id = ? AND kind = ? AND status = ? AND expires_at > ?`,
		ChallengeStatusApproved, userID,
		challengeID, ChallengeKindPair, ChallengeStatusPending, now,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		err = ErrChallengeUnavailable
		return err
	}
	return tx.Commit()
}

// ConsumeChallenge atomically checks poll_token_sha256 and transitions an
// approved challenge to consumed, registering the new device token in devices.
func (s *Store) ConsumeChallenge(challengeID, pollTokenHash, newTokenHash, now string) (ConsumeResult, error) {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return ConsumeResult{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var ch AuthChallenge
	var userID sql.NullString
	err = tx.QueryRow(`
SELECT challenge_id, kind, status, poll_token_sha256, user_id, device_id, device_name, platform, expires_at
FROM auth_challenges WHERE challenge_id = ?`, challengeID).Scan(
		&ch.ChallengeID, &ch.Kind, &ch.Status, &ch.PollTokenSHA256,
		&userID, &ch.DeviceID, &ch.DeviceName, &ch.Platform, &ch.ExpiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrChallengeNotFound
		return ConsumeResult{}, err
	}
	if err != nil {
		return ConsumeResult{}, err
	}
	ch.UserID = userID.String

	if subtle.ConstantTimeCompare([]byte(ch.PollTokenSHA256), []byte(pollTokenHash)) != 1 {
		err = ErrInvalidPollToken
		return ConsumeResult{}, err
	}

	switch ch.Status {
	case ChallengeStatusPending:
		if ch.ExpiresAt <= now {
			_, _ = tx.Exec(`UPDATE auth_challenges SET status = ? WHERE challenge_id = ?`, ChallengeStatusExpired, challengeID)
			if commitErr := tx.Commit(); commitErr != nil {
				return ConsumeResult{}, commitErr
			}
			return ConsumeResult{Status: ChallengeStatusExpired}, nil
		}
		_ = tx.Rollback()
		return ConsumeResult{Status: ChallengeStatusPending, ExpiresAt: ch.ExpiresAt}, nil
	case ChallengeStatusDenied:
		_ = tx.Rollback()
		return ConsumeResult{Status: ChallengeStatusDenied}, nil
	case ChallengeStatusExpired:
		_ = tx.Rollback()
		return ConsumeResult{Status: ChallengeStatusExpired}, nil
	case ChallengeStatusConsumed:
		err = ErrChallengeConsumed
		return ConsumeResult{}, err
	case ChallengeStatusApproved:
		if ch.ExpiresAt <= now {
			_, _ = tx.Exec(`UPDATE auth_challenges SET status = ? WHERE challenge_id = ?`, ChallengeStatusExpired, challengeID)
			if commitErr := tx.Commit(); commitErr != nil {
				return ConsumeResult{}, commitErr
			}
			return ConsumeResult{Status: ChallengeStatusExpired}, nil
		}
	default:
		err = ErrChallengeUnavailable
		return ConsumeResult{}, err
	}

	if ch.UserID == "" {
		err = ErrChallengeUnavailable
		return ConsumeResult{}, err
	}

	deviceID := ch.DeviceID
	if deviceID != "" {
		var existingOwner sql.NullString
		scanErr := tx.QueryRow(`SELECT user_id FROM devices WHERE device_id = ?`, deviceID).Scan(&existingOwner)
		if scanErr == nil && existingOwner.String != ch.UserID {
			// Avoid overwriting another user's device_id.
			deviceID = ""
		} else if scanErr != nil && !errors.Is(scanErr, sql.ErrNoRows) {
			err = scanErr
			return ConsumeResult{}, err
		}
	}
	if deviceID == "" {
		deviceID, err = randomID("dev_", 8)
		if err != nil {
			return ConsumeResult{}, err
		}
	}

	if _, err = tx.Exec(`
INSERT INTO devices(device_id, user_id, device_name, platform, created_by, token_sha256, created_at, revoked)
VALUES (?, ?, ?, ?, ?, ?, ?, 0)
ON CONFLICT(device_id) DO UPDATE SET
  user_id = excluded.user_id,
  device_name = excluded.device_name,
  platform = excluded.platform,
  created_by = excluded.created_by,
  token_sha256 = excluded.token_sha256,
  revoked = 0`,
		deviceID, ch.UserID, ch.DeviceName, ch.Platform, ch.Kind, newTokenHash, now,
	); err != nil {
		return ConsumeResult{}, fmt.Errorf("upsert device: %w", err)
	}

	res, err := tx.Exec(`
UPDATE auth_challenges
SET status = ?, consumed_at = ?
WHERE challenge_id = ? AND status = ?`,
		ChallengeStatusConsumed, now, challengeID, ChallengeStatusApproved,
	)
	if err != nil {
		return ConsumeResult{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return ConsumeResult{}, err
	}
	if n != 1 {
		err = ErrChallengeConsumed
		return ConsumeResult{}, err
	}

	if err = tx.Commit(); err != nil {
		return ConsumeResult{}, err
	}
	return ConsumeResult{
		Status:   ChallengeStatusApproved,
		DeviceID: deviceID,
		UserID:   ch.UserID,
	}, nil
}

// ListDevicesForUser returns devices belonging to userID.
func (s *Store) ListDevicesForUser(userID string) ([]Device, error) {
	rows, err := s.db.Query(`
SELECT device_id, COALESCE(user_id, 'usr_default'), COALESCE(device_name, ''), COALESCE(platform, ''), COALESCE(created_by, 'cli'), created_at, last_seen_at, revoked
FROM devices
WHERE user_id = ?
ORDER BY created_at DESC, device_id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Device{}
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

// RevokeDeviceForUser revokes deviceID only if it belongs to userID.
func (s *Store) RevokeDeviceForUser(deviceID, userID string) (bool, error) {
	res, err := s.db.Exec(`UPDATE devices SET revoked = 1 WHERE device_id = ? AND user_id = ?`, deviceID, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CleanupExpiredChallenges marks expired pending challenges and deletes challenges
// whose expires_at is at or before deleteBefore.
func (s *Store) CleanupExpiredChallenges(now, deleteBefore string) (int64, error) {
	if _, err := s.db.Exec(
		`UPDATE auth_challenges SET status = ? WHERE status = ? AND expires_at <= ?`,
		ChallengeStatusExpired, ChallengeStatusPending, now,
	); err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`DELETE FROM auth_challenges WHERE expires_at <= ?`, deleteBefore)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

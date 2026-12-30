package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// PendingCommand is a Connect command persisted for an offline/sleeping device.
type PendingCommand struct {
	CmdID          string
	UserID         string
	TargetDeviceID string
	FromDeviceID   string
	CommandJSON    string
	CreatedAt      string
	ExpiresAt      string
	DeliveredAt    *string
}

// GetDeviceForUser looks up a device belonging to userID.
func (s *Store) GetDeviceForUser(deviceID, userID string) (Device, bool, error) {
	var d Device
	var last sql.NullString
	var revoked int
	err := s.db.QueryRow(`
SELECT device_id, COALESCE(user_id, 'usr_default'), COALESCE(device_name, ''), COALESCE(platform, ''), COALESCE(created_by, 'cli'), token_sha256, created_at, last_seen_at, revoked
FROM devices
WHERE device_id = ? AND user_id = ?`, deviceID, userID).Scan(
		&d.DeviceID, &d.UserID, &d.DeviceName, &d.Platform, &d.CreatedBy, &d.TokenSHA256, &d.CreatedAt, &last, &revoked,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Device{}, false, nil
	}
	if err != nil {
		return Device{}, false, fmt.Errorf("get device for user: %w", err)
	}
	if last.Valid {
		v := last.String
		d.LastSeenAt = &v
	}
	d.Revoked = revoked != 0
	return d, true, nil
}

// UpsertDevicePushEndpoint registers or updates the UnifiedPush endpoint for deviceID.
func (s *Store) UpsertDevicePushEndpoint(deviceID, endpoint, now string) error {
	_, err := s.db.Exec(`
INSERT INTO device_push_endpoints(device_id, endpoint, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(device_id) DO UPDATE SET
  endpoint = excluded.endpoint,
  updated_at = excluded.updated_at`, deviceID, endpoint, now)
	if err != nil {
		return fmt.Errorf("upsert push endpoint: %w", err)
	}
	return nil
}

// DeleteDevicePushEndpoint removes the UnifiedPush endpoint for deviceID.
func (s *Store) DeleteDevicePushEndpoint(deviceID string) error {
	_, err := s.db.Exec(`DELETE FROM device_push_endpoints WHERE device_id = ?`, deviceID)
	if err != nil {
		return fmt.Errorf("delete push endpoint: %w", err)
	}
	return nil
}

// GetDevicePushEndpoint returns the registered UnifiedPush endpoint for deviceID.
func (s *Store) GetDevicePushEndpoint(deviceID string) (string, bool, error) {
	var ep string
	err := s.db.QueryRow(`SELECT endpoint FROM device_push_endpoints WHERE device_id = ?`, deviceID).Scan(&ep)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get push endpoint: %w", err)
	}
	return ep, true, nil
}

// ListDevicePushEndpointsForUser returns a map of device_id -> endpoint for userID.
func (s *Store) ListDevicePushEndpointsForUser(userID string) (map[string]string, error) {
	rows, err := s.db.Query(`
SELECT e.device_id, e.endpoint
FROM device_push_endpoints e
JOIN devices d ON d.device_id = e.device_id
WHERE d.user_id = ?`, userID)
	if err != nil {
		return nil, fmt.Errorf("list push endpoints: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var devID, ep string
		if err := rows.Scan(&devID, &ep); err != nil {
			return nil, err
		}
		out[devID] = ep
	}
	return out, rows.Err()
}

// InsertPendingCommand persists a command for a target device that has no active SSE stream.
func (s *Store) InsertPendingCommand(cmd PendingCommand) error {
	_, err := s.db.Exec(`
INSERT INTO connect_pending_commands(
  cmd_id, user_id, target_device_id, from_device_id, command_json, created_at, expires_at
) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		cmd.CmdID, cmd.UserID, cmd.TargetDeviceID, cmd.FromDeviceID, cmd.CommandJSON, cmd.CreatedAt, cmd.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("insert pending command: %w", err)
	}
	return nil
}

// ClaimPendingCommands atomically fetches all unexpired, undelivered commands for
// (userID, targetDeviceID) and marks delivered_at = now.
func (s *Store) ClaimPendingCommands(userID, targetDeviceID, now string) ([]PendingCommand, error) {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	rows, err := tx.Query(`
SELECT cmd_id, user_id, target_device_id, from_device_id, command_json, created_at, expires_at
FROM connect_pending_commands
WHERE user_id = ? AND target_device_id = ? AND delivered_at IS NULL AND expires_at > ?
ORDER BY created_at ASC, cmd_id ASC`, userID, targetDeviceID, now)
	if err != nil {
		return nil, fmt.Errorf("query pending commands: %w", err)
	}
	var out []PendingCommand
	for rows.Next() {
		var c PendingCommand
		if err = rows.Scan(&c.CmdID, &c.UserID, &c.TargetDeviceID, &c.FromDeviceID, &c.CommandJSON, &c.CreatedAt, &c.ExpiresAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}

	if len(out) > 0 {
		stmt, prepErr := tx.Prepare(`UPDATE connect_pending_commands SET delivered_at = ? WHERE cmd_id = ? AND delivered_at IS NULL`)
		if prepErr != nil {
			err = prepErr
			return nil, err
		}
		defer stmt.Close()
		for i := range out {
			if _, err = stmt.Exec(now, out[i].CmdID); err != nil {
				return nil, fmt.Errorf("mark pending command delivered: %w", err)
			}
			v := now
			out[i].DeliveredAt = &v
		}
	}

	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []PendingCommand{}
	}
	return out, nil
}

// CleanupExpiredCommands deletes pending commands whose expires_at <= deleteBefore.
func (s *Store) CleanupExpiredCommands(deleteBefore string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM connect_pending_commands WHERE expires_at <= ?`, deleteBefore)
	if err != nil {
		return 0, fmt.Errorf("cleanup expired commands: %w", err)
	}
	return res.RowsAffected()
}

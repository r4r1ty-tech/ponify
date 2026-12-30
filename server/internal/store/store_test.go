package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
)

func openTest(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manifest.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, path
}

func TestDevicesTokens(t *testing.T) {
	st, path := openTest(t)
	hash1 := protocol.HashToken("token-one")
	if err := st.UpsertDeviceToken("laptop", hash1, "2026-12-29T12:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	d, ok, err := st.LookupDeviceByTokenHash(hash1)
	if err != nil || !ok || d.DeviceID != "laptop" || d.Revoked {
		t.Fatalf("lookup failed: %+v ok=%v err=%v", d, ok, err)
	}
	if _, ok, err := st.LookupDeviceByTokenHash(protocol.HashToken("unknown")); err != nil || ok {
		t.Fatalf("expected not found, got ok=%v err=%v", ok, err)
	}
	// Rotate token.
	hash2 := protocol.HashToken("token-two")
	if err := st.UpsertDeviceToken("laptop", hash2, "2026-12-29T12:01:00.000Z"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.LookupDeviceByTokenHash(hash1); ok {
		t.Fatal("old token should stop working")
	}
	if err := st.TouchDevice("laptop", "2026-12-29T12:02:00.000Z"); err != nil {
		t.Fatal(err)
	}
	d, ok, err = st.LookupDeviceByTokenHash(hash2)
	if err != nil || !ok || d.LastSeenAt == nil || *d.LastSeenAt != "2026-12-29T12:02:00.000Z" {
		t.Fatalf("last_seen not updated: %+v err=%v", d, err)
	}
	if found, err := st.RevokeDevice("laptop"); err != nil || !found {
		t.Fatalf("revoke failed: %v", err)
	}
	d, ok, err = st.LookupDeviceByTokenHash(hash2)
	if err != nil || !ok || !d.Revoked {
		t.Fatalf("expected revoked: %+v err=%v", d, err)
	}
	// Persistence across reopen.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if d, ok, _ := st2.LookupDeviceByTokenHash(hash2); !ok || !d.Revoked {
		t.Fatal("device lost after reopen")
	}
}

func TestInsertOpsIdempotentAndPagination(t *testing.T) {
	st, _ := openTest(t)
	ins := []protocol.OpInsert{
		{OpID: "op-1", DeviceID: "laptop", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z", Payload: `{"add":{"title":"A"}}`},
		{OpID: "op-2", DeviceID: "laptop", TrackID: "trk_A", TS: "2026-12-29T12:00:01.000Z", Payload: `{"update":{"title":"B"}}`},
		{OpID: "op-3", DeviceID: "phone", TrackID: "trk_B", TS: "2026-12-29T12:00:02.000Z", Payload: `{"add":{"title":"C"}}`},
	}
	acc, dup, maxSeq, err := st.InsertOps(ins, "2026-12-29T12:00:03.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(acc) != 3 || len(dup) != 0 || maxSeq != 3 {
		t.Fatalf("unexpected insert result acc=%v dup=%v max=%d", acc, dup, maxSeq)
	}
	acc, dup, maxSeq, err = st.InsertOps(ins, "2026-12-29T12:00:04.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(acc) != 0 || len(dup) != 3 || maxSeq != 3 {
		t.Fatalf("reinsert should be duplicate: acc=%v dup=%v max=%d", acc, dup, maxSeq)
	}
	// Partial duplicate.
	more := []protocol.OpInsert{
		ins[0],
		{OpID: "op-4", DeviceID: "laptop", TrackID: "trk_B", TS: "2026-12-29T12:00:05.000Z", Payload: `{"update":{"title":"D"}}`},
	}
	acc, dup, maxSeq, err = st.InsertOps(more, "2026-12-29T12:00:06.000Z")
	if err != nil || len(acc) != 1 || acc[0] != "op-4" || len(dup) != 1 || maxSeq != 4 {
		t.Fatalf("partial insert wrong: acc=%v dup=%v max=%d err=%v", acc, dup, maxSeq, err)
	}
	ops, hasMore, next, err := st.ListOpsSince(0, 2)
	if err != nil || len(ops) != 2 || !hasMore || next != 2 || ops[0].Seq != 1 {
		t.Fatalf("page1 wrong: len=%d hasMore=%v next=%d err=%v", len(ops), hasMore, next, err)
	}
	ops, hasMore, next, err = st.ListOpsSince(next, 2)
	if err != nil || len(ops) != 2 || hasMore || next != 4 || ops[0].Seq != 3 {
		t.Fatalf("page2 wrong: len=%d hasMore=%v next=%d err=%v", len(ops), hasMore, next, err)
	}
	ops, hasMore, next, err = st.ListOpsSince(4, 2)
	if err != nil || len(ops) != 0 || hasMore || next != 4 {
		t.Fatalf("empty page wrong: len=%d hasMore=%v next=%d err=%v", len(ops), hasMore, next, err)
	}
	all, seq, err := st.AllOpsWithSeq()
	if err != nil || len(all) != 4 || seq != 4 {
		t.Fatalf("all ops wrong: len=%d seq=%d err=%v", len(all), seq, err)
	}
	ts, err := st.MaxTSByDevice("phone")
	if err != nil || ts != "2026-12-29T12:00:02.000Z" {
		t.Fatalf("MaxTSByDevice wrong: %q err=%v", ts, err)
	}
}

func TestBackup(t *testing.T) {
	st, _ := openTest(t)
	if _, _, _, err := st.InsertOps([]protocol.OpInsert{{OpID: "op-1", DeviceID: "laptop", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z", Payload: `{"add":{"title":"A"}}`}}, "2026-12-29T12:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "backup.db")
	if err := st.BackupTo(dst); err != nil {
		t.Fatalf("backup: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %o, want 600", info.Mode().Perm())
	}
	backup, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	seq, err := backup.MaxSeq()
	if err != nil || seq != 1 {
		t.Fatalf("backup seq=%d err=%v", seq, err)
	}
	if err := st.BackupTo(dst); err == nil {
		t.Fatal("backup over existing file should fail")
	}
	// No temp files left behind.
	entries, err := os.ReadDir(filepath.Dir(dst))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("leftover temp backup: %s", e.Name())
		}
	}
}

func TestDatabasePermissionsAndSpecialPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "man?ifest#100%.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open special path: %v", err)
	}
	defer st.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("db mode = %o, want 600", info.Mode().Perm())
	}
	if _, _, _, err := st.InsertOps([]protocol.OpInsert{{OpID: "op-1", DeviceID: "laptop", TrackID: "trk_A", TS: "2026-12-29T12:00:00.000Z", Payload: `{"add":{"title":"A"}}`}}, "2026-12-29T12:00:00.000Z"); err != nil {
		t.Fatalf("insert on special path: %v", err)
	}
	if seq, err := st.MaxSeq(); err != nil || seq != 1 {
		t.Fatalf("max seq = %d err=%v", seq, err)
	}
	// Tightening permissions on open.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	st2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("db mode after reopen = %o, want 600", info.Mode().Perm())
	}
	if err := st.BackupTo(filepath.Join(dir, "back ?#%.db")); err != nil {
		t.Fatalf("backup to special path: %v", err)
	}
}

func TestBootstrapDeviceTokenDoesNotReactivate(t *testing.T) {
	st, _ := openTest(t)
	hash1 := protocol.HashToken("bootstrap-token-1")
	created, err := st.BootstrapDeviceToken("laptop", hash1, "2026-12-29T12:00:00.000Z")
	if err != nil || !created {
		t.Fatalf("first bootstrap: created=%v err=%v", created, err)
	}
	if _, err := st.RevokeDevice("laptop"); err != nil {
		t.Fatal(err)
	}
	hash2 := protocol.HashToken("bootstrap-token-2")
	created, err = st.BootstrapDeviceToken("laptop", hash2, "2026-12-29T12:01:00.000Z")
	if err != nil || created {
		t.Fatalf("second bootstrap should be no-op: created=%v err=%v", created, err)
	}
	d, ok, err := st.LookupDeviceByTokenHash(hash1)
	if err != nil || !ok || !d.Revoked {
		t.Fatalf("existing revoked token must remain: %+v ok=%v err=%v", d, ok, err)
	}
	if _, ok, _ := st.LookupDeviceByTokenHash(hash2); ok {
		t.Fatal("bootstrap must not rotate token of existing device")
	}
}

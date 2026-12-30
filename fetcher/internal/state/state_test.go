package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

func TestOpenSaveLoadAndCounts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	now := time.Now().UTC()
	if err := st.Set("trk_A", &Record{ISRC: "A", Status: model.StatusDone, ImportedPath: "a.flac", SHA256: "abc", UpdatedAt: now}); err != nil {
		t.Fatalf("Set A: %v", err)
	}
	if err := st.Set("trk_B", &Record{ISRC: "B", Status: model.StatusPending, Attempts: 2}); err != nil {
		t.Fatalf("Set B: %v", err)
	}
	if err := st.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	// Временных файлов не осталось.
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if len(e.Name()) > 0 && e.Name()[0] == '.' {
			t.Fatalf("остался временный файл %s", e.Name())
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Повторное открытие читает данные.
	st2, err := Open(path)
	if err != nil {
		t.Fatalf("Open2: %v", err)
	}
	defer st2.Close()
	rec := st2.Get("trk_A")
	if rec == nil || rec.Status != model.StatusDone || rec.SHA256 != "abc" || rec.ImportedPath != "a.flac" {
		t.Fatalf("rec=%+v", rec)
	}
	if got := st2.Get("trk_B"); got == nil || got.Attempts != 2 {
		t.Fatalf("rec B=%+v", got)
	}
	counts := StatusCounts(&File{Tracks: st2.SnapshotPtrs()})
	if counts[model.StatusDone] != 1 || counts[model.StatusPending] != 1 {
		t.Fatalf("counts=%v", counts)
	}
}

// SnapshotPtrs — тестовый адаптер для StatusCounts.
func (s *Store) SnapshotPtrs() map[string]*Record {
	out := map[string]*Record{}
	for k, v := range s.Snapshot() {
		cp := v
		out[k] = &cp
	}
	return out
}

func TestLockConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st2, err := Open(path); err == nil {
		st2.Close()
		t.Fatal("ожидалась ошибка блокировки вторым процессом/открытием")
	}
	// Load без блокировки работает.
	if _, err := Load(path); err != nil {
		t.Fatalf("Load: %v", err)
	}
	st.Close()
	st3, err := Open(path)
	if err != nil {
		t.Fatalf("Open после Close: %v", err)
	}
	st3.Close()
}

func TestCorruptStateError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("ожидалась ошибка разбора битого state")
	}
}

func TestLoadMissingIsEmpty(t *testing.T) {
	f, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Tracks) != 0 || f.Version != 1 {
		t.Fatalf("f=%+v", f)
	}
}

func TestOpenReadOnlyDoesNotCreateAnything(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "state.json")
	st, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	if rec := st.Get("x"); rec != nil {
		t.Fatalf("rec=%+v", rec)
	}
	if err := st.Set("x", &Record{Status: model.StatusPending}); err == nil {
		t.Fatal("Set на read-only store должен возвращать ошибку")
	}
	if err := st.Save(); err == nil {
		t.Fatal("Save на read-only store должен возвращать ошибку")
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "nested")); !os.IsNotExist(err) {
		t.Fatalf("OpenReadOnly не должен создавать каталог: %v", err)
	}
	if _, err := os.Stat(path + ".lock"); !os.IsNotExist(err) {
		t.Fatalf("OpenReadOnly не должен создавать .lock: %v", err)
	}
}

func TestOpenReadOnlyReadsExistingAndCannotModify(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Set("trk_A", &Record{Status: model.StatusPending}); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	st.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if rec := ro.Get("trk_A"); rec == nil || rec.Status != model.StatusPending {
		t.Fatalf("read-only должен читать существующие записи: %+v", rec)
	}
	if err := ro.Set("trk_A", &Record{Status: model.StatusDone}); err == nil {
		t.Fatal("Set должен вернуть ошибку")
	}
	if err := ro.Save(); err == nil {
		t.Fatal("Save должен вернуть ошибку")
	}
	if rec := ro.Get("trk_A"); rec.Status != model.StatusPending {
		t.Fatalf("read-only запись изменилась: %+v", rec)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("read-only Save изменил файл на диске")
	}
}

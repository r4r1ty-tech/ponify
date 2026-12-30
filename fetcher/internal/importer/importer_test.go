package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

func writeTemp(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestImportRename(t *testing.T) {
	lib := t.TempDir()
	incoming := t.TempDir()
	content := "audio-bytes"
	src := writeTemp(t, incoming, "track.flac", content)
	imp := New(lib, nil)
	dest, err := imp.Import(context.Background(), src, "Artist/Album/01 - Track.flac", model.MediaInfo{SizeBytes: int64(len(content)), SHA256: sum(content)})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	want := filepath.Join(lib, "Artist", "Album", "01 - Track.flac")
	if dest != want {
		t.Fatalf("dest=%q want=%q", dest, want)
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != content {
		t.Fatalf("содержимое: %q %v", data, err)
	}
	if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("исходник не удалён: %v", err)
	}
}

func TestImportOverwrite(t *testing.T) {
	lib := t.TempDir()
	incoming := t.TempDir()
	dest := filepath.Join(lib, "A", "b.flac")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := writeTemp(t, incoming, "new.flac", "new-content")
	if _, err := New(lib, nil).Import(context.Background(), src, "A/b.flac", model.MediaInfo{SizeBytes: int64(len("new-content"))}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	data, _ := os.ReadFile(dest)
	if string(data) != "new-content" {
		t.Fatalf("перезапись не удалась: %q", data)
	}
}

func TestImportCrossDeviceFallback(t *testing.T) {
	lib := t.TempDir()
	incoming := t.TempDir()
	content := "cross-device-audio"
	src := writeTemp(t, incoming, "track.flac", content)
	orig := renameFile
	defer func() { renameFile = orig }()
	calls := 0
	renameFile = func(oldpath, newpath string) error {
		calls++
		if calls == 1 {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EXDEV}
		}
		return os.Rename(oldpath, newpath)
	}
	dest, err := New(lib, nil).Import(context.Background(), src, "X/y.flac", model.MediaInfo{SizeBytes: int64(len(content))})
	if err != nil {
		t.Fatalf("Import fallback: %v", err)
	}
	if calls != 1 {
		t.Fatalf("ожидался 1 вызов rename (EXDEV), было %d", calls)
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != content {
		t.Fatalf("содержимое после копии: %q %v", data, err)
	}
	if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("исходник не удалён после копии: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(dest))
	for _, e := range entries {
		if e.Name()[0] == '.' {
			t.Fatalf("остался временный файл %s", e.Name())
		}
	}
}

func TestImportRejectsTraversal(t *testing.T) {
	lib := t.TempDir()
	src := writeTemp(t, t.TempDir(), "x.flac", "data")
	imp := New(lib, nil)
	for _, rel := range []string{"../evil.flac", "/etc/passwd", "a/../../evil.flac", "a\\b.flac", ""} {
		if _, err := imp.Import(context.Background(), src, rel, model.MediaInfo{}); err == nil {
			t.Errorf("Import(%q) ожидалась ошибка", rel)
		}
	}
}

func TestImportSizeMismatch(t *testing.T) {
	lib := t.TempDir()
	src := writeTemp(t, t.TempDir(), "x.flac", "1234")
	if _, err := New(lib, nil).Import(context.Background(), src, "A/x.flac", model.MediaInfo{SizeBytes: 999}); err == nil {
		t.Fatal("ожидалась ошибка несовпадения размера после импорта")
	}
}

func TestResolveTargetRejectsSymlinks(t *testing.T) {
	lib := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(lib, "linkdir")); err != nil {
		t.Fatal(err)
	}
	imp := New(lib, nil)
	if _, _, err := imp.ResolveTarget("linkdir/evil.flac"); err == nil {
		t.Fatal("ожидалась ошибка symlink-компонента каталога")
	}
	src := writeTemp(t, t.TempDir(), "x.flac", "data")
	if _, err := imp.Import(context.Background(), src, "linkdir/evil.flac", model.MediaInfo{}); err == nil {
		t.Fatal("Import через symlink-каталог должен быть отклонён")
	}
	if _, err := os.Stat(filepath.Join(outside, "evil.flac")); !os.IsNotExist(err) {
		t.Fatalf("файл записан за пределы библиотеки: %v", err)
	}
	// Symlink-файл внутри библиотеки.
	outFile := writeTemp(t, outside, "target.flac", "secret")
	if err := os.Symlink(outFile, filepath.Join(lib, "symlinked.flac")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := imp.ResolveTarget("symlinked.flac"); err == nil {
		t.Fatal("ожидалась ошибка symlink-файла")
	}
}

func TestImportCleansStaleTempFiles(t *testing.T) {
	lib := t.TempDir()
	dir := filepath.Join(lib, "A")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldTmp := filepath.Join(dir, ".import-old.tmp")
	freshTmp := filepath.Join(dir, ".import-fresh.tmp")
	other := filepath.Join(dir, "note.txt")
	for _, p := range []string{oldTmp, freshTmp, other} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(oldTmp, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	src := writeTemp(t, t.TempDir(), "new.flac", "data")
	if _, err := New(lib, nil).Import(context.Background(), src, "A/new.flac", model.MediaInfo{}); err != nil {
		t.Fatalf("Import: %v", err)
	}
	if _, err := os.Stat(oldTmp); !os.IsNotExist(err) {
		t.Fatalf("старый .import-*.tmp не удалён: %v", err)
	}
	if _, err := os.Stat(freshTmp); err != nil {
		t.Fatalf("свежий временный файл не должен удаляться: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("посторонний файл не должен удаляться: %v", err)
	}
}

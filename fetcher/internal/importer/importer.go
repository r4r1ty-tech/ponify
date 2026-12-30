// Package importer атомарно переносит проверенный файл из incoming в библиотеку.
package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/manifest"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

// renameFile вынесен для тестирования fallback при EXDEV.
var renameFile = os.Rename

// Importer выполняет перенос файлов в корень библиотеки.
type Importer struct {
	Library string
	Log     *slog.Logger
}

// New создаёт импортёр для указанной библиотеки.
func New(library string, log *slog.Logger) *Importer {
	return &Importer{Library: library, Log: log}
}

// ResolveTarget проверяет relPath и возвращает абсолютный путь назначения внутри библиотеки.
// Существующие компоненты пути внутри библиотеки не должны быть символическими ссылками.
func (i *Importer) ResolveTarget(relPath string) (string, string, error) {
	rel, err := manifest.SafeRelPath(relPath)
	if err != nil {
		return "", "", err
	}
	libAbs, err := filepath.Abs(i.Library)
	if err != nil {
		return "", "", fmt.Errorf("library abs: %w", err)
	}
	dest := filepath.Join(libAbs, filepath.FromSlash(rel))
	r, err := filepath.Rel(libAbs, dest)
	if err != nil || r == ".." || filepath.IsAbs(r) || len(r) >= 3 && r[:3] == ".."+string(filepath.Separator) {
		return "", "", errors.New("путь выходит за пределы библиотеки")
	}
	parts := strings.Split(rel, "/")
	cur := libAbs
	for idx, seg := range parts {
		cur = filepath.Join(cur, seg)
		fi, lerr := os.Lstat(cur)
		if errors.Is(lerr, os.ErrNotExist) {
			break
		}
		if lerr != nil {
			return "", "", fmt.Errorf("lstat %s: %w", cur, lerr)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", "", fmt.Errorf("путь содержит символическую ссылку: %s", rel)
		}
		if idx < len(parts)-1 && !fi.IsDir() {
			return "", "", fmt.Errorf("компонент пути не является каталогом: %s", rel)
		}
	}
	return dest, rel, nil
}

const staleTempAge = time.Hour

// cleanupStaleTemps удаляет оставшиеся после падения временные файлы импорта старше staleTempAge.
func cleanupStaleTemps(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, ".import-") || !strings.HasSuffix(name, ".tmp") {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if now.Sub(info.ModTime()) > staleTempAge {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// Import атомарно переносит srcPath в library/relPath.
// В пределах одной ФС используется rename; при EXDEV — копия во временный файл рядом с целью + rename.
func (i *Importer) Import(ctx context.Context, srcPath, relPath string, media model.MediaInfo) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dest, rel, err := i.ResolveTarget(relPath)
	if err != nil {
		return "", err
	}
	srcAbs, err := filepath.Abs(srcPath)
	if err != nil {
		return "", fmt.Errorf("абсолютный путь источника: %w", err)
	}
	if srcAbs == dest {
		return dest, nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", filepath.Dir(dest), err)
	}
	cleanupStaleTemps(filepath.Dir(dest), time.Now())
	if err := renameFile(srcAbs, dest); err != nil {
		if !isCrossDevice(err) {
			return "", fmt.Errorf("перенос %s -> %s: %w", srcAbs, dest, err)
		}
		if i.Log != nil {
			i.Log.Info("импорт: другая ФС, копируем атомарно", "isrc_rel", rel)
		}
		if err := copyAtomic(ctx, srcAbs, dest); err != nil {
			return "", err
		}
		if err := os.Remove(srcAbs); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("удаление исходника %s: %w", srcAbs, err)
		}
	}
	if media.SizeBytes > 0 {
		st, err := os.Stat(dest)
		if err != nil {
			return "", fmt.Errorf("stat после импорта: %w", err)
		}
		if st.Size() != media.SizeBytes {
			return "", fmt.Errorf("размер после импорта %d != проверенного %d", st.Size(), media.SizeBytes)
		}
	}
	return dest, nil
}

func isCrossDevice(err error) bool {
	return errors.Is(err, syscall.EXDEV)
}

func copyAtomic(ctx context.Context, src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("открытие исходника %s: %w", src, err)
	}
	defer in.Close()
	dir := filepath.Dir(dest)
	tmp, err := os.CreateTemp(dir, ".import-*.tmp")
	if err != nil {
		return fmt.Errorf("создание временного файла импорта: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			cleanup()
			return err
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				cleanup()
				return fmt.Errorf("запись временного файла импорта: %w", werr)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			cleanup()
			return fmt.Errorf("чтение исходника: %w", rerr)
		}
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("fsync временного файла импорта: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("rename импорта: %w", err)
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

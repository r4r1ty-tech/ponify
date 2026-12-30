// Package state хранит очередь и результаты загрузки в атомарно записываемом JSON-файле под flock.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

// Record — состояние одного трека.
type Record struct {
	ISRC         string    `json:"isrc,omitempty"`
	Status       string    `json:"status"`
	RecipeIndex  int       `json:"recipe_index"`
	Attempts     int       `json:"attempts"`
	Cycles       int       `json:"cycles,omitempty"`
	NextRetryAt  time.Time `json:"next_retry_at,omitempty"`
	LastError    string    `json:"last_error,omitempty"`
	TorrentHash  string    `json:"torrent_hash,omitempty"`
	CleanupHash  string    `json:"cleanup_hash,omitempty"`
	ImportedPath string    `json:"imported_path,omitempty"`
	SourceType   string    `json:"source_type,omitempty"`
	SHA256       string    `json:"sha256,omitempty"`
	// ManifestSHA256/ManifestSizeBytes — sha256 и размер исходного файла до записи тегов/обложки
	// (сверяются с манифестом, чтобы протегированный файл не перекачивался заново).
	ManifestSHA256    string     `json:"manifest_sha256,omitempty"`
	ManifestSizeBytes int64      `json:"manifest_size_bytes,omitempty"`
	SizeBytes         int64      `json:"size_bytes,omitempty"`
	MtimeUnixNano     int64      `json:"mtime_unix_nano,omitempty"`
	Codec             string     `json:"codec,omitempty"`
	Format            string     `json:"format,omitempty"`
	SampleRate        int        `json:"sample_rate,omitempty"`
	Channels          int        `json:"channels,omitempty"`
	Bits              int        `json:"bits,omitempty"`
	DurationMS        int64      `json:"duration_ms,omitempty"`
	Lossy             bool       `json:"lossy,omitempty"`
	UpdatedAt         time.Time  `json:"updated_at,omitempty"`
	DoneAt            *time.Time `json:"done_at,omitempty"`
}

// File — содержимое state-файла.
type File struct {
	Version   int                `json:"version"`
	UpdatedAt time.Time          `json:"updated_at"`
	Tracks    map[string]*Record `json:"tracks"`
}

// Store — открытое хранилище с эксклюзивной блокировкой.
type Store struct {
	path     string
	lockPath string
	lockFile *os.File
	readOnly bool
	mu       sync.Mutex
	data     *File
}

// Open открывает state-файл, создаёт каталог и берёт неблокирующий flock.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("путь к state-файлу не задан")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("создание каталога state %s: %w", dir, err)
	}
	lockPath := path + ".lock"
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("открытие lock-файла %s: %w", lockPath, err)
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lf.Close()
		return nil, fmt.Errorf("state уже занят другим процессом (%s): %w", lockPath, err)
	}
	f, err := loadFile(path)
	if err != nil {
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		_ = lf.Close()
		return nil, err
	}
	return &Store{path: path, lockPath: lockPath, lockFile: lf, data: f}, nil
}

// Load читает state-файл без блокировки (для команды status).
func Load(path string) (*File, error) {
	return loadFile(path)
}

// OpenReadOnly открывает state для чтения без создания каталогов/файлов и без flock (для --dry-run и status).
func OpenReadOnly(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("путь к state-файлу не задан")
	}
	f, err := loadFile(path)
	if err != nil {
		return nil, err
	}
	return &Store{path: path, readOnly: true, data: f}, nil
}

func loadFile(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &File{Version: 1, Tracks: map[string]*Record{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("чтение state %s: %w", path, err)
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("разбор state %s: %w", path, err)
	}
	if f.Tracks == nil {
		f.Tracks = map[string]*Record{}
	}
	if f.Version == 0 {
		f.Version = 1
	}
	return &f, nil
}

// Close снимает блокировку и закрывает файл.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lockFile == nil {
		return nil
	}
	_ = syscall.Flock(int(s.lockFile.Fd()), syscall.LOCK_UN)
	err := s.lockFile.Close()
	s.lockFile = nil
	return err
}

// LockPath возвращает путь lock-файла.
func (s *Store) LockPath() string { return s.lockPath }

// Path возвращает путь state-файла.
func (s *Store) Path() string { return s.path }

// Get возвращает копию записи трека или nil.
func (s *Store) Get(id string) *Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.data.Tracks[id]
	if !ok || rec == nil {
		return nil
	}
	cp := *rec
	return &cp
}

// Set сохраняет копию записи трека в памяти; для read-only store возвращает ошибку.
func (s *Store) Set(id string, rec *Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readOnly {
		return errors.New("state открыт только для чтения")
	}
	if rec == nil {
		delete(s.data.Tracks, id)
		return nil
	}
	cp := *rec
	s.data.Tracks[id] = &cp
	return nil
}

// Snapshot возвращает копию всех записей.
func (s *Store) Snapshot() map[string]Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Record, len(s.data.Tracks))
	for k, v := range s.data.Tracks {
		if v != nil {
			out[k] = *v
		}
	}
	return out
}

// Save атомарно записывает state-файл (tmp + fsync + rename).
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readOnly {
		return errors.New("state открыт только для чтения")
	}
	s.data.Version = 1
	s.data.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("сериализация state: %w", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("создание временного state: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("chmod state: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("запись state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("fsync state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("закрытие state: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("rename state: %w", err)
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// StatusCounts считает записи по статусам.
func StatusCounts(f *File) map[string]int {
	out := map[string]int{
		model.StatusPending:     0,
		model.StatusSearching:   0,
		model.StatusDownloading: 0,
		model.StatusVerifying:   0,
		model.StatusImporting:   0,
		model.StatusDone:        0,
		model.StatusNeedsManual: 0,
		model.StatusFailed:      0,
	}
	if f == nil {
		return out
	}
	for _, r := range f.Tracks {
		if r == nil {
			continue
		}
		st := r.Status
		if st == "" {
			st = model.StatusPending
		}
		out[st]++
	}
	return out
}

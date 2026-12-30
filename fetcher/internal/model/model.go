// Package model содержит общие типы манифеста, рецептов источников и статусов очереди.
package model

import (
	"errors"
	"fmt"
	"strings"
)

// Status — строковый статус очереди.
type Status = string

// Статусы очереди загрузки трека.
const (
	StatusPending     = "pending"
	StatusSearching   = "searching"
	StatusDownloading = "downloading"
	StatusVerifying   = "verifying"
	StatusImporting   = "importing"
	StatusDone        = "done"
	StatusNeedsManual = "needs_manual"
	StatusFailed      = "failed"
)

// IsStatus сообщает, является ли строка допустимым статусом очереди.
func IsStatus(s string) bool {
	switch s {
	case StatusPending, StatusSearching, StatusDownloading, StatusVerifying,
		StatusImporting, StatusDone, StatusNeedsManual, StatusFailed:
		return true
	default:
		return false
	}
}

// Recipe — рецепт получения аудиофайла из источника.
type Recipe struct {
	Type       string   `json:"type"`
	InfoHash   string   `json:"infohash,omitempty"`
	Magnet     string   `json:"magnet,omitempty"`
	URL        string   `json:"url,omitempty"`
	Files      []string `json:"files,omitempty"`
	Quality    string   `json:"quality,omitempty"`
	VideoID    string   `json:"video_id,omitempty"`
	Query      string   `json:"query,omitempty"`
	Peer       string   `json:"peer,omitempty"`
	RemotePath string   `json:"remote_path,omitempty"`
}

// Normalize приводит тип рецепта к нижнему регистру и нормализует infohash.
func (r Recipe) Normalize() Recipe {
	r.Type = strings.ToLower(strings.TrimSpace(r.Type))
	r.InfoHash = strings.ToLower(strings.TrimSpace(r.InfoHash))
	return r
}

// Track — запись манифеста Ponify.
type Track struct {
	ID           string   `json:"id"`
	ISRC         string   `json:"isrc"`
	Title        string   `json:"title"`
	Artists      []string `json:"artists"`
	Album        string   `json:"album"`
	AlbumArtist  string   `json:"album_artist"`
	ReleaseDate  string   `json:"release_date"`
	DurationMS   int64    `json:"duration_ms"`
	TrackNo      int      `json:"track_no"`
	DiscNo       int      `json:"disc_no"`
	RecordLabel  string   `json:"label"`
	ArtworkURL   string   `json:"artwork_url"`
	Lyrics       string   `json:"lyrics"`
	SyncedLyrics string   `json:"synced_lyrics"`
	Path         string   `json:"path"`
	Format       string   `json:"format"`
	SizeBytes    int64    `json:"size_bytes"`
	SHA256       string   `json:"sha256"`
	Source       *Recipe  `json:"source"`
	AltSources   []Recipe `json:"alt_sources"`
	Deleted      bool     `json:"deleted"`
	UpdatedAt    string   `json:"updated_at"`
}

// Normalize нормализует трек и его рецепты.
func (t Track) Normalize() Track {
	t.ISRC = strings.ToUpper(strings.TrimSpace(t.ISRC))
	t.AlbumArtist = strings.TrimSpace(t.AlbumArtist)
	t.ReleaseDate = strings.TrimSpace(t.ReleaseDate)
	t.RecordLabel = strings.TrimSpace(t.RecordLabel)
	t.ArtworkURL = strings.TrimSpace(t.ArtworkURL)
	if t.ID == "" {
		if t.ISRC != "" {
			t.ID = "trk_" + t.ISRC
		}
	}
	if t.Source != nil {
		r := t.Source.Normalize()
		t.Source = &r
	}
	if len(t.AltSources) > 0 {
		alts := make([]Recipe, len(t.AltSources))
		for i, r := range t.AltSources {
			alts[i] = r.Normalize()
		}
		t.AltSources = alts
	}
	return t
}

// Recipes возвращает упорядоченный список рецептов: source, затем alt_sources.
func (t Track) Recipes() []Recipe {
	out := make([]Recipe, 0, 1+len(t.AltSources))
	if t.Source != nil && strings.TrimSpace(t.Source.Type) != "" {
		out = append(out, t.Source.Normalize())
	}
	for _, r := range t.AltSources {
		if strings.TrimSpace(r.Type) != "" {
			out = append(out, r.Normalize())
		}
	}
	return out
}

// Label — человекочитаемый идентификатор трека для логов.
func (t Track) Label() string {
	if t.ISRC != "" {
		return t.ISRC
	}
	if t.ID != "" {
		return t.ID
	}
	return "unknown"
}

// ArtistLine возвращает артистов через запятую.
func (t Track) ArtistLine() string {
	if len(t.Artists) == 0 {
		if t.AlbumArtist != "" {
			return t.AlbumArtist
		}
		return ""
	}
	return strings.Join(t.Artists, ", ")
}

// MediaInfo — результат проверки аудиофайла.
type MediaInfo struct {
	Codec      string `json:"codec"`
	Format     string `json:"format"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
	Bits       int    `json:"bits"`
	DurationMS int64  `json:"duration_ms"`
	Lossy      bool   `json:"lossy"`
	SHA256     string `json:"sha256"`
	SizeBytes  int64  `json:"size_bytes"`
}

// FetchResult — результат работы исполнителя рецепта.
type FetchResult struct {
	Path       string
	SourceType string
}

// ManualError означает, что трек требует ручного разбора (например, slskd не настроен).
type ManualError struct {
	Reason string
}

func (e *ManualError) Error() string {
	if e.Reason == "" {
		return "требуется ручной разбор"
	}
	return e.Reason
}

// ErrManual — базовый маркер ручного разбора.
var ErrManual = errors.New("manual")

// IsManual сообщает, является ли ошибка признаком ручного разбора.
func IsManual(err error) bool {
	if err == nil {
		return false
	}
	var me *ManualError
	return errors.As(err, &me) || errors.Is(err, ErrManual)
}

// Manual создаёт ошибку ручного разбора с форматированным сообщением.
func Manual(format string, args ...any) error {
	return &ManualError{Reason: fmt.Sprintf(format, args...)}
}

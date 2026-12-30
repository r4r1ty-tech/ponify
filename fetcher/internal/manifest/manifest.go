// Package manifest загружает снимок манифеста Ponify (JSONL-файл или HTTP /v1/snapshot).
package manifest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/sanitize"
)

const maxSnapshotSize = 128 << 20

// LoadFile читает манифест из файла (JSONL или JSON-снимок).
func LoadFile(path string) ([]model.Track, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("чтение снимка %s: %w", path, err)
	}
	tracks, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("разбор снимка %s: %w", path, err)
	}
	return tracks, nil
}

// Fetch получает снимок через GET <server>/v1/snapshot с bearer-токеном.
func Fetch(ctx context.Context, server, token string) ([]model.Track, error) {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if server == "" {
		return nil, errors.New("сервер не задан")
	}
	u, err := url.Parse(server + "/v1/snapshot")
	if err != nil {
		return nil, fmt.Errorf("некорректный URL сервера: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("неподдерживаемая схема URL %q", u.Scheme)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET /v1/snapshot: %w", sanitize.HTTPError(u, err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("GET /v1/snapshot: статус %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSnapshotSize+1))
	if err != nil {
		return nil, fmt.Errorf("чтение /v1/snapshot: %w", err)
	}
	if len(data) > maxSnapshotSize {
		return nil, fmt.Errorf("снимок превышает лимит %d байт", maxSnapshotSize)
	}
	tracks, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("разбор /v1/snapshot: %w", err)
	}
	return tracks, nil
}

// Parse разбирает JSON-снимок {"tracks":[...]} / массив треков или JSONL по строкам.
func Parse(data []byte) ([]model.Track, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("пустой снимок")
	}
	// JSON-объект снимка: {"seq":..,"tracks":[...]}
	var obj struct {
		Tracks *[]model.Track `json:"tracks"`
	}
	if trimmed[0] == '{' && json.Unmarshal(trimmed, &obj) == nil && obj.Tracks != nil {
		return normalizeTracks(*obj.Tracks), nil
	}
	// Массив треков.
	if trimmed[0] == '[' {
		var arr []model.Track
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return nil, fmt.Errorf("JSON-массив треков: %w", err)
		}
		return normalizeTracks(arr), nil
	}
	// JSONL.
	var out []model.Track
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var t model.Track
		if err := json.Unmarshal(line, &t); err != nil {
			return nil, fmt.Errorf("строка %d: %w", lineNo, err)
		}
		out = append(out, t.Normalize())
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("чтение JSONL: %w", err)
	}
	if len(out) == 0 {
		return nil, errors.New("в снимке нет треков")
	}
	return out, nil
}

func normalizeTracks(in []model.Track) []model.Track {
	out := make([]model.Track, len(in))
	for i, t := range in {
		out[i] = t.Normalize()
	}
	return out
}

// SafeRelPath проверяет POSIX-относительный путь из манифеста и возвращает очищенный вариант.
func SafeRelPath(p string) (string, error) {
	if p == "" {
		return "", errors.New("пустой путь")
	}
	if strings.ContainsRune(p, 0) {
		return "", errors.New("путь содержит NUL")
	}
	if strings.Contains(p, "\\") {
		return "", errors.New("путь содержит обратный слэш")
	}
	if strings.HasPrefix(p, "/") {
		return "", errors.New("путь не должен быть абсолютным")
	}
	parts := strings.Split(p, "/")
	clean := make([]string, 0, len(parts))
	for _, seg := range parts {
		switch seg {
		case "":
			continue
		case ".", "..":
			return "", fmt.Errorf("недопустимый сегмент пути %q", seg)
		}
		if len(seg) > 255 {
			return "", errors.New("сегмент пути длиннее 255 байт")
		}
		if !utf8.ValidString(seg) {
			return "", errors.New("путь не в UTF-8")
		}
		clean = append(clean, seg)
	}
	if len(clean) == 0 {
		return "", errors.New("пустой путь")
	}
	out := strings.Join(clean, "/")
	if len(out) > 4096 {
		return "", errors.New("путь слишком длинный")
	}
	return out, nil
}

// sanitizeExt нормализует расширение файла и запрещает спецсимволы.
func sanitizeExt(ext string) string {
	e := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	switch e {
	case "vorbis":
		return "ogg"
	case "pcm", "pcm_s16le", "pcm_s24le", "wave":
		return "wav"
	case "other", "":
		return ""
	}
	if e == "" || len(e) > 8 {
		return ""
	}
	for _, r := range e {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return ""
		}
	}
	return e
}

// DerivePath строит путь в библиотеке по метаданным трека и фактическому формату.
func DerivePath(t model.Track, ext string) string {
	ext = sanitizeExt(ext)
	if ext == "" {
		ext = sanitizeExt(t.Format)
	}
	if ext == "" {
		ext = "bin"
	}
	artist := t.AlbumArtist
	if artist == "" {
		artist = t.ArtistLine()
	}
	if artist == "" {
		artist = "Unknown Artist"
	}
	album := t.Album
	if album == "" {
		album = "Unknown Album"
	}
	title := t.Title
	if title == "" {
		title = t.Label()
	}
	name := title
	if t.TrackNo > 0 {
		name = fmt.Sprintf("%02d - %s", t.TrackNo, title)
	}
	name = SanitizeSegment(name, 180) + "." + ext
	return SanitizeSegment(artist, 120) + "/" + SanitizeSegment(album, 120) + "/" + name
}

// SanitizeSegment очищает компонент пути, сохраняя Unicode.
func SanitizeSegment(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', 0:
			b.WriteRune('_')
		default:
			if r < 0x20 || r == 0x7f {
				b.WriteRune('_')
			} else {
				b.WriteRune(r)
			}
		}
	}
	out := strings.TrimRight(strings.TrimSpace(b.String()), ". ")
	if out == "" {
		out = "unknown"
	}
	if len(out) > maxBytes {
		cut := 0
		for i := range out {
			if i > maxBytes {
				break
			}
			cut = i
		}
		// Не режем посреди руны.
		if cut == 0 {
			cut = len(out)
		}
		for cut > 0 && !utf8.ValidString(out[:cut]) {
			cut--
		}
		out = strings.TrimRight(strings.TrimSpace(out[:cut]), ". ")
		if out == "" {
			out = "unknown"
		}
	}
	return out
}

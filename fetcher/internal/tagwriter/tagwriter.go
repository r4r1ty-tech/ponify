// Package tagwriter записывает метаданные трека манифеста и обложку в аудиофайл через ffmpeg.
package tagwriter

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/sanitize"
)

const (
	defaultCoverMaxBytes = 5 << 20
	defaultTimeout       = 60 * time.Second
	maxArtworkURLLen     = 2048
	maxMetadataValueLen  = 65536
)

// Tagger пишет теги и обложку во временный файл рядом с аудио и атомарно заменяет оригинал.
type Tagger struct {
	CFG    config.Tagging
	Log    *slog.Logger
	Client *http.Client
}

// Result — что удалось записать.
type Result struct {
	Tagged       bool
	HasCover     bool
	CoverBytes   int
	CoverMIME    string
	Lyrics       bool
	SyncedLyrics bool
	Label        bool
	DurationMS   int64
	Format       string
	ArtworkSkip  string
}

// New создаёт tagger с настройками.
func New(cfg config.Tagging, log *slog.Logger) *Tagger {
	return &Tagger{CFG: cfg, Log: log}
}

// Tag записывает метаданные и (если задан artwork_url) обложку в path.
// При ошибке загрузки обложки теги всё равно пишутся; ошибка загрузки только логируется.
func (t *Tagger) Tag(ctx context.Context, track model.Track, path string) (Result, error) {
	start := time.Now()
	res := Result{}
	if !t.CFG.Enabled {
		return res, nil
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	if ext == "" {
		return res, fmt.Errorf("файл без расширения: %s", filepath.Base(path))
	}
	res.Format = formatKind(ext)
	if res.Format == "" {
		res.Format = ext
	}
	meta, fieldCount := buildMetadata(track, res.Format)
	hasMetadata := fieldCount > 0
	artworkURL := strings.TrimSpace(track.ArtworkURL)
	if !hasMetadata && artworkURL == "" {
		return res, nil
	}

	var coverData []byte
	var coverMIME string
	if artworkURL != "" {
		data, mimeType, err := t.downloadCover(ctx, artworkURL)
		if err != nil {
			res.ArtworkSkip = err.Error()
			if t.Log != nil {
				t.Log.Warn("обложка не загружена, теги будут записаны без неё",
					"isrc", track.Label(), "error", err.Error())
			}
		} else {
			coverData = data
			coverMIME = mimeType
		}
	}

	metaFile, err := writeFFMetadataTemp(filepath.Dir(path), meta)
	if err != nil {
		return res, fmt.Errorf("метаданные ffmetadata: %w", err)
	}
	defer os.Remove(metaFile)

	var coverPath string
	if len(coverData) > 0 && res.Format != "opus" {
		coverPath, err = writeTempCover(filepath.Dir(path), coverData, coverMIME)
		if err != nil {
			return res, fmt.Errorf("временная обложка: %w", err)
		}
		defer os.Remove(coverPath)
	}
	if len(coverData) > 0 && res.Format == "opus" {
		meta["METADATA_BLOCK_PICTURE"] = base64.StdEncoding.EncodeToString(buildPictureBlock(coverData, coverMIME))
		// Перезаписываем ffmetadata с картинкой в Vorbis-комментарии Opus.
		_ = os.Remove(metaFile)
		metaFile, err = writeFFMetadataTemp(filepath.Dir(path), meta)
		if err != nil {
			return res, fmt.Errorf("метаданные ffmetadata с обложкой: %w", err)
		}
		defer os.Remove(metaFile)
	}

	tmpOut, err := makeTempOutput(path)
	if err != nil {
		return res, err
	}
	// ffmpeg открывает выходной файл сам; закрываем и удаляем наш пустой файл-заглушку.
	_ = tmpOut.Close()
	_ = os.Remove(tmpOut.Name())
	cleanupTmp := func() { _ = os.Remove(tmpOut.Name()) }

	args := t.buildArgs(path, coverPath, metaFile, tmpOut.Name(), res.Format, len(coverData) > 0)
	if err := t.runFFmpeg(ctx, args); err != nil {
		if len(coverData) > 0 && res.Format != "opus" && ctx.Err() == nil {
			// Контейнер мог не принять attached_pic: пробуем записать только теги.
			if t.Log != nil {
				t.Log.Warn("ffmpeg с обложкой не удался, пробую записать теги без неё",
					"isrc", track.Label(), "format", res.Format, "error", err.Error())
			}
			_ = os.Remove(tmpOut.Name())
			args = t.buildArgs(path, "", metaFile, tmpOut.Name(), res.Format, false)
			if err = t.runFFmpeg(ctx, args); err == nil {
				coverData = nil
				coverMIME = ""
			} else {
				cleanupTmp()
				if t.Log != nil {
					t.Log.Warn("ffmpeg не записал теги", "isrc", track.Label(), "format", res.Format, "error", err.Error())
				}
				return res, err
			}
		} else {
			cleanupTmp()
			if t.Log != nil {
				t.Log.Warn("ffmpeg не записал теги", "isrc", track.Label(), "format", res.Format, "error", err.Error())
			}
			return res, err
		}
	}
	st, err := os.Stat(tmpOut.Name())
	if err != nil {
		cleanupTmp()
		return res, fmt.Errorf("stat временного файла тегирования: %w", err)
	}
	if st.Size() == 0 {
		cleanupTmp()
		return res, errors.New("ffmpeg создал пустой файл")
	}
	if err := replaceAtomic(tmpOut.Name(), path, st); err != nil {
		cleanupTmp()
		return res, err
	}

	res.Tagged = true
	res.HasCover = len(coverData) > 0
	res.CoverBytes = len(coverData)
	res.CoverMIME = coverMIME
	res.Lyrics = meta["lyrics"] != ""
	res.SyncedLyrics = meta["SYNCEDLYRICS"] != ""
	res.Label = meta["label"] != "" || meta["publisher"] != ""
	res.DurationMS = time.Since(start).Milliseconds()
	if t.Log != nil {
		t.Log.Info("теги записаны",
			"isrc", track.Label(), "format", res.Format, "fields", fieldCount,
			"has_cover", res.HasCover, "cover_bytes", res.CoverBytes, "cover_mime", res.CoverMIME,
			"lyrics", res.Lyrics, "synced_lyrics", res.SyncedLyrics, "label", res.Label, "duration_ms", res.DurationMS)
	}
	return res, nil
}

func formatKind(ext string) string {
	switch ext {
	case "flac":
		return "flac"
	case "mp3":
		return "mp3"
	case "opus", "ogg", "oga":
		return "opus"
	default:
		return ext
	}
}

func buildMetadata(track model.Track, format string) (map[string]string, int) {
	meta := make(map[string]string)
	add := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			meta[k] = v
		}
	}
	add("title", track.Title)
	artists := make([]string, 0, len(track.Artists))
	for _, a := range track.Artists {
		if a = strings.TrimSpace(a); a != "" {
			artists = append(artists, a)
		}
	}
	if len(artists) > 0 {
		meta["artist"] = strings.Join(artists, ", ")
	}
	add("album", track.Album)
	albumArtist := strings.TrimSpace(track.AlbumArtist)
	if albumArtist == "" && len(artists) > 0 {
		albumArtist = artists[0]
	}
	add("album_artist", albumArtist)
	if track.TrackNo > 0 {
		meta["track"] = strconv.Itoa(track.TrackNo)
	}
	if track.DiscNo > 0 {
		meta["disc"] = strconv.Itoa(track.DiscNo)
	}
	add("date", track.ReleaseDate)
	add("label", track.RecordLabel)
	if isrc := strings.ToUpper(strings.TrimSpace(track.ISRC)); isrc != "" {
		if format == "mp3" {
			// TSRC — стандартный ISRC-фрейм ID3v2; TXXX:ISRC оставляем для остальных ридеров.
			meta["TSRC"] = isrc
			meta["ISRC"] = isrc
		} else {
			meta["ISRC"] = isrc
		}
	}
	lyrics := track.Lyrics
	if strings.TrimSpace(lyrics) != "" {
		// Сервер ограничивает lyrics 65536 байтами; не пропускаем больше в контейнер.
		if len(lyrics) > maxMetadataValueLen {
			lyrics = truncateUTF8(lyrics, maxMetadataValueLen)
		}
		meta["lyrics"] = lyrics
	}
	synced := track.SyncedLyrics
	if strings.TrimSpace(synced) != "" {
		if len(synced) > maxMetadataValueLen {
			synced = truncateUTF8(synced, maxMetadataValueLen)
		}
		// LRC: отдельный SYNCEDLYRICS (Vorbis) / TXXX:SYNCEDLYRICS (ID3 у ffmpeg).
		meta["SYNCEDLYRICS"] = synced
		// Если обычного текста нет, LRC кладётся и в lyrics: старые читатели увидят текст.
		if _, ok := meta["lyrics"]; !ok {
			meta["lyrics"] = synced
		}
	}
	// Для MP3 publisher пишется в стандартный TPUB (label), его читают и теггеры, и сканер.
	if format == "mp3" {
		if label := meta["label"]; label != "" {
			meta["publisher"] = label
		}
	}
	return meta, len(meta)
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}

func (t *Tagger) buildArgs(inPath, coverPath, metaPath, outPath, format string, hasCover bool) []string {
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", inPath}
	coverIndex := -1
	if hasCover && format != "opus" && coverPath != "" {
		coverIndex = 1
		args = append(args, "-i", coverPath)
	}
	metaIndex := 1
	if coverIndex > 0 {
		metaIndex = 2
	}
	args = append(args, "-f", "ffmetadata", "-i", metaPath, "-map", "0:a")
	if coverIndex > 0 {
		args = append(args, "-map", strconv.Itoa(coverIndex)+":v:0")
	}
	args = append(args, "-map_metadata", strconv.Itoa(metaIndex), "-map_chapters", "-1", "-c", "copy")
	if coverIndex > 0 {
		args = append(args, "-disposition:v:0", "attached_pic", "-metadata:s:v:0", "comment=Cover (front)")
	}
	args = append(args, outPath)
	return args
}

func (t *Tagger) runFFmpeg(ctx context.Context, args []string) error {
	timeout := t.CFG.Timeout.D()
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	bin := strings.TrimSpace(t.CFG.FFmpeg)
	if bin == "" {
		bin = "ffmpeg"
	}
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.WaitDelay = 500 * time.Millisecond
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("ffmpeg не найден: %w", err)
		}
		if cctx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return fmt.Errorf("таймаут тегирования ffmpeg после %s", timeout)
		}
		if cctx.Err() == context.Canceled {
			return ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		if msg != "" {
			return fmt.Errorf("ffmpeg: %w: %s", err, strings.ReplaceAll(msg, "\n", " | "))
		}
		return fmt.Errorf("ffmpeg: %w", err)
	}
	return nil
}

// --- Обложка ---

func (t *Tagger) downloadCover(ctx context.Context, rawURL string) ([]byte, string, error) {
	if len(rawURL) > maxArtworkURLLen {
		return nil, "", fmt.Errorf("URL обложки длиннее %d байт", maxArtworkURLLen)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", errors.New("некорректный URL обложки")
	}
	if u.User != nil {
		return nil, "", errors.New("URL обложки содержит userinfo")
	}
	if err := checkArtworkURL(u); err != nil {
		return nil, "", err
	}
	timeout := t.CFG.Timeout.D()
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := t.Client
	if client == nil {
		client = &http.Client{
			Timeout: timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("слишком много редиректов")
				}
				return checkArtworkURL(req.URL)
			},
		}
	}
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", errors.New("не удалось создать запрос обложки")
	}
	req.Header.Set("Accept", "image/jpeg, image/png, image/webp")
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("загрузка обложки: %w", sanitize.HTTPError(u, err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, "", fmt.Errorf("обложка: HTTP %d", resp.StatusCode)
	}
	mimeType := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if mimeType == "" || mimeType == "application/octet-stream" {
		if mediatype, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err == nil {
			mimeType = strings.ToLower(mediatype)
		}
	}
	switch mimeType {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return nil, "", fmt.Errorf("неподдерживаемый Content-Type обложки %q", mimeType)
	}
	limit := t.CFG.CoverMaxBytes
	if limit <= 0 {
		limit = defaultCoverMaxBytes
	}
	if resp.ContentLength > limit {
		return nil, "", fmt.Errorf("обложка %d байт больше лимита %d", resp.ContentLength, limit)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", fmt.Errorf("чтение обложки: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, "", fmt.Errorf("обложка больше лимита %d байт", limit)
	}
	if len(data) == 0 {
		return nil, "", errors.New("пустая обложка")
	}
	return data, mimeType, nil
}

func checkArtworkURL(u *url.URL) error {
	if u == nil || u.Hostname() == "" {
		return errors.New("URL обложки без host")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return nil
		}
		return errors.New("HTTP-обложка разрешена только для localhost")
	default:
		return fmt.Errorf("недопустимая схема URL обложки %q", u.Scheme)
	}
}

func writeTempCover(dir string, data []byte, mimeType string) (string, error) {
	ext := ".jpg"
	switch mimeType {
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	}
	f, err := os.CreateTemp(dir, ".ponify-cover-*"+ext)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// buildPictureBlock собирает FLAC METADATA_BLOCK_PICTURE (front cover) для Vorbis-комментария Opus.
func buildPictureBlock(data []byte, mimeType string) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(3)) // picture type: front cover
	_ = binary.Write(&b, binary.BigEndian, uint32(len(mimeType)))
	b.WriteString(mimeType)
	_ = binary.Write(&b, binary.BigEndian, uint32(0)) // description
	width, height, depth := imageDims(data)
	_ = binary.Write(&b, binary.BigEndian, uint32(width))
	_ = binary.Write(&b, binary.BigEndian, uint32(height))
	_ = binary.Write(&b, binary.BigEndian, uint32(depth))
	_ = binary.Write(&b, binary.BigEndian, uint32(0)) // colors
	_ = binary.Write(&b, binary.BigEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

func imageDims(data []byte) (width, height, depth int) {
	// PNG: сигнатура + IHDR (ширина/высота big-endian с байта 16).
	if len(data) >= 24 && bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) {
		w := int(binary.BigEndian.Uint32(data[16:20]))
		h := int(binary.BigEndian.Uint32(data[20:24]))
		if w > 0 && h > 0 {
			return w, h, 24
		}
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		return cfg.Width, cfg.Height, 24
	}
	if len(data) >= 30 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		// VP8X: ширина/высота минус 1 в 24 битах little-endian.
		if string(data[12:16]) == "VP8X" {
			w := (int(data[24]) | int(data[25])<<8 | int(data[26])<<16) + 1
			h := (int(data[27]) | int(data[28])<<8 | int(data[29])<<16) + 1
			return w, h, 24
		}
	}
	return 0, 0, 0
}

// --- ffmetadata ---

func writeFFMetadataTemp(dir string, meta map[string]string) (string, error) {
	f, err := os.CreateTemp(dir, ".ponify-meta-*.ffmeta")
	if err != nil {
		return "", err
	}
	name := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(name)
	}
	// Стабильный порядок ключей для тестов и предсказуемости.
	order := []string{"title", "artist", "album", "album_artist", "track", "disc", "date", "label", "publisher", "TSRC", "ISRC", "lyrics", "METADATA_BLOCK_PICTURE"}
	seen := make(map[string]bool, len(order))
	var buf bytes.Buffer
	for _, k := range order {
		if v, ok := meta[k]; ok {
			fmt.Fprintf(&buf, "%s=%s\n", k, escapeFFMetadata(v))
			seen[k] = true
		}
	}
	for k, v := range meta {
		if seen[k] {
			continue
		}
		fmt.Fprintf(&buf, "%s=%s\n", k, escapeFFMetadata(v))
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// escapeFFMetadata экранирует значение для ffmetadata: обратный слэш, перевод строки (продолжение
// строки с обратным слэшем), а также разделители ключ=значение и комментарии.
func escapeFFMetadata(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', '=', ';', '#':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString("\\\n")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// --- Атомарная запись ---

func makeTempOutput(path string) (*os.File, error) {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)
	if name == "." || name == "" {
		name = "track"
	}
	return os.CreateTemp(dir, "."+name+".ponify-tmp-*"+ext)
}

func replaceAtomic(tmpPath, dst string, st os.FileInfo) error {
	mode := os.FileMode(0o644)
	if orig, err := os.Stat(dst); err == nil {
		mode = orig.Mode().Perm()
	} else if st != nil {
		mode = st.Mode().Perm()
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return fmt.Errorf("chmod временного файла: %w", err)
	}
	f, err := os.Open(tmpPath)
	if err != nil {
		return fmt.Errorf("открытие временного файла для fsync: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("fsync временного файла: %w", err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return fmt.Errorf("rename тегированного файла: %w", err)
	}
	if d, err := os.Open(filepath.Dir(dst)); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

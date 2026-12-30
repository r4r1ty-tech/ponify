// Package verify проверяет аудиофайл через ffprobe, flac -t, полное декодирование ffmpeg, длительность и sha256.
package verify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

// Verifier содержит настройки внешних утилит.
type Verifier struct {
	CFG config.Verify
	Log *slog.Logger
}

// New создаёт верификатор.
func New(cfg config.Verify, log *slog.Logger) *Verifier {
	return &Verifier{CFG: cfg, Log: log}
}

type flexInt int

// UnmarshalJSON принимает число или строку с числом.
func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), "\"")
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		fv, ferr := strconv.ParseFloat(s, 64)
		if ferr != nil {
			return fmt.Errorf("число %q: %w", s, err)
		}
		v = int(fv)
	}
	*f = flexInt(v)
	return nil
}

type ffprobeOutput struct {
	Streams []struct {
		CodecType        string            `json:"codec_type"`
		CodecName        string            `json:"codec_name"`
		SampleRate       string            `json:"sample_rate"`
		Channels         int               `json:"channels"`
		BitsPerSample    flexInt           `json:"bits_per_sample"`
		BitsPerRawSample flexInt           `json:"bits_per_raw_sample"`
		Duration         string            `json:"duration"`
		Tags             map[string]string `json:"tags"`
	} `json:"streams"`
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
	} `json:"format"`
}

// ProbeDuration быстро опрашивает ffprobe для проверки локального файла (длительность/кодек).
// Если ffprobe недоступен (не найден), возвращает ErrToolNotFound.
func (v *Verifier) ProbeDuration(ctx context.Context, path string) (model.MediaInfo, error) {
	return v.probe(ctx, path, false)
}

// Verify выполняет полную проверку файла.
func (v *Verifier) Verify(ctx context.Context, track model.Track, path string) (model.MediaInfo, error) {
	st, err := os.Stat(path)
	if err != nil {
		return model.MediaInfo{}, fmt.Errorf("stat %s: %w", path, err)
	}
	if !st.Mode().IsRegular() {
		return model.MediaInfo{}, fmt.Errorf("не регулярный файл: %s", path)
	}
	if st.Size() == 0 {
		return model.MediaInfo{}, errors.New("файл пустой")
	}
	info, err := v.probe(ctx, path, true)
	if err != nil {
		return model.MediaInfo{}, err
	}
	info.SizeBytes = st.Size()
	sum, err := fileSHA256(ctx, path)
	if err != nil {
		return model.MediaInfo{}, err
	}
	info.SHA256 = sum

	if track.DurationMS > 0 {
		tol := v.CFG.DurationToleranceMS
		if tol <= 0 {
			tol = 3000
		}
		diff := info.DurationMS - track.DurationMS
		if diff < 0 {
			diff = -diff
		}
		if diff > tol {
			return model.MediaInfo{}, fmt.Errorf("длительность %d мс отличается от ожидаемой %d мс более чем на %d мс", info.DurationMS, track.DurationMS, tol)
		}
	}
	if track.Format != "" && !FormatMatches(track.Format, info) {
		return model.MediaInfo{}, fmt.Errorf("формат %q не соответствует ожидаемому %q (кодек %s)", info.Format, strings.ToLower(track.Format), info.Codec)
	}
	if track.SizeBytes > 0 && st.Size() != track.SizeBytes {
		return model.MediaInfo{}, fmt.Errorf("размер %d байт не совпадает с ожидаемым %d", st.Size(), track.SizeBytes)
	}
	if !v.CFG.IgnoreSHA256 && track.SHA256 != "" && !strings.EqualFold(track.SHA256, sum) {
		return model.MediaInfo{}, fmt.Errorf("sha256 %s не совпадает с ожидаемым %s", sum, strings.ToLower(track.SHA256))
	}
	// flac -t для FLAC.
	if info.Codec == "flac" {
		out, err := v.runTool(ctx, v.toolName(v.CFG.Flac, "flac"), "-t", path)
		if err != nil {
			return model.MediaInfo{}, fmt.Errorf("flac -t: %w: %s", err, tail(out, 400))
		}
	}
	// Полное декодирование.
	out, err := v.runTool(ctx, v.toolName(v.CFG.FFmpeg, "ffmpeg"), "-v", "error", "-i", path, "-f", "null", "-")
	if err != nil {
		return model.MediaInfo{}, fmt.Errorf("ffmpeg decode: %w: %s", err, tail(out, 400))
	}
	if v.Log != nil {
		v.Log.Debug("аудио проверено", "codec", info.Codec, "format", info.Format,
			"sample_rate", info.SampleRate, "channels", info.Channels, "bits", info.Bits,
			"duration_ms", info.DurationMS, "lossy", info.Lossy, "size", info.SizeBytes)
	}
	return info, nil
}

// ErrToolNotFound возвращается, если утилита отсутствует в PATH.
var ErrToolNotFound = errors.New("утилита не найдена")

func (v *Verifier) toolName(configured, fallback string) string {
	if strings.TrimSpace(configured) == "" {
		return fallback
	}
	return configured
}

func (v *Verifier) probe(ctx context.Context, path string, full bool) (model.MediaInfo, error) {
	// При быстром probe (проверка локального файла) отсутствие ffprobe не фатально.
	bin := v.toolName(v.CFG.FFProbe, "ffprobe")
	if !full {
		if _, err := lookPath(bin); err != nil {
			return model.MediaInfo{}, ErrToolNotFound
		}
	}
	timeout := v.CFG.Timeout.D()
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	out, err := v.runToolTimeout(ctx, timeout, bin, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", "-select_streams", "a:0", path)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, ErrToolNotFound) {
			return model.MediaInfo{}, fmt.Errorf("ffprobe: %w: %v", ErrToolNotFound, err)
		}
		return model.MediaInfo{}, fmt.Errorf("ffprobe: %w: %s", err, tail(out, 400))
	}
	var parsed ffprobeOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return model.MediaInfo{}, fmt.Errorf("разбор вывода ffprobe: %w", err)
	}
	if len(parsed.Streams) == 0 {
		return model.MediaInfo{}, errors.New("в файле нет аудиопотока")
	}
	s := parsed.Streams[0]
	codec := strings.ToLower(strings.TrimSpace(s.CodecName))
	if codec == "" {
		return model.MediaInfo{}, errors.New("ffprobe не вернул кодек")
	}
	sr, _ := strconv.Atoi(strings.TrimSpace(s.SampleRate))
	durMS := parseSeconds(s.Duration)
	if durMS == 0 {
		durMS = parseSeconds(parsed.Format.Duration)
	}
	if durMS == 0 {
		return model.MediaInfo{}, errors.New("не удалось определить длительность")
	}
	bits := int(s.BitsPerSample)
	if bits == 0 {
		bits = int(s.BitsPerRawSample)
	}
	info := model.MediaInfo{
		Codec:      codec,
		Format:     canonicalFormat(codec),
		SampleRate: sr,
		Channels:   s.Channels,
		Bits:       bits,
		DurationMS: durMS,
		Lossy:      isLossy(codec),
	}
	if full {
		if sr <= 0 {
			return model.MediaInfo{}, fmt.Errorf("некорректная частота сэмплирования %q", s.SampleRate)
		}
		if s.Channels <= 0 {
			return model.MediaInfo{}, fmt.Errorf("некорректное число каналов %d", s.Channels)
		}
		info.Format = canonicalFormat(codec)
	}
	return info, nil
}

func parseSeconds(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" || s == "N/A" {
		return 0
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 {
		return 0
	}
	return int64(f*1000 + 0.5)
}

func canonicalFormat(codec string) string {
	c := strings.ToLower(codec)
	switch {
	case c == "flac":
		return "flac"
	case c == "mp3":
		return "mp3"
	case c == "opus":
		return "opus"
	case c == "aac":
		return "aac"
	case c == "vorbis":
		return "vorbis"
	case c == "alac":
		return "alac"
	case c == "ape":
		return "ape"
	case c == "wavpack":
		return "wavpack"
	case strings.HasPrefix(c, "pcm_") || c == "pcm":
		return "wav"
	case strings.Contains(c, "aiff"):
		return "aiff"
	case c == "wmav2" || c == "wmapro":
		return "wma"
	default:
		return c
	}
}

func isLossy(codec string) bool {
	switch canonicalFormat(codec) {
	case "flac", "alac", "wav", "ape", "wavpack", "aiff":
		return false
	default:
		return true
	}
}

// FormatMatches проверяет соответствие фактического кодека/формата ожидаемому из манифеста.
func FormatMatches(expected string, info model.MediaInfo) bool {
	e := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(expected), "."))
	actual := info.Format
	codec := info.Codec
	switch e {
	case "flac":
		return actual == "flac"
	case "mp3":
		return actual == "mp3"
	case "opus":
		return actual == "opus"
	case "aac":
		return actual == "aac"
	case "m4a", "mp4":
		return codec == "aac" || codec == "alac"
	case "vorbis", "ogg", "oga":
		return codec == "vorbis" || codec == "opus"
	case "wav", "wave":
		return actual == "wav"
	case "alac":
		return actual == "alac"
	case "aiff", "aif":
		return actual == "aiff"
	case "wma":
		return actual == "wma"
	default:
		return e == actual || e == strings.ToLower(codec)
	}
}

func fileSHA256(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("открытие %s для sha256: %w", path, err)
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, rerr := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", fmt.Errorf("чтение %s: %w", path, rerr)
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func lookPath(bin string) (string, error) {
	if strings.ContainsRune(bin, os.PathSeparator) {
		st, err := os.Stat(bin)
		if err != nil {
			return "", err
		}
		if st.IsDir() {
			return "", errors.New("это каталог")
		}
		return bin, nil
	}
	return exec.LookPath(bin)
}

func (v *Verifier) runTool(ctx context.Context, bin string, args ...string) ([]byte, error) {
	timeout := v.CFG.Timeout.D()
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	return v.runToolTimeout(ctx, timeout, bin, args...)
}

func (v *Verifier) runToolTimeout(ctx context.Context, timeout time.Duration, bin string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.WaitDelay = 500 * time.Millisecond
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, exec.ErrNotFound
		}
		if cctx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return stderr.Bytes(), fmt.Errorf("таймаут %s после %s", bin, timeout)
		}
		if cctx.Err() == context.Canceled {
			return stderr.Bytes(), ctx.Err()
		}
		// Для ffprobe stdout содержит JSON, ошибки — в stderr; для flac/ffmpeg ошибки могут быть в обоих.
		combined := append(append([]byte{}, stderr.Bytes()...), stdout.Bytes()...)
		if len(stderr.Bytes()) > 0 {
			combined = stderr.Bytes()
		}
		return combined, err
	}
	return stdout.Bytes(), nil
}

func tail(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	if len(s) > n {
		s = s[len(s)-n:]
	}
	return strings.ReplaceAll(s, "\n", " | ")
}

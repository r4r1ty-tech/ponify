package executors

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/sanitize"
)

const defaultYTStallTimeout = 120 * time.Second

// YouTube — исполнитель рецептов youtube и soundcloud через общий yt-dlp-раннер.
type YouTube struct {
	CFG          config.YouTube
	Log          *slog.Logger
	StallTimeout time.Duration
}

// NewYouTube создаёт исполнителя yt-dlp (youtube/soundcloud).
func NewYouTube(cfg config.YouTube, log *slog.Logger) *YouTube {
	return &YouTube{CFG: cfg, Log: log}
}

const (
	sourceYouTube    = "youtube"
	sourceSoundCloud = "soundcloud"
)

func recipeKind(recipe model.Recipe) string {
	if strings.EqualFold(strings.TrimSpace(recipe.Type), sourceSoundCloud) {
		return sourceSoundCloud
	}
	return sourceYouTube
}

var losslessCodecs = map[string]bool{
	"flac": true, "alac": true, "wav": true, "wave": true, "aiff": true, "aif": true, "ape": true, "wv": true, "wavpack": true,
}

// IsLosslessFormat сообщает, является ли формат/расширение lossless (единый список для executor/engine).
func IsLosslessFormat(format string) bool {
	f := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), "."))
	return losslessCodecs[f]
}

var lossyCodecs = map[string]bool{
	"opus": true, "mp3": true, "aac": true, "m4a": true, "vorbis": true, "ogg": true,
}

// parseQuality разбирает quality вида "opus_128", "mp3_320", "flac_16_44100", "192K", "0".
// Возвращает кодек (если указан) и битрейт/качество (если указано).
var negQualityRE = regexp.MustCompile(`(^|[_-])-\s*\d`)

func isNegativeQuality(raw string) bool {
	t := strings.TrimSpace(raw)
	return strings.HasPrefix(t, "-") || negQualityRE.MatchString(t)
}

func validateQualityValueFor(kind, raw string) error {
	if isNegativeQuality(raw) {
		return model.Manual("%s: некорректное отрицательное значение quality %q", kind, raw)
	}
	return nil
}

func validateQualityValue(raw string) error {
	return validateQualityValueFor(sourceYouTube, raw)
}

func parseQuality(raw string) (codec, bitrate string) {
	q := strings.ToLower(strings.TrimSpace(raw))
	if q == "" || isNegativeQuality(raw) {
		return "", ""
	}
	// Числовой битрейт: "0", "128", "192k", "320K".
	if n, err := strconv.Atoi(strings.TrimSuffix(q, "k")); err == nil {
		if strings.HasSuffix(q, "k") {
			return "", strconv.Itoa(n) + "K"
		}
		if n == 0 {
			return "", "0"
		}
		if n <= 512 {
			return "", strconv.Itoa(n) + "K"
		}
		return "", raw
	}
	parts := strings.FieldsFunc(q, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	if len(parts) == 0 {
		return "", ""
	}
	first := parts[0]
	if losslessCodecs[first] || lossyCodecs[first] {
		codec = first
		if losslessCodecs[first] {
			// flac_16_44100: числа — битность/частота, не битрейт.
			return codec, ""
		}
		for _, p := range parts[1:] {
			if strings.HasSuffix(p, "k") {
				if n, err := strconv.Atoi(strings.TrimSuffix(p, "k")); err == nil && n >= 0 {
					if n == 0 {
						return codec, "0"
					}
					return codec, strconv.Itoa(n) + "K"
				}
			}
			if n, err := strconv.Atoi(p); err == nil && n >= 0 && n <= 1024 {
				if n == 0 {
					return codec, "0"
				}
				return codec, strconv.Itoa(n) + "K"
			}
		}
		return codec, ""
	}
	return "", ""
}

func resolveYTQuality(cfgFormat, cfgQuality, recipeQuality string) (format, quality string) {
	format, quality = cfgFormat, cfgQuality
	if strings.TrimSpace(format) == "" {
		format = "opus"
	}
	if strings.TrimSpace(quality) == "" {
		quality = "0"
	}
	codec, br := parseQuality(recipeQuality)
	if codec != "" {
		format = codec
		if br != "" {
			quality = br
		}
	} else if br != "" {
		quality = br
	}
	return format, quality
}

// validateLossyFormat запрещает lossless-контейнеры для lossy-источников (youtube/soundcloud).
func validateLossyFormat(kind, format string) error {
	f := strings.ToLower(strings.TrimSpace(format))
	if losslessCodecs[f] {
		return model.Manual("%s: lossless-формат %q запрещён — источник только lossy", kind, format)
	}
	if !lossyCodecs[f] && f != "best" {
		return model.Manual("%s: неподдерживаемый аудиоформат %q (разрешены только lossy-форматы)", kind, format)
	}
	return nil
}

func validateYouTubeFormat(format string) error {
	return validateLossyFormat(sourceYouTube, format)
}

// RecipePromisesLossless сообщает, обещает ли quality рецепта lossless-качество.
func RecipePromisesLossless(quality string) bool {
	codec, _ := parseQuality(quality)
	return codec != "" && losslessCodecs[codec]
}

// RecipePromisesLossy сообщает, указывает ли quality рецепта явно на lossy-формат/битрейт.
func RecipePromisesLossy(quality string) bool {
	codec, bitrate := parseQuality(quality)
	if codec != "" && lossyCodecs[codec] {
		return true
	}
	return codec == "" && bitrate != ""
}

func youtubeURL(recipe model.Recipe) (string, error) {
	if raw := strings.TrimSpace(recipe.URL); raw != "" {
		if strings.HasPrefix(strings.ToLower(raw), "ytsearch") {
			return raw, nil
		}
		u, err := url.Parse(raw)
		scheme := ""
		if u != nil {
			scheme = strings.ToLower(u.Scheme)
		}
		if err != nil || (scheme != "http" && scheme != "https") || u.Host == "" {
			return "", errors.New("youtube-рецепт: url должен начинаться с http(s):// или ytsearch")
		}
		return raw, nil
	}
	if id := strings.TrimSpace(recipe.VideoID); id != "" {
		return "https://www.youtube.com/watch?v=" + urlEscape(id), nil
	}
	if q := strings.TrimSpace(recipe.Query); q != "" {
		return "ytsearch1:" + q, nil
	}
	return "", errors.New("youtube-рецепт без url/video_id/query")
}

func soundcloudURL(recipe model.Recipe) (string, error) {
	if raw := strings.TrimSpace(recipe.URL); raw != "" {
		if strings.HasPrefix(strings.ToLower(raw), "scsearch") {
			return raw, nil
		}
		u, err := url.Parse(raw)
		scheme := ""
		if u != nil {
			scheme = strings.ToLower(u.Scheme)
		}
		if err != nil || (scheme != "http" && scheme != "https") || u.Hostname() == "" {
			return "", errors.New("soundcloud-рецепт: url должен начинаться с http(s)://soundcloud.com/... или scsearch")
		}
		host := strings.ToLower(u.Hostname())
		if host != "soundcloud.com" && !strings.HasSuffix(host, ".soundcloud.com") {
			return "", errors.New("soundcloud-рецепт: url должен указывать на soundcloud.com")
		}
		if strings.Trim(u.Path, "/") == "" {
			return "", errors.New("soundcloud-рецепт: url должен содержать путь трека")
		}
		return raw, nil
	}
	if q := strings.TrimSpace(recipe.Query); q != "" {
		return "scsearch1:" + q, nil
	}
	return "", errors.New("soundcloud-рецепт без url/query")
}

func recipeTargetURL(recipe model.Recipe) (string, error) {
	if recipeKind(recipe) == sourceSoundCloud {
		return soundcloudURL(recipe)
	}
	return youtubeURL(recipe)
}

var ytSecretKV = regexp.MustCompile(`(?i)\b(cookie|set-cookie|authorization|token|api[_-]?key)\s*[:=]\s*[^\s,;]+`)
var proxyUserinfoRE = regexp.MustCompile(`(?i)\b(socks5h?|https?)://[^\s/@]+@`)

// sanitizeYTDLPOutput маскирует URL с query/userinfo, userinfo прокси и заголовки с секретами в stderr yt-dlp.
func sanitizeYTDLPOutput(s string) string {
	s = sanitize.TextURLs(s)
	s = proxyUserinfoRE.ReplaceAllString(s, "${1}://<скрыто>@")
	s = ytSecretKV.ReplaceAllString(s, "$1=<скрыто>")
	return s
}

// sanitizeYTDLPOutputWithProxy дополнительно вычищает полное значение прокси и его пароль.
func sanitizeYTDLPOutputWithProxy(s, proxy string) string {
	p := strings.TrimSpace(proxy)
	if p != "" {
		s = strings.ReplaceAll(s, p, "<скрыто>")
	}
	s = sanitizeYTDLPOutput(s)
	if p != "" {
		if u, err := url.Parse(p); err == nil && u.User != nil {
			if pass, ok := u.User.Password(); ok && pass != "" {
				s = strings.ReplaceAll(s, pass, "<скрыто>")
			}
		}
	}
	return s
}

// cleanWorkDir очищает workdir перед запуском yt-dlp, чтобы fallback не подобрал старый файл.
func cleanWorkDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// Fetch запускает yt-dlp для извлечения лучшего аудиопотока в lossy-формат.
func (y *YouTube) Fetch(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
	report(progress, model.StatusSearching)
	kind := recipeKind(recipe)
	target, err := recipeTargetURL(recipe)
	if err != nil {
		return model.FetchResult{}, err
	}
	audioFormat := y.CFG.AudioFormat
	if audioFormat == "" {
		audioFormat = "opus"
	}
	audioQuality := y.CFG.AudioQuality
	if audioQuality == "" {
		audioQuality = "0"
	}
	streamFormat := y.CFG.Format
	if streamFormat == "" {
		streamFormat = "bestaudio/best"
	}
	if err := validateQualityValueFor(kind, recipe.Quality); err != nil {
		return model.FetchResult{}, err
	}
	if err := validateQualityValueFor(kind, y.CFG.AudioQuality); err != nil {
		return model.FetchResult{}, err
	}
	audioFormat, audioQuality = resolveYTQuality(audioFormat, audioQuality, recipe.Quality)
	if err := validateQualityValueFor(kind, audioQuality); err != nil {
		return model.FetchResult{}, err
	}
	if err := validateLossyFormat(kind, audioFormat); err != nil {
		return model.FetchResult{}, err
	}
	// Рецепт обещает lossless (например, quality=flac), а источник lossy: отказ до запуска.
	if RecipePromisesLossless(recipe.Quality) {
		return model.FetchResult{}, model.Manual("%s: рецепт обещает lossless (%s), но источник lossy", kind, recipe.Quality)
	}
	if err := cleanWorkDir(workDir); err != nil {
		return model.FetchResult{}, fmt.Errorf("подготовка workdir: %w", err)
	}
	bin := y.CFG.Bin
	if strings.TrimSpace(bin) == "" {
		bin = "yt-dlp"
	}
	proxy := strings.TrimSpace(y.CFG.Proxy)
	proxyState := "off"
	if proxy != "" {
		proxyState = "on"
	}
	outputTemplate := filepath.Join(workDir, "%(id)s.%(ext)s")
	args := []string{
		"-x",
		"--audio-format", audioFormat,
		"--audio-quality", audioQuality,
		"-f", streamFormat,
		"--no-playlist",
		"--newline",
		"--progress-template", "download:%(progress._percent_str)s %(progress._speed_str)s %(progress._eta_str)s",
		"-o", outputTemplate,
		"--print", "after_move:filepath",
	}
	if proxy != "" {
		args = append(args, "--proxy", proxy)
	}
	args = append(args, y.CFG.Args...)
	// "--" завершает список опций: target не может подставить дополнительные флаги.
	args = append(args, "--", target)

	timeout := y.CFG.Timeout.D()
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	stallTimeout := y.StallTimeout
	if stallTimeout <= 0 {
		stallTimeout = defaultYTStallTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.WaitDelay = 200 * time.Millisecond
	cmd.Dir = workDir

	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	var stalled atomic.Bool
	watchDone := make(chan struct{})
	go func() {
		checkInterval := stallTimeout / 4
		if checkInterval < 10*time.Millisecond {
			checkInterval = 10 * time.Millisecond
		}
		if checkInterval > 2*time.Second {
			checkInterval = 2 * time.Second
		}
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-watchDone:
				return
			case <-runCtx.Done():
				return
			case <-ticker.C:
				last := time.Unix(0, lastActivity.Load())
				if time.Since(last) >= stallTimeout {
					stalled.Store(true)
					cancel()
					return
				}
			}
		}
	}()

	var logMu sync.Mutex
	var lastProgressLog time.Time
	stdoutW := &liveLineWriter{
		onActivity: func() { lastActivity.Store(time.Now().UnixNano()) },
		onLine: func(line string) {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && y.Log != nil && (strings.Contains(trimmed, "%") || strings.Contains(trimmed, "ETA")) {
				logMu.Lock()
				if time.Since(lastProgressLog) >= 2*time.Second {
					lastProgressLog = time.Now()
					logMu.Unlock()
					y.Log.Info("yt-dlp прогресс", "isrc", track.Label(), "source", kind, "progress", trimmed)
					return
				}
				logMu.Unlock()
			}
		},
	}
	stderrW := &liveLineWriter{
		onActivity: func() { lastActivity.Store(time.Now().UnixNano()) },
	}
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	if y.Log != nil {
		y.Log.Debug("yt-dlp запуск", "isrc", track.Label(), "source", kind, "format", audioFormat,
			"quality", audioQuality, "workdir", workDir, "proxy", proxyState)
	}
	report(progress, model.StatusDownloading)
	runErr := cmd.Run()
	close(watchDone)

	stdoutText := stdoutW.String()
	stderrText := stderrW.String()

	if runErr != nil {
		if errors.Is(runErr, exec.ErrNotFound) {
			return model.FetchResult{}, fmt.Errorf("yt-dlp не найден (%s)", bin)
		}
		if stalled.Load() && ctx.Err() == nil {
			return model.FetchResult{}, fmt.Errorf("yt-dlp: нет прогресса %s (stall)", stallTimeout)
		}
		if runCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return model.FetchResult{}, fmt.Errorf("yt-dlp: таймаут после %s", timeout)
		}
		if ctx.Err() != nil {
			return model.FetchResult{}, ctx.Err()
		}
		msg := sanitizeYTDLPOutputWithProxy(tailText(stderrText, 600), proxy)
		if msg == "" {
			msg = sanitizeYTDLPOutputWithProxy(tailText(stdoutText, 600), proxy)
		}
		return model.FetchResult{}, fmt.Errorf("yt-dlp завершился с ошибкой: %w: %s", runErr, msg)
	}
	// Ищем путь из --print after_move:filepath.
	var found string
	lines := strings.Split(strings.TrimSpace(stdoutText), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if !filepath.IsAbs(line) {
			line = filepath.Join(workDir, line)
		}
		if st, err := os.Stat(line); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
			found = line
			break
		}
	}
	if found == "" {
		// Fallback: самый крупный аудиофайл в workDir.
		var best string
		var bestSize int64
		_ = filepath.WalkDir(workDir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			name := strings.ToLower(d.Name())
			if strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".ytdl") {
				return nil
			}
			if !isAudioName(name) {
				return nil
			}
			if st, serr := d.Info(); serr == nil && st.Size() > bestSize {
				best, bestSize = p, st.Size()
			}
			return nil
		})
		found = best
	}
	if found == "" {
		return model.FetchResult{}, errors.New("yt-dlp не создал аудиофайл")
	}
	if y.Log != nil {
		y.Log.Info("yt-dlp скачал", "isrc", track.Label(), "source", kind, "file", filepath.Base(found))
	}
	return model.FetchResult{Path: found, SourceType: kind}, nil
}

func tailText(s string, n int) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", " | ")
	if len(s) > n {
		s = s[len(s)-n:]
	}
	return s
}

type liveLineWriter struct {
	mu         sync.Mutex
	buf        bytes.Buffer
	lineBuf    strings.Builder
	onActivity func()
	onLine     func(string)
}

func (w *liveLineWriter) Write(p []byte) (int, error) {
	if len(p) > 0 && w.onActivity != nil {
		w.onActivity()
	}
	var completed []string
	w.mu.Lock()
	w.buf.Write(p)
	for _, b := range p {
		if b == '\n' || b == '\r' {
			if w.lineBuf.Len() > 0 {
				completed = append(completed, w.lineBuf.String())
				w.lineBuf.Reset()
			}
		} else {
			w.lineBuf.WriteByte(b)
		}
	}
	w.mu.Unlock()
	if w.onLine != nil {
		for _, line := range completed {
			w.onLine(line)
		}
	}
	return len(p), nil
}

func (w *liveLineWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

var _ Executor = (*YouTube)(nil)
var _ Executor = (*Torrent)(nil)

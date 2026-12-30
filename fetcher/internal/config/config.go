// Package config загружает конфигурацию ponify-fetcher из JSON-файла и переменных окружения.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Duration — time.Duration, сериализуемый в JSON как строка ("5m") или число секунд.
type Duration time.Duration

// UnmarshalJSON разбирает строку вида "30s"/"5m" либо число секунд.
func (d *Duration) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		return nil
	}
	if strings.HasPrefix(s, "\"") {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		v, err := time.ParseDuration(str)
		if err != nil {
			return fmt.Errorf("некорректная длительность %q: %w", str, err)
		}
		*d = Duration(v)
		return nil
	}
	var secs float64
	if err := json.Unmarshal(b, &secs); err != nil {
		return fmt.Errorf("длительность должна быть строкой или числом секунд: %w", err)
	}
	*d = Duration(secs * float64(time.Second))
	return nil
}

// MarshalJSON сериализует длительность строкой.
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

// D возвращает time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

// Политики выбора качества аудио.
const (
	QualityBest     = "best"
	QualityLossless = "lossless"
	QualityLossy    = "lossy"
)

// Config — корневая конфигурация.
type Config struct {
	MaxSizeBytes      int64   `json:"max_size_bytes"`
	QualityPreference string  `json:"quality_preference"`
	QBT               QBT     `json:"qbt"`
	YouTube      YouTube `json:"youtube"`
	Slskd        Slskd   `json:"slskd"`
	HTTP         HTTP    `json:"http"`
	Verify       Verify  `json:"verify"`
	Tagging      Tagging `json:"tagging"`
	Retry        Retry   `json:"retry"`
	Run          Run     `json:"run"`
	Log          Log     `json:"log"`
}

// QBT — настройки qBittorrent Web API v2.
type QBT struct {
	URL               string   `json:"url"`
	Username          string   `json:"username"`
	Password          string   `json:"password"`
	PasswordFile      string   `json:"password_file"`
	Category          string   `json:"category"`
	PollInterval      Duration `json:"poll_interval"`
	MetadataTimeout   Duration `json:"metadata_timeout"`
	Timeout           Duration `json:"timeout"`
	DeleteAfterImport bool     `json:"delete_after_import"`
}

// YouTube — настройки общего yt-dlp-исполнителя (youtube и soundcloud).
type YouTube struct {
	Bin          string   `json:"bin"`
	Args         []string `json:"args"`
	AudioFormat  string   `json:"audio_format"`
	AudioQuality string   `json:"audio_quality"`
	Format       string   `json:"format"`
	Proxy        string   `json:"proxy"`
	Timeout      Duration `json:"timeout"`
}

// Slskd — настройки slskd REST API.
type Slskd struct {
	URL             string   `json:"url"`
	APIKey          string   `json:"api_key"`
	APIKeyFile      string   `json:"api_key_file"`
	Username        string   `json:"username"`
	Password        string   `json:"password"`
	PasswordFile    string   `json:"password_file"`
	DownloadsDir    string   `json:"downloads_dir"`
	Mode            string   `json:"mode"` // auto | manual
	PollInterval    Duration `json:"poll_interval"`
	SearchTimeout   Duration `json:"search_timeout"`
	TransferTimeout Duration `json:"transfer_timeout"`
	RequestTimeout  Duration `json:"request_timeout"`
}

// HTTP — настройки http-исполнителя.
type HTTP struct {
	Timeout   Duration `json:"timeout"`
	UserAgent string   `json:"user_agent"`
}

// Verify — настройки проверки аудио.
type Verify struct {
	FFProbe             string   `json:"ffprobe"`
	FFmpeg              string   `json:"ffmpeg"`
	Flac                string   `json:"flac"`
	DurationToleranceMS int64    `json:"duration_tolerance_ms"`
	Timeout             Duration `json:"timeout"`
	IgnoreSHA256        bool     `json:"ignore_manifest_sha256"`
}

// Tagging — настройки записи метаданных и обложки в аудиофайл после проверки.
type Tagging struct {
	Enabled       bool     `json:"enabled"`
	FFmpeg        string   `json:"ffmpeg"`
	CoverMaxBytes int64    `json:"cover_max_bytes"`
	Timeout       Duration `json:"timeout"`
}

// Retry — настройки ретраев.
type Retry struct {
	MaxAttempts int      `json:"max_attempts"`
	BaseDelay   Duration `json:"base_delay"`
	MaxDelay    Duration `json:"max_delay"`
}

// Run — настройки фонового режима.
type Run struct {
	Interval Duration `json:"interval"`
}

// Log — настройки логирования.
type Log struct {
	Level  string `json:"level"`
	Format string `json:"format"` // json | text
}

// Default возвращает конфигурацию со значениями по умолчанию.
func Default() Config {
	return Config{
		MaxSizeBytes:      4 << 30,
		QualityPreference: QualityBest,
		QBT: QBT{
			Category:        "ponify",
			PollInterval:    Duration(2 * time.Second),
			MetadataTimeout: Duration(2 * time.Minute),
			Timeout:         Duration(30 * time.Minute),
		},
		YouTube: YouTube{
			Bin:          "yt-dlp",
			AudioFormat:  "opus",
			AudioQuality: "0",
			Format:       "bestaudio/best",
			Timeout:      Duration(15 * time.Minute),
		},
		Slskd: Slskd{
			Mode:            "auto",
			PollInterval:    Duration(1 * time.Second),
			SearchTimeout:   Duration(20 * time.Second),
			TransferTimeout: Duration(20 * time.Minute),
			RequestTimeout:  Duration(30 * time.Second),
		},
		HTTP: HTTP{
			Timeout:   Duration(30 * time.Minute),
			UserAgent: "ponify-fetcher/1",
		},
		Verify: Verify{
			FFProbe:             "ffprobe",
			FFmpeg:              "ffmpeg",
			Flac:                "flac",
			DurationToleranceMS: 3000,
			Timeout:             Duration(5 * time.Minute),
		},
		Tagging: Tagging{
			Enabled:       true,
			CoverMaxBytes: 5 << 20,
			Timeout:       Duration(60 * time.Second),
		},
		Retry: Retry{
			MaxAttempts: 3,
			BaseDelay:   Duration(1 * time.Minute),
			MaxDelay:    Duration(6 * time.Hour),
		},
		Run: Run{
			Interval: Duration(5 * time.Minute),
		},
		Log: Log{
			Level:  "info",
			Format: "json",
		},
	}
}

// DefaultPath возвращает путь к пользовательскому конфигу по умолчанию.
func DefaultPath() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "ponify", "fetcher.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "config.json"
	}
	return filepath.Join(home, ".config", "ponify", "fetcher.json")
}

// Load читает конфиг из path (или пути по умолчанию, если path пуст), затем применяет env.
// explicit=true означает, что отсутствие файла — ошибка.
func Load(path string, explicit bool) (Config, error) {
	cfg := Default()
	if path == "" {
		path = DefaultPath()
	}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if derr := dec.Decode(&cfg); derr != nil {
			if strings.Contains(derr.Error(), "unknown field") {
				return cfg, fmt.Errorf("конфиг %s: %s (проверьте имена полей: max_size_bytes теперь на верхнем уровне, а не в http)", path, derr.Error())
			}
			return cfg, fmt.Errorf("конфиг %s: %w", path, derr)
		}
		// Не допускаем «хвост» после JSON-объекта.
		var extra any
		if derr := dec.Decode(&extra); derr != io.EOF {
			return cfg, fmt.Errorf("конфиг %s: лишние данные после JSON-объекта", path)
		}
	case errors.Is(err, os.ErrNotExist) && !explicit:
		// Конфиг необязателен, если путь не задан явно.
	default:
		return cfg, fmt.Errorf("чтение конфига %s: %w", path, err)
	}
	if err := applyEnv(&cfg); err != nil {
		return cfg, err
	}
	if err := resolveFiles(&cfg); err != nil {
		return cfg, err
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func envOverride(dst *string, name string) {
	if v, ok := os.LookupEnv(name); ok {
		*dst = v
	}
}

func applyEnv(c *Config) error {
	envOverride(&c.QBT.URL, "PONIFY_QBT_URL")
	envOverride(&c.QBT.Username, "PONIFY_QBT_USERNAME")
	envOverride(&c.QBT.Password, "PONIFY_QBT_PASSWORD")
	envOverride(&c.QBT.PasswordFile, "PONIFY_QBT_PASSWORD_FILE")
	envOverride(&c.YouTube.Bin, "PONIFY_YOUTUBE_BIN")
	envOverride(&c.YouTube.Proxy, "PONIFY_YOUTUBE_PROXY")
	envOverride(&c.Slskd.URL, "PONIFY_SLSKD_URL")
	envOverride(&c.Slskd.APIKey, "PONIFY_SLSKD_API_KEY")
	envOverride(&c.Slskd.APIKeyFile, "PONIFY_SLSKD_API_KEY_FILE")
	envOverride(&c.Slskd.Username, "PONIFY_SLSKD_USERNAME")
	envOverride(&c.Slskd.Password, "PONIFY_SLSKD_PASSWORD")
	envOverride(&c.Slskd.PasswordFile, "PONIFY_SLSKD_PASSWORD_FILE")
	envOverride(&c.Slskd.DownloadsDir, "PONIFY_SLSKD_DOWNLOADS_DIR")
	envOverride(&c.Slskd.Mode, "PONIFY_SLSKD_MODE")
	envOverride(&c.Log.Level, "PONIFY_LOG_LEVEL")
	envOverride(&c.QualityPreference, "PONIFY_QUALITY_PREFERENCE")
	if v := os.Getenv("PONIFY_YOUTUBE_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("PONIFY_YOUTUBE_TIMEOUT: %w", err)
		}
		c.YouTube.Timeout = Duration(d)
	}
	return nil
}

func readSecretFile(path, what string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("чтение %s из %s: %w", what, path, err)
	}
	return strings.TrimSpace(string(data)), nil
}

func resolveFiles(c *Config) error {
	if c.QBT.Password == "" && c.QBT.PasswordFile != "" {
		v, err := readSecretFile(expandHome(c.QBT.PasswordFile), "qbt.password")
		if err != nil {
			return err
		}
		c.QBT.Password = v
	}
	if c.Slskd.APIKey == "" && c.Slskd.APIKeyFile != "" {
		v, err := readSecretFile(expandHome(c.Slskd.APIKeyFile), "slskd.api_key")
		if err != nil {
			return err
		}
		c.Slskd.APIKey = v
	}
	if c.Slskd.Password == "" && c.Slskd.PasswordFile != "" {
		v, err := readSecretFile(expandHome(c.Slskd.PasswordFile), "slskd.password")
		if err != nil {
			return err
		}
		c.Slskd.Password = v
	}
	if c.Slskd.DownloadsDir != "" {
		c.Slskd.DownloadsDir = expandHome(c.Slskd.DownloadsDir)
	}
	if c.QBT.PasswordFile != "" {
		c.QBT.PasswordFile = expandHome(c.QBT.PasswordFile)
	}
	if c.Slskd.APIKeyFile != "" {
		c.Slskd.APIKeyFile = expandHome(c.Slskd.APIKeyFile)
	}
	if c.Slskd.PasswordFile != "" {
		c.Slskd.PasswordFile = expandHome(c.Slskd.PasswordFile)
	}
	return nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// Validate проверяет корректность настроек.
func (c *Config) Validate() error {
	if c.Retry.MaxAttempts < 1 {
		return errors.New("retry.max_attempts должен быть >= 1")
	}
	if c.Retry.BaseDelay.D() <= 0 || c.Retry.MaxDelay.D() < c.Retry.BaseDelay.D() {
		return errors.New("retry.base_delay/max_delay заданы некорректно")
	}
	if c.Run.Interval.D() <= 0 {
		return errors.New("run.interval должен быть > 0")
	}
	if c.Verify.DurationToleranceMS < 0 {
		return errors.New("verify.duration_tolerance_ms не может быть отрицательным")
	}
	if c.Verify.Timeout.D() <= 0 {
		c.Verify.Timeout = Duration(5 * time.Minute)
	}
	if strings.TrimSpace(c.Tagging.FFmpeg) == "" {
		c.Tagging.FFmpeg = c.Verify.FFmpeg
		if strings.TrimSpace(c.Tagging.FFmpeg) == "" {
			c.Tagging.FFmpeg = "ffmpeg"
		}
	}
	if c.Tagging.CoverMaxBytes <= 0 {
		c.Tagging.CoverMaxBytes = 5 << 20
	}
	if c.Tagging.Timeout.D() <= 0 {
		c.Tagging.Timeout = Duration(60 * time.Second)
	}
	if c.QBT.PollInterval.D() <= 0 {
		c.QBT.PollInterval = Duration(2 * time.Second)
	}
	if c.QBT.MetadataTimeout.D() <= 0 {
		return errors.New("qbt.metadata_timeout должен быть > 0")
	}
	if c.QBT.Timeout.D() <= 0 {
		c.QBT.Timeout = Duration(30 * time.Minute)
	}
	if c.YouTube.Timeout.D() <= 0 {
		c.YouTube.Timeout = Duration(15 * time.Minute)
	}
	if c.YouTube.Bin == "" {
		c.YouTube.Bin = "yt-dlp"
	}
	if err := validateProxy(&c.YouTube); err != nil {
		return err
	}
	if c.HTTP.Timeout.D() <= 0 {
		c.HTTP.Timeout = Duration(30 * time.Minute)
	}
	if c.MaxSizeBytes <= 0 {
		c.MaxSizeBytes = 4 << 30
	}
	if c.Slskd.PollInterval.D() <= 0 {
		c.Slskd.PollInterval = Duration(1 * time.Second)
	}
	if c.Slskd.SearchTimeout.D() <= 0 {
		c.Slskd.SearchTimeout = Duration(20 * time.Second)
	}
	if c.Slskd.TransferTimeout.D() <= 0 {
		c.Slskd.TransferTimeout = Duration(20 * time.Minute)
	}
	if c.Slskd.RequestTimeout.D() <= 0 {
		c.Slskd.RequestTimeout = Duration(30 * time.Second)
	}
	mode := strings.ToLower(strings.TrimSpace(c.Slskd.Mode))
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "manual" {
		return fmt.Errorf("slskd.mode должен быть auto или manual, получено %q", c.Slskd.Mode)
	}
	c.Slskd.Mode = mode
	switch strings.ToLower(strings.TrimSpace(c.QualityPreference)) {
	case "", QualityBest:
		c.QualityPreference = QualityBest
	case QualityLossless:
		c.QualityPreference = QualityLossless
	case QualityLossy:
		c.QualityPreference = QualityLossy
	default:
		return fmt.Errorf("неизвестная политика качества quality_preference %q (допустимо: best, lossless, lossy)", c.QualityPreference)
	}
	switch strings.ToLower(c.Log.Level) {
	case "", "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("неизвестный log.level %q", c.Log.Level)
	}
	switch strings.ToLower(c.Log.Format) {
	case "", "json", "text":
	default:
		return fmt.Errorf("неизвестный log.format %q", c.Log.Format)
	}
	return nil
}

// validateProxy проверяет youtube.proxy. Значение и userinfo прокси никогда не попадают
// в текст ошибки (только факт/схема/отсутствие host).
func validateProxy(yt *YouTube) error {
	raw := strings.TrimSpace(yt.Proxy)
	if raw == "" {
		yt.Proxy = ""
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("youtube.proxy: некорректный URL прокси")
	}
	switch strings.ToLower(u.Scheme) {
	case "socks5", "socks5h", "http", "https":
	default:
		return errors.New("youtube.proxy: недопустимая схема (разрешены socks5, socks5h, http, https)")
	}
	if u.Hostname() == "" {
		return errors.New("youtube.proxy: не указан host")
	}
	yt.Proxy = raw
	return nil
}

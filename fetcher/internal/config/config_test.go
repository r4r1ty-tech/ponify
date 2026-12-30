package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// clearPonifyEnv делает тесты герметичными к внешним переменным PONIFY_*.
func clearPonifyEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "PONIFY_") {
			t.Setenv(name, "")
		}
	}
}

func TestDefaultPathUsesPonifyDir(t *testing.T) {
	clearPonifyEnv(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if got, want := DefaultPath(), filepath.Join(dir, "ponify", "fetcher.json"); got != want {
		t.Fatalf("DefaultPath(XDG_CONFIG_HOME)=%q, want %q", got, want)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", dir)
	if got, want := DefaultPath(), filepath.Join(dir, ".config", "ponify", "fetcher.json"); got != want {
		t.Fatalf("DefaultPath(HOME)=%q, want %q", got, want)
	}
}

func TestLoadDefaultsAndJSON(t *testing.T) {
	clearPonifyEnv(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load("", false)
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if cfg.QBT.Category != "ponify" || cfg.Retry.MaxAttempts != 3 || cfg.Verify.DurationToleranceMS != 3000 {
		t.Fatalf("неожиданные значения по умолчанию: %+v", cfg)
	}
	if cfg.QBT.MetadataTimeout.D() != 2*time.Minute {
		t.Fatalf("metadata_timeout по умолчанию = %v", cfg.QBT.MetadataTimeout.D())
	}
	if cfg.Run.Interval.D() != 5*time.Minute {
		t.Fatalf("interval = %v", cfg.Run.Interval.D())
	}

	path := filepath.Join(dir, "config.json")
	content := `{
	  "qbt": {"url": "http://127.0.0.1:8080", "username": "admin", "password_file": "` + strings.ReplaceAll(filepath.Join(dir, "qbt.pass"), "\\", "\\\\") + `", "timeout": "45s", "poll_interval": 0.05, "metadata_timeout": "90s"},
	  "retry": {"max_attempts": 2, "base_delay": "10ms", "max_delay": "1m"},
	  "run": {"interval": 30},
	  "verify": {"duration_tolerance_ms": 2500},
	  "slskd": {"mode": "manual"},
	  "log": {"level": "debug", "format": "text"}
	}`
	passPath := filepath.Join(dir, "qbt.pass")
	if err := os.WriteFile(passPath, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path, true)
	if err != nil {
		t.Fatalf("Load file: %v", err)
	}
	if cfg.QBT.Password != "from-file" {
		t.Fatalf("password из файла не прочитан: %q", cfg.QBT.Password)
	}
	if cfg.QBT.Timeout.D() != 45*time.Second || cfg.QBT.PollInterval.D() != 50*time.Millisecond || cfg.QBT.MetadataTimeout.D() != 90*time.Second {
		t.Fatalf("длительности qbt: %v %v %v", cfg.QBT.Timeout.D(), cfg.QBT.PollInterval.D(), cfg.QBT.MetadataTimeout.D())
	}
	if cfg.Retry.MaxAttempts != 2 || cfg.Retry.BaseDelay.D() != 10*time.Millisecond {
		t.Fatalf("retry: %+v", cfg.Retry)
	}
	if cfg.Run.Interval.D() != 30*time.Second {
		t.Fatalf("run.interval: %v", cfg.Run.Interval.D())
	}
	if cfg.Slskd.Mode != "manual" || cfg.Log.Level != "debug" || cfg.Log.Format != "text" {
		t.Fatalf("cfg: %+v", cfg)
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	clearPonifyEnv(t)
	dir := t.TempDir()
	passFile := filepath.Join(dir, "pass")
	if err := os.WriteFile(passFile, []byte("envpass\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PONIFY_QBT_URL", "http://qbt:8080")
	t.Setenv("PONIFY_QBT_USERNAME", "user1")
	t.Setenv("PONIFY_QBT_PASSWORD", "")
	t.Setenv("PONIFY_QBT_PASSWORD_FILE", passFile)
	t.Setenv("PONIFY_SLSKD_URL", "http://slskd:5030")
	t.Setenv("PONIFY_SLSKD_API_KEY", "key123")
	t.Setenv("PONIFY_SLSKD_MODE", "auto")
	t.Setenv("PONIFY_LOG_LEVEL", "warn")
	t.Setenv("PONIFY_YOUTUBE_TIMEOUT", "2m")
	t.Setenv("PONIFY_YOUTUBE_PROXY", "socks5://user:secretpass@127.0.0.1:1080")
	cfg, err := Load("", false)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.QBT.URL != "http://qbt:8080" || cfg.QBT.Username != "user1" || cfg.QBT.Password != "envpass" {
		t.Fatalf("qbt env: %+v", cfg.QBT)
	}
	if cfg.Slskd.URL != "http://slskd:5030" || cfg.Slskd.APIKey != "key123" {
		t.Fatalf("slskd env: %+v", cfg.Slskd)
	}
	if cfg.Log.Level != "warn" || cfg.YouTube.Timeout.D() != 2*time.Minute {
		t.Fatalf("env: %+v %+v", cfg.Log, cfg.YouTube)
	}
	if cfg.YouTube.Proxy != "socks5://user:secretpass@127.0.0.1:1080" {
		t.Fatalf("proxy env не применён: %q", cfg.YouTube.Proxy)
	}
}

func TestLoadErrors(t *testing.T) {
	clearPonifyEnv(t)
	if _, err := Load(filepath.Join(t.TempDir(), "missing.json"), true); err == nil {
		t.Fatal("ожидалась ошибка отсутствующего явного конфига")
	}
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"retry":{"max_attempts":0}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad, true); err == nil {
		t.Fatal("ожидалась ошибка валидации max_attempts")
	}
	if err := os.WriteFile(bad, []byte(`{"qbt":{"timeout":"not-a-duration"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad, true); err == nil {
		t.Fatal("ожидалась ошибка парсинга duration")
	}
	if err := os.WriteFile(bad, []byte(`{"slskd":{"mode":"weird"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad, true); err == nil {
		t.Fatal("ожидалась ошибка режима slskd")
	}
}

func TestDurationJSON(t *testing.T) {
	var d Duration
	if err := d.UnmarshalJSON([]byte(`"1m30s"`)); err != nil || d.D() != 90*time.Second {
		t.Fatalf("string duration: %v %v", d.D(), err)
	}
	if err := d.UnmarshalJSON([]byte(`12`)); err != nil || d.D() != 12*time.Second {
		t.Fatalf("number duration: %v %v", d.D(), err)
	}
	data, err := d.MarshalJSON()
	if err != nil || string(data) != `"12s"` {
		t.Fatalf("marshal: %s %v", data, err)
	}
}

func TestMaxSizeAndRequestTimeout(t *testing.T) {
	clearPonifyEnv(t)
	def := Default()
	if def.MaxSizeBytes != 4<<30 || def.Slskd.RequestTimeout.D() != 30*time.Second {
		t.Fatalf("дефолты: max_size=%d req_timeout=%v", def.MaxSizeBytes, def.Slskd.RequestTimeout.D())
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"max_size_bytes": 12345, "slskd": {"request_timeout": "2s"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxSizeBytes != 12345 || cfg.Slskd.RequestTimeout.D() != 2*time.Second {
		t.Fatalf("cfg: max_size=%d req_timeout=%v", cfg.MaxSizeBytes, cfg.Slskd.RequestTimeout.D())
	}
}

func TestMetadataTimeoutValidation(t *testing.T) {
	clearPonifyEnv(t)
	def := Default()
	if def.QBT.MetadataTimeout.D() != 2*time.Minute {
		t.Fatalf("дефолтный metadata_timeout = %v", def.QBT.MetadataTimeout.D())
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"qbt":{"metadata_timeout":"90s"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, true)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.QBT.MetadataTimeout.D() != 90*time.Second {
		t.Fatalf("metadata_timeout = %v", cfg.QBT.MetadataTimeout.D())
	}
	for _, bad := range []string{`{"qbt":{"metadata_timeout":"0s"}}`, `{"qbt":{"metadata_timeout":"-1s"}}`, `{"qbt":{"metadata_timeout":0}}`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, true); err == nil || !strings.Contains(err.Error(), "metadata_timeout") {
			t.Fatalf("ожидалась ошибка metadata_timeout для %s, получено %v", bad, err)
		}
	}
}

func TestYouTubeProxyValidationAndNoSecretInErrors(t *testing.T) {
	clearPonifyEnv(t)
	const secret = "SECRET_PROXY_PASSWORD_42"
	valid := []string{
		"socks5://127.0.0.1:1080",
		"socks5h://user:" + secret + "@127.0.0.1:1080",
		"http://user:" + secret + "@proxy.local:8080",
		"https://proxy.local:443",
		"  socks5://127.0.0.1:9050  ",
	}
	for _, p := range valid {
		cfg := Default()
		cfg.YouTube.Proxy = p
		if err := cfg.Validate(); err != nil {
			t.Fatalf("валидный proxy %q отклонён: %v", p, err)
		}
	}
	invalid := []string{
		"ftp://user:" + secret + "@proxy.local:21",
		"socks4://127.0.0.1:1080",
		"socks5://",
		"http://:8080",
		"http://user:" + secret + "@proxy.local:badport",
		"://bad",
		"not a url " + secret,
	}
	for _, p := range invalid {
		cfg := Default()
		cfg.YouTube.Proxy = p
		err := cfg.Validate()
		if err == nil {
			t.Fatalf("невалидный proxy %q должен отклоняться", p)
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), p) {
			t.Fatalf("значение прокси попало в ошибку: %v", err)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"youtube":{"proxy":"ftp://user:`+secret+`@proxy.local:21"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, true); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("ошибка Load не должна содержать пароль прокси: %v", err)
	}
	// Валидный proxy из JSON.
	if err := os.WriteFile(path, []byte(`{"youtube":{"proxy":"socks5h://user:`+secret+`@127.0.0.1:1080"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, true)
	if err != nil {
		t.Fatalf("Load proxy: %v", err)
	}
	if cfg.YouTube.Proxy != "socks5h://user:"+secret+"@127.0.0.1:1080" {
		t.Fatalf("proxy из JSON не прочитан: %q", cfg.YouTube.Proxy)
	}
}

func TestUnknownConfigFieldsRejected(t *testing.T) {
	clearPonifyEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"http":{"max_size_bytes": 100}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path, true)
	if err == nil {
		t.Fatal("ожидалась ошибка неизвестного поля http.max_size_bytes")
	}
	if !strings.Contains(err.Error(), "unknown field") || !strings.Contains(err.Error(), "max_size_bytes") || !strings.Contains(err.Error(), "верхнем уровне") {
		t.Fatalf("непонятная ошибка: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"unknown_top": 1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, true); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("ожидалась ошибка неизвестного поля: %v", err)
	}
}

func TestTaggingDefaultsAndOverrides(t *testing.T) {
	clearPonifyEnv(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load("", false)
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if !cfg.Tagging.Enabled || cfg.Tagging.CoverMaxBytes != 5<<20 || cfg.Tagging.Timeout.D() != 60*time.Second || cfg.Tagging.FFmpeg != "ffmpeg" {
		t.Fatalf("tagging defaults: %+v", cfg.Tagging)
	}
	path := filepath.Join(dir, "config.json")
	content := `{"tagging":{"enabled":false,"ffmpeg":"/opt/bin/ffmpeg","cover_max_bytes":12345,"timeout":"15s"}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path, true)
	if err != nil {
		t.Fatalf("Load tagging config: %v", err)
	}
	if cfg.Tagging.Enabled || cfg.Tagging.FFmpeg != "/opt/bin/ffmpeg" || cfg.Tagging.CoverMaxBytes != 12345 || cfg.Tagging.Timeout.D() != 15*time.Second {
		t.Fatalf("tagging override: %+v", cfg.Tagging)
	}
}

func TestQualityPreferenceValidation(t *testing.T) {
	clearPonifyEnv(t)
	cfg := Default()
	if cfg.QualityPreference != QualityBest {
		t.Fatalf("default quality_preference=%q, want %q", cfg.QualityPreference, QualityBest)
	}
	for _, q := range []string{"best", "LOSSLESS", "lossy", ""} {
		c := Default()
		c.QualityPreference = q
		if err := c.Validate(); err != nil {
			t.Fatalf("Validate(%q): %v", q, err)
		}
	}
	bad := Default()
	bad.QualityPreference = "ultra"
	if err := bad.Validate(); err == nil {
		t.Fatal("ожидалась ошибка некорректного quality_preference")
	}
}

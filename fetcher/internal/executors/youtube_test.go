package executors

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

func writeFakeYTDLP(t *testing.T, body string) string {
	t.Helper()
	bin := t.TempDir()
	p := filepath.Join(bin, "yt-dlp")
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

func TestYouTubeFetchArgsAndOutput(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	t.Setenv("FAKE_YT_ARGS", argsFile)
	writeFakeYTDLP(t, `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_YT_ARGS"
out=""
prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  prev="$a"
done
dir=$(dirname "$out")
mkdir -p "$dir"
echo "fake-audio" > "$dir/abc123.opus"
echo "$dir/abc123.opus"
`)
	cfg := config.Default().YouTube
	y := NewYouTube(cfg, nil)
	work := t.TempDir()
	tr := model.Track{ISRC: "T1", Title: "Song"}
	res, err := y.Fetch(context.Background(), tr, model.Recipe{Type: "youtube", VideoID: "abc123"}, work, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.SourceType != "youtube" || !strings.HasSuffix(res.Path, "abc123.opus") {
		t.Fatalf("res=%+v", res)
	}
	data, _ := os.ReadFile(argsFile)
	args := string(data)
	for _, want := range []string{
		"-x\n", "--audio-format\nopus\n", "--audio-quality\n0\n", "--no-playlist\n",
		"-f\nbestaudio/best\n", "-o\n", "--\nhttps://www.youtube.com/watch?v=abc123\n",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("в аргументах yt-dlp нет %q:\n%s", want, args)
		}
	}
}

func TestYouTubeRecipeQualityOverride(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	t.Setenv("FAKE_YT_ARGS", argsFile)
	writeFakeYTDLP(t, `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_YT_ARGS"
out=""
prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  prev="$a"
done
dir=$(dirname "$out")
mkdir -p "$dir"
echo "x" > "$dir/v.mp3"
echo "$dir/v.mp3"
`)
	y := NewYouTube(config.Default().YouTube, nil)
	_, err := y.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "youtube", URL: "https://youtu.be/v", Quality: "mp3_320"}, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	args, _ := os.ReadFile(argsFile)
	if !strings.Contains(string(args), "--audio-format\nmp3\n") || !strings.Contains(string(args), "--audio-quality\n320K\n") {
		t.Fatalf("качество из рецепта не применено:\n%s", args)
	}
}

func TestYouTubeErrors(t *testing.T) {
	t.Run("нет url/video_id/query", func(t *testing.T) {
		y := NewYouTube(config.Default().YouTube, nil)
		if _, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{Type: "youtube"}, t.TempDir(), nil); err == nil {
			t.Fatal("ожидалась ошибка")
		}
	})
	t.Run("yt-dlp не найден", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		cfg := config.Default().YouTube
		cfg.Bin = "yt-dlp-missing-binary"
		y := NewYouTube(cfg, nil)
		_, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x"}, t.TempDir(), nil)
		if err == nil || !strings.Contains(err.Error(), "не найден") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("yt-dlp падает и маскирует секреты", func(t *testing.T) {
		writeFakeYTDLP(t, "#!/bin/sh\necho 'ERROR https://example.org/v?token=SECRETCOOKIE Cookie: SID=SECRETCOOKIE' >&2\nexit 1\n")
		y := NewYouTube(config.Default().YouTube, nil)
		_, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x"}, t.TempDir(), nil)
		if err == nil || !strings.Contains(err.Error(), "yt-dlp завершился") {
			t.Fatalf("err=%v", err)
		}
		if strings.Contains(err.Error(), "SECRETCOOKIE") {
			t.Fatalf("секрет в ошибке: %v", err)
		}
		if !strings.Contains(err.Error(), "https://example.org/v") {
			t.Fatalf("санитизированный URL потерян: %v", err)
		}
	})
	t.Run("yt-dlp не создал файл", func(t *testing.T) {
		writeFakeYTDLP(t, "#!/bin/sh\nexit 0\n")
		y := NewYouTube(config.Default().YouTube, nil)
		if _, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x"}, t.TempDir(), nil); err == nil {
			t.Fatal("ожидалась ошибка отсутствия файла")
		}
	})
	t.Run("таймаут", func(t *testing.T) {
		writeFakeYTDLP(t, "#!/bin/sh\nsleep 2\n")
		cfg := config.Default().YouTube
		cfg.Timeout = config.Duration(100 * time.Millisecond)
		y := NewYouTube(cfg, nil)
		start := time.Now()
		_, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x"}, t.TempDir(), nil)
		if err == nil || !strings.Contains(err.Error(), "таймаут") {
			t.Fatalf("err=%v", err)
		}
		if time.Since(start) > 2*time.Second {
			t.Fatalf("таймаут не сработал: %s", time.Since(start))
		}
	})
}

func TestResolveYTQuality(t *testing.T) {
	cases := []struct{ rq, wantF, wantQ string }{
		{"", "opus", "0"},
		{"opus_128", "opus", "128K"},
		{"mp3_320", "mp3", "320K"},
		{"192K", "opus", "192K"},
		{"opus_0", "opus", "0"},
		{"flac_16_44100", "flac", "0"},
	}
	for _, tc := range cases {
		f, q := resolveYTQuality("opus", "0", tc.rq)
		if f != tc.wantF || q != tc.wantQ {
			t.Errorf("resolveYTQuality(%q) = %q,%q; want %q,%q", tc.rq, f, q, tc.wantF, tc.wantQ)
		}
	}
}

func TestParseQuality(t *testing.T) {
	cases := []struct{ raw, codec, br string }{
		{"opus_128", "opus", "128K"},
		{"mp3_320", "mp3", "320K"},
		{"flac_16_44100", "flac", ""},
		{"flac_16", "flac", ""},
		{"aac_256", "aac", "256K"},
		{"192K", "", "192K"},
		{"128", "", "128K"},
		{"0", "", "0"},
		{"opus_0", "opus", "0"},
		{"", "", ""},
	}
	for _, tc := range cases {
		c, b := parseQuality(tc.raw)
		if c != tc.codec || b != tc.br {
			t.Errorf("parseQuality(%q)=(%q,%q), want (%q,%q)", tc.raw, c, b, tc.codec, tc.br)
		}
	}
	for _, q := range []string{"flac", "flac_16_44100", "wav_16", "wave_16", "alac", "aiff", "ape", "wv", "wavpack"} {
		if !RecipePromisesLossless(q) {
			t.Errorf("RecipePromisesLossless(%q)=false", q)
		}
	}
	for _, q := range []string{"", "opus_128", "mp3_320", "192K", "aac"} {
		if RecipePromisesLossless(q) {
			t.Errorf("RecipePromisesLossless(%q)=true", q)
		}
	}
	for _, f := range []string{"flac", "WAVE", ".flac", "wavpack"} {
		if !IsLosslessFormat(f) {
			t.Errorf("IsLosslessFormat(%q)=false", f)
		}
	}
	if IsLosslessFormat("opus") {
		t.Error("opus не lossless")
	}
}

func TestYouTubeRejectsLosslessAndInjectedURL(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "called")
	bin := t.TempDir()
	script := "#!/bin/sh\necho called > " + marker + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	y := NewYouTube(config.Default().YouTube, nil)
	for _, q := range []string{"flac", "flac_16_44100", "wav_16"} {
		_, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x", Quality: q}, t.TempDir(), nil)
		if !model.IsManual(err) {
			t.Fatalf("quality=%q: ожидалась manual-ошибка запрета lossless, получено %v", q, err)
		}
	}
	cfgFlac := config.Default().YouTube
	cfgFlac.AudioFormat = "flac"
	yBad := NewYouTube(cfgFlac, nil)
	if _, err := yBad.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x"}, t.TempDir(), nil); !model.IsManual(err) {
		t.Fatalf("config flac: ожидалась manual-ошибка, получено %v", err)
	}
	// B4: target не может быть флагом yt-dlp.
	for _, u := range []string{"--exec=touch /tmp/pwned", "--config-location=/tmp/x", "ftp://example.org/x"} {
		if _, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{URL: u}, t.TempDir(), nil); err == nil {
			t.Fatalf("URL %q должен быть отклонён", u)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("yt-dlp не должен был запускаться до валидации: %v", err)
	}
	// ytsearch разрешён.
	if _, err := youtubeURL(model.Recipe{URL: "ytsearch1:artist track"}); err != nil {
		t.Fatalf("ytsearch должен разрешаться: %v", err)
	}
	if _, err := youtubeURL(model.Recipe{URL: "https://www.youtube.com/watch?v=abc"}); err != nil {
		t.Fatalf("https должен разрешаться: %v", err)
	}
	if _, err := youtubeURL(model.Recipe{URL: "HTTPS://www.youtube.com/watch?v=abc"}); err != nil {
		t.Fatalf("HTTPS должен разрешаться: %v", err)
	}
	if _, err := soundcloudURL(model.Recipe{URL: "HTTPS://soundcloud.com/artist/track"}); err != nil {
		t.Fatalf("HTTPS для soundcloud должен разрешаться: %v", err)
	}
}

func TestYouTubeNegativeQualityRejected(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "called")
	bin := t.TempDir()
	script := "#!/bin/sh\necho called > " + marker + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	y := NewYouTube(config.Default().YouTube, nil)
	for _, q := range []string{"-1", "opus_-1", "opus_-128", "-128K", "mp3_-320"} {
		_, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x", Quality: q}, t.TempDir(), nil)
		if !model.IsManual(err) {
			t.Fatalf("quality=%q: ожидалась manual-ошибка, получено %v", q, err)
		}
	}
	cfgNeg := config.Default().YouTube
	cfgNeg.AudioQuality = "-1"
	yNeg := NewYouTube(cfgNeg, nil)
	if _, err := yNeg.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x"}, t.TempDir(), nil); !model.IsManual(err) {
		t.Fatalf("config AudioQuality=-1: ожидалась manual-ошибка, получено %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("yt-dlp не должен запускаться с отрицательным quality: %v", err)
	}
	for _, q := range []string{"-1", "opus_-1", "-128K"} {
		if c, b := parseQuality(q); c != "" || b != "" {
			t.Errorf("parseQuality(%q)=(%q,%q), want empty", q, c, b)
		}
	}
}

func TestYouTubeProxyArgAndNoSecretInLogsOrErrors(t *testing.T) {
	const proxyPass = "SECRET_PROXY_PASS_77"
	const proxyURL = "socks5://user:" + proxyPass + "@127.0.0.1:1080"
	t.Run("успешный запуск: --proxy до --, args сохранены, лог без секрета", func(t *testing.T) {
		argsFile := filepath.Join(t.TempDir(), "args.txt")
		t.Setenv("FAKE_YT_ARGS", argsFile)
		writeFakeYTDLP(t, `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_YT_ARGS"
out=""
prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  prev="$a"
done
dir=$(dirname "$out")
mkdir -p "$dir"
echo "audio" > "$dir/v.opus"
echo "$dir/v.opus"
`)
		var logBuf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		cfg := config.Default().YouTube
		cfg.Proxy = proxyURL
		cfg.Args = []string{"--no-warnings"}
		y := NewYouTube(cfg, log)
		res, err := y.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "youtube", VideoID: "v"}, t.TempDir(), nil)
		if err != nil || res.SourceType != "youtube" {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		argsBytes, _ := os.ReadFile(argsFile)
		args := string(argsBytes)
		wantSeq := "--proxy\n" + proxyURL + "\n--no-warnings\n--\nhttps://www.youtube.com/watch?v=v\n"
		if !strings.Contains(args, wantSeq) {
			t.Fatalf("ожидалась последовательность --proxy и пользовательских args до --:\n%s\nwant contains:\n%s", args, wantSeq)
		}
		if idxProxy, idxSep := strings.Index(args, "--proxy\n"), strings.Index(args, "\n--\n"); idxProxy < 0 || idxSep < 0 || idxProxy > idxSep {
			t.Fatalf("--proxy должен быть до --:\n%s", args)
		}
		logs := logBuf.String()
		if strings.Contains(logs, proxyPass) || strings.Contains(logs, proxyURL) {
			t.Fatalf("значение прокси попало в лог: %s", logs)
		}
		if !strings.Contains(logs, `"proxy":"on"`) {
			t.Fatalf("в логе должен быть только признак proxy=on: %s", logs)
		}
	})
	t.Run("ошибка yt-dlp маскирует прокси и пароль", func(t *testing.T) {
		writeFakeYTDLP(t, "#!/bin/sh\necho 'ERROR proxy "+proxyURL+" failed for user:"+proxyPass+"' >&2\nexit 1\n")
		var logBuf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		cfg := config.Default().YouTube
		cfg.Proxy = proxyURL
		y := NewYouTube(cfg, log)
		_, err := y.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "youtube", VideoID: "v"}, t.TempDir(), nil)
		if err == nil || !strings.Contains(err.Error(), "yt-dlp завершился") {
			t.Fatalf("ожидалась ошибка yt-dlp: %v", err)
		}
		if strings.Contains(err.Error(), proxyPass) || strings.Contains(err.Error(), proxyURL) {
			t.Fatalf("секрет прокси в ошибке: %v", err)
		}
		if strings.Contains(logBuf.String(), proxyPass) || strings.Contains(logBuf.String(), proxyURL) {
			t.Fatalf("секрет прокси в логе: %s", logBuf.String())
		}
	})
	t.Run("пустой proxy: без --proxy, proxy=off", func(t *testing.T) {
		argsFile := filepath.Join(t.TempDir(), "args.txt")
		t.Setenv("FAKE_YT_ARGS", argsFile)
		writeFakeYTDLP(t, `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_YT_ARGS"
out=""
prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  prev="$a"
done
dir=$(dirname "$out")
mkdir -p "$dir"
echo "audio" > "$dir/v.opus"
echo "$dir/v.opus"
`)
		var logBuf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		y := NewYouTube(config.Default().YouTube, log)
		if _, err := y.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "youtube", VideoID: "v"}, t.TempDir(), nil); err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		argsBytes, _ := os.ReadFile(argsFile)
		if strings.Contains(string(argsBytes), "--proxy") {
			t.Fatalf("без proxy не должно быть --proxy:\n%s", argsBytes)
		}
		if !strings.Contains(logBuf.String(), `"proxy":"off"`) {
			t.Fatalf("в логе должен быть proxy=off: %s", logBuf.String())
		}
	})
}

func TestYouTubeCleansWorkdirBeforeRun(t *testing.T) {
	t.Run("старый файл не используется как fallback", func(t *testing.T) {
		// yt-dlp «успешно» завершается, но ничего не создаёт.
		writeFakeYTDLP(t, "#!/bin/sh\nexit 0\n")
		work := t.TempDir()
		if err := os.WriteFile(filepath.Join(work, "old.mp3"), []byte("stale-audio"), 0o644); err != nil {
			t.Fatal(err)
		}
		y := NewYouTube(config.Default().YouTube, nil)
		if _, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x"}, work, nil); err == nil || !strings.Contains(err.Error(), "не создал аудиофайл") {
			t.Fatalf("старый файл не должен подбираться: %v", err)
		}
		if _, err := os.Stat(filepath.Join(work, "old.mp3")); !os.IsNotExist(err) {
			t.Fatalf("workdir должен быть очищен перед запуском: %v", err)
		}
	})
	t.Run("старый файл удаляется при успешном запуске", func(t *testing.T) {
		argsFile := filepath.Join(t.TempDir(), "args.txt")
		t.Setenv("FAKE_YT_ARGS", argsFile)
		writeFakeYTDLP(t, `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_YT_ARGS"
out=""
prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  prev="$a"
done
dir=$(dirname "$out")
mkdir -p "$dir"
echo "new" > "$dir/new.opus"
echo "$dir/new.opus"
`)
		work := t.TempDir()
		if err := os.WriteFile(filepath.Join(work, "old.mp3"), []byte("stale-audio"), 0o644); err != nil {
			t.Fatal(err)
		}
		y := NewYouTube(config.Default().YouTube, nil)
		res, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{VideoID: "x"}, work, nil)
		if err != nil || !strings.HasSuffix(res.Path, "new.opus") {
			t.Fatalf("res=%+v err=%v", res, err)
		}
		if _, err := os.Stat(filepath.Join(work, "old.mp3")); !os.IsNotExist(err) {
			t.Fatalf("старый файл не удалён: %v", err)
		}
	})
}

func TestYouTubeStallTimeout(t *testing.T) {
	writeFakeYTDLP(t, "#!/bin/sh\nsleep 2\n")
	cfg := config.Default().YouTube
	cfg.Timeout = config.Duration(5 * time.Second)
	y := NewYouTube(cfg, nil)
	y.StallTimeout = 80 * time.Millisecond
	start := time.Now()
	_, err := y.Fetch(context.Background(), model.Track{ISRC: "YTSTALL"}, model.Recipe{VideoID: "x"}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "stall") {
		t.Fatalf("ожидалась stall-ошибка, получено: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("stall-таймаут сработал слишком поздно: %s", time.Since(start))
	}
}

package executors

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

func TestSoundCloudFetchArgsURLAndQuery(t *testing.T) {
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
echo "fake-audio" > "$dir/sc.opus"
echo "$dir/sc.opus"
`)
	cfg := config.Default().YouTube
	cfg.Proxy = "socks5://127.0.0.1:1080"
	cfg.Args = []string{"--no-warnings"}
	y := NewYouTube(cfg, nil)
	work := t.TempDir()
	res, err := y.Fetch(context.Background(), model.Track{ISRC: "SC1", Title: "Track"},
		model.Recipe{Type: "soundcloud", URL: "https://soundcloud.com/artist/track?si=abc"}, work, nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.SourceType != "soundcloud" || !strings.HasSuffix(res.Path, "sc.opus") {
		t.Fatalf("res=%+v", res)
	}
	data, _ := os.ReadFile(argsFile)
	args := string(data)
	for _, want := range []string{
		"--audio-format\nopus\n", "--audio-quality\n0\n", "--proxy\nsocks5://127.0.0.1:1080\n",
		"--no-warnings\n--\nhttps://soundcloud.com/artist/track?si=abc\n",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("в аргументах yt-dlp нет %q:\n%s", want, args)
		}
	}
	// query → scsearch1:<query>.
	if _, err := y.Fetch(context.Background(), model.Track{Title: "Track"},
		model.Recipe{Type: "soundcloud", Query: "Artist - Track"}, t.TempDir(), nil); err != nil {
		t.Fatalf("Fetch query: %v", err)
	}
	data, _ = os.ReadFile(argsFile)
	if !strings.Contains(string(data), "--\nscsearch1:Artist - Track\n") {
		t.Fatalf("query должен превращаться в scsearch1:\n%s", data)
	}
	for _, raw := range []string{
		"https://soundcloud.com/artist/track",
		"https://m.soundcloud.com/artist/track",
		"https://on.soundcloud.com/abc",
		"http://soundcloud.com/artist/track",
		"scsearch1:artist track",
	} {
		if _, err := soundcloudURL(model.Recipe{URL: raw}); err != nil {
			t.Errorf("soundcloudURL(%q) = %v", raw, err)
		}
	}
}

func TestSoundCloudValidationRejectsBadURLs(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "called")
	bin := t.TempDir()
	script := "#!/bin/sh\necho called > " + marker + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	y := NewYouTube(config.Default().YouTube, nil)
	badURLs := []string{
		"https://example.com/artist/track",
		"https://soundcloud.com.evil.com/artist/track",
		"https://evilsoundcloud.com/artist/track",
		"ftp://soundcloud.com/artist/track",
		"https://soundcloud.com/",
		"--exec=touch /tmp/pwned",
		"--config-location=/tmp/x",
		"ytsearch1:artist track",
	}
	for _, u := range badURLs {
		_, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{Type: "soundcloud", URL: u}, t.TempDir(), nil)
		if err == nil {
			t.Fatalf("URL %q должен быть отклонён", u)
		}
	}
	if _, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{Type: "soundcloud", VideoID: "v"}, t.TempDir(), nil); err == nil {
		t.Fatal("soundcloud-рецепт без url/query должен отклоняться")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("yt-dlp не должен запускаться до валидации: %v", err)
	}
}

func TestSoundCloudRejectsLosslessAndNegativeQuality(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "called")
	bin := t.TempDir()
	script := "#!/bin/sh\necho called > " + marker + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	y := NewYouTube(config.Default().YouTube, nil)
	for _, q := range []string{"flac", "flac_16_44100", "wav_16", "wave_16", "alac", "aiff", "ape", "wv", "wavpack"} {
		_, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{Type: "soundcloud", Query: "q", Quality: q}, t.TempDir(), nil)
		if !model.IsManual(err) {
			t.Fatalf("quality=%q: ожидалась manual-ошибка запрета lossless, получено %v", q, err)
		}
	}
	cfgFlac := config.Default().YouTube
	cfgFlac.AudioFormat = "flac"
	if _, err := NewYouTube(cfgFlac, nil).Fetch(context.Background(), model.Track{}, model.Recipe{Type: "soundcloud", Query: "q"}, t.TempDir(), nil); !model.IsManual(err) {
		t.Fatalf("config flac: ожидалась manual-ошибка, получено %v", err)
	}
	for _, q := range []string{"-1", "opus_-1", "-128K"} {
		_, err := y.Fetch(context.Background(), model.Track{}, model.Recipe{Type: "soundcloud", Query: "q", Quality: q}, t.TempDir(), nil)
		if !model.IsManual(err) {
			t.Fatalf("quality=%q: ожидалась manual-ошибка, получено %v", q, err)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("yt-dlp не должен запускаться до валидации lossless/quality: %v", err)
	}
}

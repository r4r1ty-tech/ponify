package verify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

// fakeTools создаёт исполняемые скрипты ffprobe/ffmpeg/flac в отдельном каталоге и кладёт его в PATH.
// ffprobe печатает содержимое файла из env FAKE_FFPROBE_JSON (или jsonPath).
func fakeTools(t *testing.T, ffprobeJSON string, extra string) string {
	t.Helper()
	bin := t.TempDir()
	jsonPath := filepath.Join(bin, "ffprobe.json")
	if err := os.WriteFile(jsonPath, []byte(ffprobeJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_FFPROBE_JSON", jsonPath)
	t.Setenv("FAKE_CALL_LOG", filepath.Join(bin, "calls.log"))
	writeScript(t, bin, "ffprobe", "#!/bin/sh\necho \"ffprobe $*\" >> \"$FAKE_CALL_LOG\"\ncat \"$FAKE_FFPROBE_JSON\"\n")
	writeScript(t, bin, "ffmpeg", "#!/bin/sh\necho \"ffmpeg $*\" >> \"$FAKE_CALL_LOG\"\n"+extra+"\nexit 0\n")
	writeScript(t, bin, "flac", "#!/bin/sh\necho \"flac $*\" >> \"$FAKE_CALL_LOG\"\n"+extra+"\nexit 0\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin
}

func writeScript(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func makeFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sample.flac")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

const flacJSON = `{"streams":[{"codec_type":"audio","codec_name":"flac","sample_rate":"44100","channels":2,"bits_per_sample":16,"duration":"125.434"}],"format":{"format_name":"flac","duration":"125.434"}}`

func TestVerifySuccessFLAC(t *testing.T) {
	bin := fakeTools(t, flacJSON, "")
	path := makeFile(t, "fake-flac-data")
	v := New(config.Default().Verify, nil)
	tr := model.Track{Title: "T", DurationMS: 125434, Format: "flac"}
	info, err := v.Verify(context.Background(), tr, path)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if info.Codec != "flac" || info.Format != "flac" || info.SampleRate != 44100 || info.Channels != 2 ||
		info.Bits != 16 || info.DurationMS != 125434 || info.Lossy || info.SHA256 != sha("fake-flac-data") ||
		info.SizeBytes != int64(len("fake-flac-data")) {
		t.Fatalf("info=%+v", info)
	}
	calls, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
	cs := string(calls)
	if !strings.Contains(cs, "flac -t "+path) {
		t.Fatalf("flac -t не вызван: %s", cs)
	}
	if !strings.Contains(cs, "ffmpeg -v error -i "+path+" -f null -") {
		t.Fatalf("ffmpeg decode не вызван: %s", cs)
	}
}

func TestVerifyDurationTolerance(t *testing.T) {
	fakeTools(t, flacJSON, "")
	path := makeFile(t, "data")
	v := New(config.Default().Verify, nil)
	// ровно +3000 мс — допустимо
	if _, err := v.Verify(context.Background(), model.Track{DurationMS: 128434}, path); err != nil {
		t.Fatalf("+3000 мс должно проходить: %v", err)
	}
	// +3001 мс — ошибка
	if _, err := v.Verify(context.Background(), model.Track{DurationMS: 128435}, path); err == nil {
		t.Fatal("+3001 мс должно падать")
	}
	// -3001 мс — ошибка
	if _, err := v.Verify(context.Background(), model.Track{DurationMS: 122433}, path); err == nil {
		t.Fatal("-3001 мс должно падать")
	}
}

func TestVerifyNonFLACSkipsFlacTool(t *testing.T) {
	mp3JSON := `{"streams":[{"codec_type":"audio","codec_name":"mp3","sample_rate":"44100","channels":2,"duration":"200.0"}],"format":{"duration":"200.0"}}`
	bin := fakeTools(t, mp3JSON, "")
	path := makeFile(t, "mp3data")
	v := New(config.Default().Verify, nil)
	info, err := v.Verify(context.Background(), model.Track{DurationMS: 200000, Format: "mp3"}, path)
	if err != nil {
		t.Fatalf("Verify mp3: %v", err)
	}
	if info.Codec != "mp3" || !info.Lossy {
		t.Fatalf("info=%+v", info)
	}
	calls, _ := os.ReadFile(filepath.Join(bin, "calls.log"))
	if strings.Contains(string(calls), "\nflac ") {
		t.Fatalf("flac не должен вызываться для mp3: %s", calls)
	}
}

func TestVerifyFailures(t *testing.T) {
	t.Run("flac -t падает", func(t *testing.T) {
		fakeTools(t, flacJSON, `if [ "$(basename "$0")" = "flac" ]; then echo "bad flac" >&2; exit 1; fi`)
		path := makeFile(t, "data")
		_, err := New(config.Default().Verify, nil).Verify(context.Background(), model.Track{}, path)
		if err == nil || !strings.Contains(err.Error(), "flac -t") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("ffmpeg decode падает", func(t *testing.T) {
		fakeTools(t, flacJSON, `if [ "$(basename "$0")" = "ffmpeg" ]; then echo "decode error" >&2; exit 1; fi`)
		path := makeFile(t, "data")
		_, err := New(config.Default().Verify, nil).Verify(context.Background(), model.Track{}, path)
		if err == nil || !strings.Contains(err.Error(), "ffmpeg decode") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("несоответствие формата", func(t *testing.T) {
		fakeTools(t, flacJSON, "")
		path := makeFile(t, "data")
		_, err := New(config.Default().Verify, nil).Verify(context.Background(), model.Track{Format: "mp3"}, path)
		if err == nil || !strings.Contains(err.Error(), "не соответствует") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("sha256 не совпадает", func(t *testing.T) {
		fakeTools(t, flacJSON, "")
		path := makeFile(t, "data")
		_, err := New(config.Default().Verify, nil).Verify(context.Background(), model.Track{SHA256: strings.Repeat("0", 64)}, path)
		if err == nil || !strings.Contains(err.Error(), "sha256") {
			t.Fatalf("err=%v", err)
		}
		cfg := config.Default().Verify
		cfg.IgnoreSHA256 = true
		if _, err := New(cfg, nil).Verify(context.Background(), model.Track{SHA256: strings.Repeat("0", 64)}, path); err != nil {
			t.Fatalf("IgnoreSHA256: %v", err)
		}
	})
	t.Run("нет аудиопотока", func(t *testing.T) {
		fakeTools(t, `{"streams":[],"format":{"duration":"1.0"}}`, "")
		path := makeFile(t, "data")
		_, err := New(config.Default().Verify, nil).Verify(context.Background(), model.Track{}, path)
		if err == nil || !strings.Contains(err.Error(), "аудиопоток") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("пустой файл", func(t *testing.T) {
		fakeTools(t, flacJSON, "")
		path := makeFile(t, "")
		if _, err := New(config.Default().Verify, nil).Verify(context.Background(), model.Track{}, path); err == nil {
			t.Fatal("ожидалась ошибка пустого файла")
		}
	})
}

func TestProbeMissingTool(t *testing.T) {
	// PATH без ffprobe.
	t.Setenv("PATH", t.TempDir())
	v := New(config.Default().Verify, nil)
	if _, err := v.ProbeDuration(context.Background(), makeFile(t, "x")); !errors.Is(err, ErrToolNotFound) {
		t.Fatalf("ожидалась ErrToolNotFound: %v", err)
	}
}

func TestVerifyTimeout(t *testing.T) {
	bin := t.TempDir()
	writeScript(t, bin, "ffprobe", "#!/bin/sh\nsleep 2\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	cfg := config.Default().Verify
	cfg.Timeout = config.Duration(100 * time.Millisecond)
	start := time.Now()
	_, err := New(cfg, nil).ProbeDuration(context.Background(), makeFile(t, "x"))
	if err == nil {
		t.Fatal("ожидалась ошибка таймаута")
	}
	if time.Since(start) > 1500*time.Millisecond {
		t.Fatalf("таймаут не сработал вовремя: %s", time.Since(start))
	}
}

func TestVerifyChecksTrackSize(t *testing.T) {
	fakeTools(t, flacJSON, "")
	path := makeFile(t, "fake-flac-data")
	v := New(config.Default().Verify, nil)
	if _, err := v.Verify(context.Background(), model.Track{SizeBytes: int64(len("fake-flac-data"))}, path); err != nil {
		t.Fatalf("совпадающий размер должен проходить: %v", err)
	}
	_, err := v.Verify(context.Background(), model.Track{SizeBytes: int64(len("fake-flac-data") + 1)}, path)
	if err == nil || !strings.Contains(err.Error(), "размер") {
		t.Fatalf("ожидалась ошибка размера: %v", err)
	}
}

package tagwriter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

func fakeFFmpeg(t *testing.T, extra string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "ffmpeg.log")
	metaCapture := filepath.Join(dir, "meta.capture")
	script := `#!/bin/sh
echo "$@" >> "$FAKE_FFMPEG_LOG"
if [ "$FAKE_FFMPEG_FAIL_PIC" = "1" ]; then
  case " $* " in *" attached_pic "*) echo "pic unsupported" >&2; exit 1;; esac
fi
out=""
in_first=""
meta=""
last_was_i=0
fmt=""
while [ $# -gt 0 ]; do
  a="$1"
  if [ "$last_was_i" = "1" ]; then
    if [ -z "$in_first" ]; then in_first="$a"; fi
    meta="$a"
    last_was_i=0
    shift
    continue
  fi
  if [ "$a" = "-i" ]; then last_was_i=1; fi
  if [ "$a" = "ffmetadata" ]; then fmt="ffmetadata"; fi
  out="$a"
  shift
done
` + extra + `
if [ "$FAKE_FFMPEG_FAIL" = "1" ]; then
  echo "fake ffmpeg failure" >&2
  exit 1
fi
if [ "$FAKE_FFMPEG_DELAY" = "1" ]; then
  sleep 2
fi
if [ -n "$in_first" ] && [ -f "$in_first" ]; then
  cp "$in_first" "$out"
fi
if [ "$fmt" = "ffmetadata" ] && [ -f "$meta" ]; then
  cp "$meta" "$FAKE_FFMPEG_META"
fi
exit 0
`
	p := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_FFMPEG_LOG", logPath)
	t.Setenv("FAKE_FFMPEG_META", metaCapture)
	return p, logPath, metaCapture
}

func testTagger(ffmpeg string) *Tagger {
	cfg := config.Default().Tagging
	cfg.Enabled = true
	cfg.FFmpeg = ffmpeg
	cfg.CoverMaxBytes = 1024
	cfg.Timeout = config.Duration(2 * time.Second)
	return New(cfg, nil)
}

func writeSample(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func fullTrack() model.Track {
	return model.Track{
		ID: "trk_RUUM72100689", ISRC: "ruum72100689", Title: "Но уже",
		Artists: []string{"LILDRUGHILL", "Guest"}, Album: "glow", AlbumArtist: "LILDRUGHILL",
		ReleaseDate: "2024-05-01", TrackNo: 3, DiscNo: 2, RecordLabel: "Test Label",
		Lyrics: "line1\nline2\n\nline3; = # \\ конец",
	}
}

func TestTagWritesMetadataFFMetadataAndAtomicReplace(t *testing.T) {
	ffmpeg, logPath, metaCapture := fakeFFmpeg(t, "")
	dir := t.TempDir()
	audio := writeSample(t, dir, "track.flac", "original-audio")
	tr := fullTrack()
	res, err := testTagger(ffmpeg).Tag(context.Background(), tr, audio)
	if err != nil {
		t.Fatalf("Tag: %v", err)
	}
	if !res.Tagged || res.HasCover || !res.Lyrics || !res.Label || res.Format != "flac" {
		t.Fatalf("result=%+v", res)
	}
	metaBytes, err := os.ReadFile(metaCapture)
	if err != nil {
		t.Fatalf("meta capture: %v", err)
	}
	meta := string(metaBytes)
	checks := []string{
		"title=Но уже\n",
		"artist=LILDRUGHILL, Guest\n",
		"album=glow\n",
		"album_artist=LILDRUGHILL\n",
		"track=3\n",
		"disc=2\n",
		"date=2024-05-01\n",
		"label=Test Label\n",
		"ISRC=RUUM72100689\n",
		"lyrics=line1\\\n",
	}
	for _, c := range checks {
		if !strings.Contains(meta, c) {
			t.Errorf("ffmetadata не содержит %q:\n%s", c, meta)
		}
	}
	if strings.Contains(meta, "TSRC=") {
		t.Errorf("FLAC не должен получать TSRC:\n%s", meta)
	}
	calls, _ := os.ReadFile(logPath)
	call := string(calls)
	if !strings.Contains(call, "-map 0:a") || !strings.Contains(call, "-map_metadata 1") {
		t.Fatalf("неожиданные аргументы ffmpeg: %s", call)
	}
	if strings.Contains(call, "attached_pic") {
		t.Fatalf("без обложки не должно быть attached_pic: %s", call)
	}
	// Атомарная замена: оригинал заменён, временных файлов не осталось.
	if data, _ := os.ReadFile(audio); string(data) != "original-audio" {
		t.Fatalf("содержимое после фейкового копирования: %q", data)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".ponify-") {
			t.Errorf("остался временный файл %s", e.Name())
		}
	}
}

func TestTagMP3ISRCAndPublisher(t *testing.T) {
	ffmpeg, _, metaCapture := fakeFFmpeg(t, "")
	dir := t.TempDir()
	audio := writeSample(t, dir, "track.mp3", "mp3")
	tr := fullTrack()
	res, err := testTagger(ffmpeg).Tag(context.Background(), tr, audio)
	if err != nil || !res.Tagged {
		t.Fatalf("Tag: %v %+v", err, res)
	}
	meta, _ := os.ReadFile(metaCapture)
	s := string(meta)
	if !strings.Contains(s, "TSRC=RUUM72100689\n") || !strings.Contains(s, "ISRC=RUUM72100689\n") {
		t.Errorf("MP3 ISRC ключи: %s", s)
	}
	if !strings.Contains(s, "publisher=Test Label\n") {
		t.Errorf("MP3 publisher: %s", s)
	}
}

func TestTagCoverAttachedPicFLACAndMP3(t *testing.T) {
	ffmpeg, logPath, _ := fakeFFmpeg(t, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("fake-jpeg-bytes"))
	}))
	defer srv.Close()
	for _, ext := range []string{"flac", "mp3"} {
		t.Run(ext, func(t *testing.T) {
			dir := t.TempDir()
			audio := writeSample(t, dir, "track."+ext, "audio")
			tr := fullTrack()
			tr.ArtworkURL = srv.URL + "/cover.jpg"
			res, err := testTagger(ffmpeg).Tag(context.Background(), tr, audio)
			if err != nil || !res.Tagged || !res.HasCover || res.CoverBytes != len("fake-jpeg-bytes") || res.CoverMIME != "image/jpeg" {
				t.Fatalf("res=%+v err=%v", res, err)
			}
			calls, _ := os.ReadFile(logPath)
			call := string(calls)
			if !strings.Contains(call, "-map 1:v:0") || !strings.Contains(call, "-map_metadata 2") ||
				!strings.Contains(call, "-disposition:v:0 attached_pic") ||
				!strings.Contains(call, "-metadata:s:v:0 comment=Cover (front)") {
				t.Fatalf("аргументы обложки: %s", call)
			}
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if strings.Contains(e.Name(), ".ponify-") {
					t.Errorf("остался временный файл %s", e.Name())
				}
			}
		})
	}
}

func TestTagCoverOpusUsesPictureBlockMetadata(t *testing.T) {
	ffmpeg, logPath, metaCapture := fakeFFmpeg(t, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("fake-png-bytes"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	audio := writeSample(t, dir, "track.opus", "opus-audio")
	tr := fullTrack()
	tr.ArtworkURL = srv.URL + "/cover.png"
	res, err := testTagger(ffmpeg).Tag(context.Background(), tr, audio)
	if err != nil || !res.Tagged || !res.HasCover || res.CoverMIME != "image/png" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	meta, _ := os.ReadFile(metaCapture)
	if !strings.Contains(string(meta), "METADATA_BLOCK_PICTURE=") {
		t.Fatalf("Opus без METADATA_BLOCK_PICTURE: %s", meta)
	}
	calls, _ := os.ReadFile(logPath)
	call := string(calls)
	if strings.Contains(call, "-map 1:v:0") || strings.Contains(call, "attached_pic") {
		t.Fatalf("Opus не должен пробовать attached_pic поток: %s", call)
	}
	if !strings.Contains(call, "-map_metadata 1") {
		t.Fatalf("Opus аргументы: %s", call)
	}
}

func TestCoverDownloadFailuresContinueWithoutCover(t *testing.T) {
	ffmpeg, logPath, metaCapture := fakeFFmpeg(t, "")
	cases := []struct {
		name    string
		handler http.HandlerFunc
		url     func(srvURL string) string
		wantErr string
	}{
		{
			name: "404", handler: func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotFound) },
			url: func(u string) string { return u + "/missing.jpg" }, wantErr: "HTTP 404",
		},
		{
			name: "не-картинка", handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte("<html>"))
			},
			url: func(u string) string { return u + "/x" }, wantErr: "Content-Type",
		},
		{
			name: "больше лимита по Content-Length", handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "image/jpeg")
				w.Header().Set("Content-Length", "5000")
				w.WriteHeader(http.StatusOK)
			},
			url: func(u string) string { return u + "/big.jpg" }, wantErr: "больше лимита",
		},
		{
			name: "больше лимита по телу", handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "image/jpeg")
				_, _ = w.Write([]byte(strings.Repeat("x", 2000)))
			},
			url: func(u string) string { return u + "/big2.jpg" }, wantErr: "больше лимита",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			dir := t.TempDir()
			audio := writeSample(t, dir, "track.flac", "audio")
			tr := fullTrack()
			tr.ArtworkURL = tc.url(srv.URL)
			res, err := testTagger(ffmpeg).Tag(context.Background(), tr, audio)
			if err != nil || !res.Tagged || res.HasCover {
				t.Fatalf("res=%+v err=%v", res, err)
			}
			if !strings.Contains(res.ArtworkSkip, tc.wantErr) {
				t.Fatalf("ArtworkSkip=%q, want %q", res.ArtworkSkip, tc.wantErr)
			}
			calls, _ := os.ReadFile(logPath)
			if strings.Contains(string(calls), "attached_pic") || strings.Contains(string(calls), "-map 1:v:0") {
				t.Fatalf("обложка не должна передаваться в ffmpeg: %s", calls)
			}
			meta, _ := os.ReadFile(metaCapture)
			if !strings.Contains(string(meta), "title=Но уже") {
				t.Fatalf("теги должны записаться без обложки: %s", meta)
			}
		})
	}
}

func TestCoverURLValidationAndTimeout(t *testing.T) {
	ffmpeg, _, _ := fakeFFmpeg(t, "")
	dir := t.TempDir()
	audio := writeSample(t, dir, "track.flac", "audio")
	tr := fullTrack()

	for _, bad := range []string{
		"http://example.com/cover.jpg",
		"ftp://example.com/cover.jpg",
		"https://user:pass@example.com/cover.jpg",
		"http://127.0.0.1:1/" + strings.Repeat("a", 2100),
	} {
		tr.ArtworkURL = bad
		res, err := testTagger(ffmpeg).Tag(context.Background(), tr, audio)
		if err != nil || !res.Tagged || res.HasCover {
			t.Fatalf("bad URL %q: res=%+v err=%v", bad, res, err)
		}
		if res.ArtworkSkip == "" {
			t.Fatalf("bad URL %q должен дать ArtworkSkip", bad)
		}
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpg"))
	}))
	defer slow.Close()
	tr.ArtworkURL = slow.URL + "/slow.jpg"
	cfg := config.Default().Tagging
	cfg.Enabled = true
	cfg.FFmpeg = ffmpeg
	cfg.CoverMaxBytes = 1024
	cfg.Timeout = config.Duration(50 * time.Millisecond)
	start := time.Now()
	res, err := New(cfg, nil).Tag(context.Background(), tr, audio)
	if err != nil || !res.Tagged || res.HasCover {
		t.Fatalf("timeout: res=%+v err=%v", res, err)
	}
	if res.ArtworkSkip == "" || time.Since(start) > time.Second {
		t.Fatalf("timeout не сработал: %q за %s", res.ArtworkSkip, time.Since(start))
	}

	// Сетевая ошибка не должна светить query/секрет в тексте ошибки.
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	tr.ArtworkURL = closedURL + "/cover.jpg?token=secret-marker"
	cfg.Timeout = config.Duration(2 * time.Second)
	res, err = New(cfg, nil).Tag(context.Background(), tr, audio)
	if err != nil || !res.Tagged || res.HasCover {
		t.Fatalf("closed: res=%+v err=%v", res, err)
	}
	if strings.Contains(res.ArtworkSkip, "secret-marker") || strings.Contains(res.ArtworkSkip, "?") {
		t.Fatalf("секрет/query в ошибке обложки: %q", res.ArtworkSkip)
	}
}

func TestTagFFmpegErrorsLeaveOriginalAndCleanup(t *testing.T) {
	ffmpeg, _, _ := fakeFFmpeg(t, "")
	dir := t.TempDir()
	audio := writeSample(t, dir, "track.flac", "original")
	t.Setenv("FAKE_FFMPEG_FAIL", "1")
	res, err := testTagger(ffmpeg).Tag(context.Background(), fullTrack(), audio)
	if err == nil || res.Tagged {
		t.Fatalf("ожидалась ошибка ffmpeg: res=%+v err=%v", res, err)
	}
	if data, _ := os.ReadFile(audio); string(data) != "original" {
		t.Fatalf("оригинал изменён: %q", data)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".ponify-") {
			t.Errorf("остался временный файл %s", e.Name())
		}
	}

	// Таймаут ffmpeg.
	t.Setenv("FAKE_FFMPEG_FAIL", "0")
	t.Setenv("FAKE_FFMPEG_DELAY", "1")
	cfg := config.Default().Tagging
	cfg.Enabled = true
	cfg.FFmpeg = ffmpeg
	cfg.Timeout = config.Duration(50 * time.Millisecond)
	res, err = New(cfg, nil).Tag(context.Background(), fullTrack(), audio)
	if err == nil || !strings.Contains(err.Error(), "таймаут") {
		t.Fatalf("ожидался таймаут: res=%+v err=%v", res, err)
	}
	if data, _ := os.ReadFile(audio); string(data) != "original" {
		t.Fatalf("оригинал изменён после таймаута: %q", data)
	}
}

func TestTagDisabledAndEmptyMetadataSkip(t *testing.T) {
	ffmpeg, logPath, _ := fakeFFmpeg(t, "")
	dir := t.TempDir()
	audio := writeSample(t, dir, "track.flac", "orig")
	cfg := config.Default().Tagging
	cfg.Enabled = false
	cfg.FFmpeg = ffmpeg
	res, err := New(cfg, nil).Tag(context.Background(), fullTrack(), audio)
	if err != nil || res.Tagged {
		t.Fatalf("disabled: res=%+v err=%v", res, err)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("ffmpeg не должен вызываться при disabled")
	}
	full := config.Default().Tagging
	full.Enabled = true
	full.FFmpeg = ffmpeg
	res, err = New(full, nil).Tag(context.Background(), model.Track{}, audio)
	if err != nil || res.Tagged {
		t.Fatalf("пустые метаданные: res=%+v err=%v", res, err)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("ffmpeg не должен вызываться без метаданных")
	}
}

func TestTagArtistsAndAlbumArtistFallback(t *testing.T) {
	ffmpeg, _, metaCapture := fakeFFmpeg(t, "")
	dir := t.TempDir()
	audio := writeSample(t, dir, "track.flac", "x")
	tr := model.Track{Title: "T", Artists: []string{"A", " ", "B"}, AlbumArtist: ""}
	if _, err := testTagger(ffmpeg).Tag(context.Background(), tr, audio); err != nil {
		t.Fatal(err)
	}
	meta, _ := os.ReadFile(metaCapture)
	s := string(meta)
	if !strings.Contains(s, "artist=A, B\n") || !strings.Contains(s, "album_artist=A\n") {
		t.Fatalf("артисты: %s", s)
	}
	if strings.Contains(s, "album=\n") || strings.Contains(s, "date=") || strings.Contains(s, "ISRC=") {
		t.Fatalf("пустые поля не должны писаться: %s", s)
	}
}

func TestEscapeFFMetadata(t *testing.T) {
	got := escapeFFMetadata("a; b=1 #c \\ d\r\ne")
	want := "a\\; b\\=1 \\#c \\\\ d\\\ne"
	if got != want {
		t.Fatalf("escape = %q, want %q", got, want)
	}
}

func TestImageDims(t *testing.T) {
	// PNG 1x1
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 2, 0, 0, 0, 3}
	w, h, _ := imageDims(png)
	if w != 2 || h != 3 {
		t.Fatalf("png dims=%dx%d", w, h)
	}
	if w, h, _ := imageDims([]byte("not-image")); w != 0 || h != 0 {
		t.Fatalf("неизвестный формат=%dx%d", w, h)
	}
	// WebP VP8X 512x512: ширина/высота хранятся минус 1 (24-битный little-endian).
	webp := make([]byte, 32)
	copy(webp[0:4], "RIFF")
	copy(webp[8:12], "WEBP")
	copy(webp[12:16], "VP8X")
	copy(webp[24:27], []byte{0xFF, 0x01, 0x00})
	copy(webp[27:30], []byte{0xFF, 0x01, 0x00})
	w, h, _ = imageDims(webp)
	if w != 512 || h != 512 {
		t.Fatalf("webp 512x512 dims=%dx%d", w, h)
	}
}

type probeStream struct {
	CodecType   string            `json:"codec_type"`
	CodecName   string            `json:"codec_name"`
	Disposition map[string]int    `json:"disposition"`
	Tags        map[string]string `json:"tags"`
}

type probeOutput struct {
	Streams []probeStream `json:"streams"`
	Format  struct {
		Tags map[string]string `json:"tags"`
	} `json:"format"`
}

func runProbe(t *testing.T, ffprobe, path string) probeOutput {
	t.Helper()
	out, err := exec.Command(ffprobe, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe %s: %v: %s", path, err, out)
	}
	var parsed probeOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("разбор ffprobe: %v: %s", err, out)
	}
	return parsed
}

func tagValue(tags map[string]string, keys ...string) string {
	for _, k := range keys {
		for tk, v := range tags {
			if strings.EqualFold(tk, k) {
				return v
			}
		}
	}
	return ""
}

func id3APICType(raw []byte) (byte, bool) {
	if len(raw) < 10 || string(raw[:3]) != "ID3" || raw[3] != 4 {
		return 0, false
	}
	size := int(raw[6])<<21 | int(raw[7])<<14 | int(raw[8])<<7 | int(raw[9])
	end := 10 + size
	if end > len(raw) {
		end = len(raw)
	}
	for p := 10; p+10 <= end; {
		id := string(raw[p : p+4])
		if id == "\x00\x00\x00\x00" {
			break
		}
		fs := int(raw[p+4])<<21 | int(raw[p+5])<<14 | int(raw[p+6])<<7 | int(raw[p+7])
		if fs <= 0 || p+10+fs > len(raw) {
			break
		}
		if id == "APIC" {
			body := raw[p+10 : p+10+fs]
			if len(body) < 3 {
				return 0, false
			}
			i := 1 // body[0] — encoding
			for i < len(body) && body[i] != 0 {
				i++
			}
			if i+1 < len(body) {
				return body[i+1], true
			}
			return 0, false
		}
		p += 10 + fs
	}
	return 0, false
}

func TestID3APICTypeFrontCover(t *testing.T) {
	// APIC в ID3v2.4: encoding=3, MIME "image/jpeg\0", picture type=3, пустое описание, данные.
	frameBody := append([]byte{3}, []byte("image/jpeg\x00")...)
	frameBody = append(frameBody, 3, 0, 0xFF, 0xD8, 0xFF)
	frame := []byte{'A', 'P', 'I', 'C', 0, 0, 0, byte(len(frameBody)), 0, 0}
	frame = append(frame, frameBody...)
	raw := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, byte(len(frame))}
	raw = append(raw, frame...)
	got, ok := id3APICType(raw)
	if !ok || got != 3 {
		t.Fatalf("APIC type=%d ok=%v, want 3", got, ok)
	}
}

func TestRealFFmpegSmokeFLACOpusMP3(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg не установлен")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe не установлен")
	}
	dir := t.TempDir()
	coverJPG := filepath.Join(dir, "cover.jpg")
	coverPNG := filepath.Join(dir, "cover.png")
	for _, spec := range []struct {
		out, color, codec string
	}{
		{coverJPG, "red", ""},
		{coverPNG, "blue", ""},
	} {
		args := []string{"-y", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=c=" + spec.color + ":s=64x48:d=1", "-frames:v", "1", spec.out}
		if out, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
			t.Skipf("не удалось сгенерировать обложку: %v: %s", err, out)
		}
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer srv.Close()

	lyrics := "[00:01.00]Первая строка\n[00:05.00]Second line; = # \\ test\n\nТретья строка"
	cases := []struct {
		name, ext, cover, genCodec, probeCodec string
	}{
		{"flac", "flac", "/cover.jpg", "flac", "flac"},
		{"opus", "opus", "/cover.png", "libopus", "opus"},
		{"mp3", "mp3", "/cover.jpg", "libmp3lame", "mp3"},
	}
	cfg := config.Default().Tagging
	cfg.Enabled = true
	cfg.FFmpeg = ffmpeg
	cfg.CoverMaxBytes = 1 << 20
	cfg.Timeout = config.Duration(30 * time.Second)
	tg := New(cfg, nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			audio := filepath.Join(dir, "in."+tc.ext)
			genArgs := []string{"-y", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1.2", "-c:a", tc.genCodec}
			if tc.ext == "mp3" {
				genArgs = append(genArgs, "-b:a", "128k")
			}
			genArgs = append(genArgs, audio)
			if out, err := exec.Command(ffmpeg, genArgs...).CombinedOutput(); err != nil {
				t.Skipf("не удалось сгенерировать %s: %v: %s", tc.ext, err, out)
			}
			tr := model.Track{
				ISRC: "RUUM72100689", Title: "Но уже", Artists: []string{"LILDRUGHILL", "Guest"},
				Album: "glow", AlbumArtist: "LILDRUGHILL", ReleaseDate: "2024-05-01",
				TrackNo: 3, DiscNo: 1, RecordLabel: "Test Label", Lyrics: lyrics,
				ArtworkURL: srv.URL + tc.cover,
			}
			res, err := tg.Tag(context.Background(), tr, audio)
			if err != nil {
				t.Fatalf("Tag: %v", err)
			}
			if !res.Tagged || !res.HasCover || !res.Lyrics || !res.Label {
				t.Fatalf("res=%+v", res)
			}
			// Файл всё ещё декодируется ffmpeg.
			if out, err := exec.Command(ffmpeg, "-v", "error", "-i", audio, "-f", "null", "-").CombinedOutput(); err != nil {
				t.Fatalf("decode после тегирования: %v: %s", err, out)
			}
			probe := runProbe(t, ffprobe, audio)
			tags := map[string]string{}
			for k, v := range probe.Format.Tags {
				tags[k] = v
			}
			for _, s := range probe.Streams {
				if s.CodecType == "audio" {
					for k, v := range s.Tags {
						if _, exists := tags[k]; !exists {
							tags[k] = v
						}
					}
				}
			}
			if got := tagValue(tags, "title"); got != "Но уже" {
				t.Errorf("title=%q", got)
			}
			if got := tagValue(tags, "artist"); got != "LILDRUGHILL, Guest" {
				t.Errorf("artist=%q", got)
			}
			if got := tagValue(tags, "album"); got != "glow" {
				t.Errorf("album=%q", got)
			}
			if got := tagValue(tags, "album_artist"); got != "LILDRUGHILL" {
				t.Errorf("album_artist=%q", got)
			}
			if got := tagValue(tags, "track", "tracknumber"); got != "3" {
				t.Errorf("track=%q tags=%v", got, tags)
			}
			if got := tagValue(tags, "disc", "discnumber"); got != "1" {
				t.Errorf("disc=%q tags=%v", got, tags)
			}
			if got := tagValue(tags, "date"); got != "2024-05-01" {
				t.Errorf("date=%q", got)
			}
			if got := tagValue(tags, "label"); got != "Test Label" {
				t.Errorf("label=%q tags=%v", got, tags)
			}
			if got := tagValue(tags, "lyrics"); got != lyrics {
				t.Errorf("lyrics=%q, want %q (tags=%v)", got, lyrics, tags)
			}
			if got := tagValue(tags, "ISRC", "TSRC"); got != "RUUM72100689" {
				t.Errorf("ISRC/TSRC=%q tags=%v", got, tags)
			}
			audioSeen := false
			coverSeen := false
			coverFront := false
			for _, s := range probe.Streams {
				if s.CodecType == "audio" && s.CodecName == tc.probeCodec {
					audioSeen = true
				}
				if s.CodecType == "video" && s.Disposition["attached_pic"] == 1 {
					coverSeen = true
					if strings.EqualFold(tagValue(s.Tags, "comment"), "Cover (front)") {
						coverFront = true
					}
				}
			}
			if !audioSeen {
				t.Errorf("аудиопоток %s потерян: %+v", tc.probeCodec, probe.Streams)
			}
			if !coverSeen {
				t.Errorf("обложка attached_pic не найдена: %+v", probe.Streams)
			}
			if !coverFront {
				t.Errorf("обложка не помечена как Cover (front): %+v", probe.Streams)
			}
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if strings.Contains(e.Name(), ".ponify-") {
					t.Errorf("остался временный файл %s", e.Name())
				}
			}
			// Для MP3 убеждаемся, что в сыром ID3 есть стандартный ISRC-фрейм TSRC (lofty).
			if tc.ext == "mp3" {
				raw, _ := os.ReadFile(audio)
				if !strings.Contains(string(raw), "TSRC") {
					t.Errorf("в MP3 нет ID3-фрейма TSRC")
				}
				if picType, ok := id3APICType(raw); !ok || picType != 3 {
					t.Errorf("в MP3 APIC type=%d ok=%v, want 3 (Cover front)", picType, ok)
				}
			}
			if artDir := os.Getenv("PONIFY_SMOKE_ARTIFACTS"); artDir != "" {
				if err := os.MkdirAll(artDir, 0o755); err == nil {
					if raw, rerr := os.ReadFile(audio); rerr == nil {
						_ = os.WriteFile(filepath.Join(artDir, "tagged-"+tc.ext+"."+tc.ext), raw, 0o644)
					}
					probeJSON, _ := exec.Command(ffprobe, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", audio).Output()
					_ = os.WriteFile(filepath.Join(artDir, "ffprobe-"+tc.ext+".json"), probeJSON, 0o644)
				}
			}
			fmt.Fprintf(os.Stderr, "[smoke %s] tags=%v\n", tc.ext, tags)
		})
	}
}

func TestTagCoverAttachFailureFallsBackToMetadataOnly(t *testing.T) {
	ffmpeg, logPath, metaCapture := fakeFFmpeg(t, "")
	t.Setenv("FAKE_FFMPEG_FAIL_PIC", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpeg"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	audio := writeSample(t, dir, "track.flac", "audio")
	tr := fullTrack()
	tr.ArtworkURL = srv.URL + "/cover.jpg"
	res, err := testTagger(ffmpeg).Tag(context.Background(), tr, audio)
	if err != nil || !res.Tagged || res.HasCover {
		t.Fatalf("fallback без обложки: res=%+v err=%v", res, err)
	}
	calls, _ := os.ReadFile(logPath)
	if strings.Count(string(calls), "\n") < 2 || strings.Contains(res.ArtworkSkip, "unused") {
		t.Fatalf("ожидались две попытки ffmpeg (с обложкой и без): %s", calls)
	}
	meta, _ := os.ReadFile(metaCapture)
	if !strings.Contains(string(meta), "title=Но уже") {
		t.Fatalf("теги не записаны в fallback: %s", meta)
	}
}

func TestTagSyncedLyricsWritesSyncedAndFallbackPlain(t *testing.T) {
	ffmpeg, _, metaCapture := fakeFFmpeg(t, "")
	dir := t.TempDir()
	lrc := "[00:01.00]Первая\n[00:05.00]Second"
	tr := fullTrack()
	tr.SyncedLyrics = lrc
	audio := writeSample(t, dir, "synced.flac", "audio")
	res, err := testTagger(ffmpeg).Tag(context.Background(), tr, audio)
	if err != nil || !res.Tagged || !res.Lyrics || !res.SyncedLyrics {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	meta, _ := os.ReadFile(metaCapture)
	ms := string(meta)
	if !strings.Contains(ms, "lyrics=line1\\\n") || !strings.Contains(ms, "SYNCEDLYRICS=[00:01.00]") {
		t.Fatalf("metadata synced/plain: %s", ms)
	}
	// Без plain lyrics LRC пишется и в lyrics, чтобы старые читатели увидели текст.
	tr2 := fullTrack()
	tr2.Lyrics = ""
	tr2.SyncedLyrics = lrc
	audio2 := writeSample(t, dir, "synced-only.flac", "audio")
	res2, err := testTagger(ffmpeg).Tag(context.Background(), tr2, audio2)
	if err != nil || !res2.Tagged || !res2.Lyrics || !res2.SyncedLyrics {
		t.Fatalf("res2=%+v err=%v", res2, err)
	}
	meta2, _ := os.ReadFile(metaCapture)
	ms2 := string(meta2)
	if !strings.Contains(ms2, "lyrics=[00:01.00]") || !strings.Contains(ms2, "SYNCEDLYRICS=[00:01.00]") {
		t.Fatalf("metadata fallback: %s", ms2)
	}
}

func TestRealFFprobeSeesSyncedLyricsTag(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed")
	}
	dir := t.TempDir()
	audio := filepath.Join(dir, "real.flac")
	gen := exec.Command(ffmpeg, "-y", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.2", "-c:a", "flac", audio)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate flac: %v %s", err, out)
	}
	cfg := config.Default().Tagging
	cfg.Enabled = true
	cfg.FFmpeg = ffmpeg
	cfg.CoverMaxBytes = 1024
	cfg.Timeout = config.Duration(10 * time.Second)
	tr := fullTrack()
	tr.SyncedLyrics = "[00:00.00]one\n[00:00.10]two"
	if _, err := New(cfg, nil).Tag(context.Background(), tr, audio); err != nil {
		t.Fatalf("Tag: %v", err)
	}
	out, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "format_tags", "-of", "json", audio).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe: %v %s", err, out)
	}
	var parsed struct {
		Format struct {
			Tags map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("parse ffprobe: %v %s", err, out)
	}
	found := false
	for k, v := range parsed.Format.Tags {
		if strings.EqualFold(k, "SYNCEDLYRICS") && strings.Contains(v, "one") {
			found = true
		}
	}
	if !found {
		t.Fatalf("ffprobe не увидел SYNCEDLYRICS: %s", out)
	}
}

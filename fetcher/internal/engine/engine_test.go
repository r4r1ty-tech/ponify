package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/executors"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/importer"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/state"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/tagwriter"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/verify"
)

type testEnv struct {
	t         *testing.T
	dir       string
	lib       string
	incoming  string
	statePath string
	jsonPath  string
	ffmpegLog string
	cfg       config.Config
	now       time.Time
	store     *state.Store
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	bin := t.TempDir()
	jsonPath := filepath.Join(bin, "ffprobe.json")
	t.Setenv("FAKE_FFPROBE_JSON", jsonPath)
	t.Setenv("FAKE_FFMPEG_LOG", filepath.Join(bin, "ffmpeg.log"))
	writeScript(t, bin, "ffprobe", "#!/bin/sh\ncat \"$FAKE_FFPROBE_JSON\"\n")
	writeScript(t, bin, "ffmpeg", `#!/bin/sh
case " $* " in
  *" -f null "*) exit 0 ;;
esac
echo "$*" >> "$FAKE_FFMPEG_LOG"
if [ "$FAKE_TAG_FAIL" = "1" ]; then echo "tag fail" >&2; exit 1; fi
out=""
in="/"
want_in=0
for a in "$@"; do
  if [ "$want_in" = "1" ]; then if [ "$in" = "/" ]; then in="$a"; fi; want_in=0; continue; fi
  if [ "$a" = "-i" ]; then want_in=1; continue; fi
  out="$a"
done
if [ -f "$in" ]; then cp "$in" "$out"; fi
if [ "$FAKE_TAG_MARK" = "1" ]; then printf 'TAGGED' >> "$out"; fi
exit 0
`)
	writeScript(t, bin, "flac", "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	cfg := config.Default()
	cfg.Retry.MaxAttempts = 2
	cfg.Retry.BaseDelay = config.Duration(10 * time.Millisecond)
	cfg.Retry.MaxDelay = config.Duration(100 * time.Millisecond)
	cfg.HTTP.Timeout = config.Duration(5 * time.Second)
	cfg.Slskd.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.Slskd.SearchTimeout = config.Duration(100 * time.Millisecond)
	env := &testEnv{
		t: t, dir: dir, lib: filepath.Join(dir, "library"), incoming: filepath.Join(dir, "incoming"),
		statePath: filepath.Join(dir, "state", "state.json"), jsonPath: jsonPath,
		ffmpegLog: filepath.Join(bin, "ffmpeg.log"),
		cfg:       cfg, now: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC),
	}
	env.setProbe("flac", 125434)
	return env
}

func writeScript(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) setProbe(codec string, durationMS int64) {
	body := fmt.Sprintf(`{"streams":[{"codec_type":"audio","codec_name":"%s","sample_rate":"44100","channels":2,"bits_per_sample":16,"duration":"%.3f"}],"format":{"duration":"%.3f"}}`,
		codec, float64(durationMS)/1000, float64(durationMS)/1000)
	if err := os.WriteFile(e.jsonPath, []byte(body), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *testEnv) newEngine(execs map[string]executors.Executor) *Engine {
	e.t.Helper()
	if e.store == nil {
		st, err := state.Open(e.statePath)
		if err != nil {
			e.t.Fatalf("state.Open: %v", err)
		}
		e.store = st
		e.t.Cleanup(func() { st.Close() })
	}
	if execs == nil {
		execs = BuildExecutors(e.cfg, e.incoming, nil)
	}
	log := discardLogger()
	return &Engine{
		Cfg:       e.cfg,
		Store:     e.store,
		Verifier:  verify.New(e.cfg.Verify, log),
		Tagger:    tagwriter.New(e.cfg.Tagging, log),
		Importer:  importer.New(e.lib, log),
		Executors: execs,
		Log:       log,
		Library:   e.lib,
		Incoming:  e.incoming,
		Now:       func() time.Time { return e.now },
	}
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

type fakeExec struct {
	calls int
	fn    func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error)
}

func (f *fakeExec) Fetch(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
	f.calls++
	if f.fn != nil {
		return f.fn(ctx, track, recipe, workDir, progress)
	}
	return model.FetchResult{}, errors.New("boom")
}

// fakeTorrentExec реализует Executor + Cleaner + TorrentHashProvider + HashCleaner
// для герметичных проверок очистки/восстановления хеша в engine.
type fakeTorrentExec struct {
	fetchCalls       int
	cleanupCalls     int
	cleanupErrs      int
	hashCleanupCalls int
	hashCleanupErrs  int
	hashCleanups     []string
	restored         []string
	hash             string
	fileName         string
	body             string
}

func (f *fakeTorrentExec) Fetch(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
	f.fetchCalls++
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return model.FetchResult{}, err
	}
	name := f.fileName
	if name == "" {
		name = "src.flac"
	}
	body := f.body
	if body == "" {
		body = "torrent-audio"
	}
	p := filepath.Join(workDir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		return model.FetchResult{}, err
	}
	return model.FetchResult{Path: p, SourceType: "torrent"}, nil
}

func (f *fakeTorrentExec) Cleanup(ctx context.Context, track model.Track, recipe model.Recipe) error {
	f.cleanupCalls++
	if f.cleanupErrs > 0 {
		f.cleanupErrs--
		return errors.New("cleanup failed")
	}
	return nil
}

func (f *fakeTorrentExec) ResolvedHash(track model.Track, recipe model.Recipe) string {
	if f.hash != "" {
		return f.hash
	}
	return strings.ToLower(strings.TrimSpace(recipe.InfoHash))
}

func (f *fakeTorrentExec) RestoreHash(track model.Track, recipe model.Recipe, hash string) {
	f.restored = append(f.restored, hash)
	if f.hash == "" {
		f.hash = hash
	}
}

func (f *fakeTorrentExec) CleanupHash(ctx context.Context, hash string) error {
	f.hashCleanupCalls++
	f.hashCleanups = append(f.hashCleanups, hash)
	if f.hashCleanupErrs > 0 {
		f.hashCleanupErrs--
		return errors.New("hash cleanup failed")
	}
	return nil
}

func TestEngineHTTPFetchImportAndIdempotency(t *testing.T) {
	env := newTestEnv(t)
	content := "fake-audio-bytes-123"
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	track := model.Track{
		ID: "trk_ISRC1", ISRC: "ISRC1", Title: "Track", Artists: []string{"Artist"},
		Album: "Album", AlbumArtist: "Artist", DurationMS: 125434, Format: "flac",
		Path:   "Artist/Album/01 - Track.flac",
		Source: &model.Recipe{Type: "http", URL: srv.URL + "/track.flac"},
	}
	eng := env.newEngine(nil)
	ctx := context.Background()
	sum, err := eng.RunPass(ctx, []model.Track{track})
	if err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if sum.Done != 1 || sum.Processed != 1 || sum.Present != 0 || requests.Load() != 1 {
		t.Fatalf("summary=%+v requests=%d", sum, requests.Load())
	}
	dest := filepath.Join(env.lib, "Artist", "Album", "01 - Track.flac")
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != content {
		t.Fatalf("файл в библиотеке: %q %v", data, err)
	}
	rec := env.store.Get("trk_ISRC1")
	if rec == nil || rec.Status != model.StatusDone || rec.ImportedPath != "Artist/Album/01 - Track.flac" ||
		rec.SHA256 != sha256Hex(content) || rec.SizeBytes != int64(len(content)) || rec.Codec != "flac" ||
		rec.Lossy || rec.SourceType != "http" || rec.MtimeUnixNano == 0 || rec.DoneAt == nil {
		t.Fatalf("rec=%+v", rec)
	}
	// state сохранён на диск.
	f, err := state.Load(env.statePath)
	if err != nil || f.Tracks["trk_ISRC1"] == nil || f.Tracks["trk_ISRC1"].Status != model.StatusDone {
		t.Fatalf("state на диске: %+v %v", f, err)
	}
	// Повторный проход: трек уже локально, загрузчик не вызывается.
	sum, err = eng.RunPass(ctx, []model.Track{track})
	if err != nil || sum.Present != 1 || sum.Processed != 0 || requests.Load() != 1 {
		t.Fatalf("второй проход: sum=%+v requests=%d err=%v", sum, requests.Load(), err)
	}
	// Удалили файл — трек докачивается снова.
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}
	sum, err = eng.RunPass(ctx, []model.Track{track})
	if err != nil || sum.Done != 1 || requests.Load() != 2 {
		t.Fatalf("докачка: sum=%+v requests=%d err=%v", sum, requests.Load(), err)
	}
	if rec := env.store.Get("trk_ISRC1"); rec == nil || rec.Status != model.StatusDone {
		t.Fatalf("rec после докачки=%+v", rec)
	}
}

func TestEngineDryRunDoesNotTouchStateOrDownload(t *testing.T) {
	env := newTestEnv(t)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("x"))
	}))
	defer srv.Close()
	track := model.Track{ID: "trk_D", ISRC: "D", Title: "Dry", DurationMS: 125434, Format: "flac",
		Path: "A/b.flac", Source: &model.Recipe{Type: "http", URL: srv.URL + "/b.flac"}}
	eng := env.newEngine(nil)
	eng.DryRun = true
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Processed != 1 || sum.Done != 0 {
		t.Fatalf("dry summary=%+v err=%v", sum, err)
	}
	if requests.Load() != 0 {
		t.Fatalf("dry-run не должен качать: requests=%d", requests.Load())
	}
	if _, err := os.Stat(filepath.Join(env.lib, "A", "b.flac")); !os.IsNotExist(err) {
		t.Fatalf("dry-run не должен создавать файл: %v", err)
	}
	if _, err := os.Stat(env.statePath); !os.IsNotExist(err) {
		t.Fatalf("dry-run не должен писать state: %v", err)
	}
}

func TestEngineRetryBackoffAndAttempts(t *testing.T) {
	env := newTestEnv(t)
	fe := &fakeExec{}
	eng := env.newEngine(map[string]executors.Executor{"fake": fe})
	track := model.Track{ID: "trk_R", ISRC: "R", Title: "Retry", Source: &model.Recipe{Type: "fake"}}
	ctx := context.Background()

	// Попытка 1: pending + backoff 10ms.
	sum, err := eng.RunPass(ctx, []model.Track{track})
	if err != nil || sum.RetryScheduled != 1 {
		t.Fatalf("pass1 sum=%+v err=%v", sum, err)
	}
	rec := env.store.Get("trk_R")
	if rec.Status != model.StatusPending || rec.Attempts != 1 || !rec.NextRetryAt.Equal(env.now.Add(10*time.Millisecond)) || !strings.Contains(rec.LastError, "boom") {
		t.Fatalf("rec1=%+v", rec)
	}
	// Сразу повторно: пропуск по NextRetryAt.
	sum, err = eng.RunPass(ctx, []model.Track{track})
	if err != nil || sum.Skipped != 1 || sum.Processed != 0 || fe.calls != 1 {
		t.Fatalf("pass2 sum=%+v calls=%d err=%v", sum, fe.calls, err)
	}
	// Время пришло: попытка 2 исчерпывает max_attempts=2 → рецепт исчерпан → failed с backoff.
	env.now = env.now.Add(11 * time.Millisecond)
	sum, err = eng.RunPass(ctx, []model.Track{track})
	if err != nil || sum.Failed != 1 {
		t.Fatalf("pass3 sum=%+v err=%v", sum, err)
	}
	rec = env.store.Get("trk_R")
	if rec.Status != model.StatusFailed || rec.Cycles != 1 || rec.Attempts != 0 || rec.RecipeIndex != 0 ||
		!rec.NextRetryAt.Equal(env.now.Add(10*time.Millisecond)) {
		t.Fatalf("rec3=%+v", rec)
	}
	// Сразу после failed — пропуск.
	sum, err = eng.RunPass(ctx, []model.Track{track})
	if err != nil || sum.Skipped != 1 || fe.calls != 2 {
		t.Fatalf("pass4 sum=%+v calls=%d err=%v", sum, fe.calls, err)
	}
	// После backoff — новая попытка, счётчики сброшены.
	env.now = env.now.Add(11 * time.Millisecond)
	sum, err = eng.RunPass(ctx, []model.Track{track})
	if err != nil || sum.RetryScheduled != 1 || fe.calls != 3 {
		t.Fatalf("pass5 sum=%+v calls=%d err=%v", sum, fe.calls, err)
	}
	rec = env.store.Get("trk_R")
	if rec.Status != model.StatusPending || rec.Attempts != 1 || rec.Cycles != 1 {
		t.Fatalf("rec5=%+v", rec)
	}
	// Сохранность на диске.
	f, _ := state.Load(env.statePath)
	if f == nil || f.Tracks["trk_R"] == nil || f.Tracks["trk_R"].Attempts != 1 {
		t.Fatalf("state на диске: %+v", f)
	}
}

func TestEngineBackoffCaps(t *testing.T) {
	env := newTestEnv(t)
	env.cfg.Retry.BaseDelay = config.Duration(10 * time.Millisecond)
	env.cfg.Retry.MaxDelay = config.Duration(25 * time.Millisecond)
	eng := env.newEngine(nil)
	want := []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 25 * time.Millisecond, 25 * time.Millisecond}
	for i, w := range want {
		if got := eng.Backoff(i + 1); got != w {
			t.Errorf("Backoff(%d)=%v want %v", i+1, got, w)
		}
	}
}

func TestEngineRecipeFallbackAndVerifyFailure(t *testing.T) {
	env := newTestEnv(t)
	content := "good-audio"
	good := &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return model.FetchResult{}, err
		}
		p := filepath.Join(workDir, "good.flac")
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return model.FetchResult{}, err
		}
		return model.FetchResult{Path: p, SourceType: "good"}, nil
	}}
	bad := &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return model.FetchResult{}, err
		}
		// Файл на месте, но формат не совпадёт с ожидаемым flac (ffprobe вернёт mp3).
		p := filepath.Join(workDir, "bad.flac")
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return model.FetchResult{}, err
		}
		return model.FetchResult{Path: p, SourceType: "bad"}, nil
	}}
	env.cfg.Retry.MaxAttempts = 1
	eng := env.newEngine(map[string]executors.Executor{"bad": bad, "good": good})
	track := model.Track{
		ID: "trk_F", ISRC: "F", Title: "Fallback", DurationMS: 125434, Format: "flac",
		Path:   "A/f.flac",
		Source: &model.Recipe{Type: "bad"},
		AltSources: []model.Recipe{
			{Type: "good"},
		},
	}
	// Первый рецепт вернёт flac-совместимый файл? Чтобы проверить именно verify-failure,
	// ставим ожидаемый формат mp3 для bad-попытки невозможно (он общий на трек),
	// поэтому проверяем fallback по ошибке загрузчика: bad всегда падает.
	bad.fn = func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		return model.FetchResult{}, errors.New("torrent error")
	}
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Done != 1 || bad.calls != 1 || good.calls != 1 {
		t.Fatalf("fallback: sum=%+v bad=%d good=%d err=%v", sum, bad.calls, good.calls, err)
	}
	rec := env.store.Get("trk_F")
	if rec.Status != model.StatusDone || rec.SourceType != "good" || rec.RecipeIndex != 0 || rec.Attempts != 0 {
		t.Fatalf("rec=%+v", rec)
	}
	if _, err := os.Stat(filepath.Join(env.lib, "A", "f.flac")); err != nil {
		t.Fatalf("файл не импортирован: %v", err)
	}
}

func TestEngineVerifyFailureRetries(t *testing.T) {
	env := newTestEnv(t)
	env.setProbe("mp3", 125434) // не совпадает с ожидаемым flac
	good := &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return model.FetchResult{}, err
		}
		p := filepath.Join(workDir, "x.flac")
		if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
			return model.FetchResult{}, err
		}
		return model.FetchResult{Path: p}, nil
	}}
	eng := env.newEngine(map[string]executors.Executor{"x": good})
	track := model.Track{ID: "trk_V", ISRC: "V", Title: "V", DurationMS: 125434, Format: "flac",
		Path: "A/v.flac", Source: &model.Recipe{Type: "x"}}
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.RetryScheduled != 1 {
		t.Fatalf("sum=%+v err=%v", sum, err)
	}
	rec := env.store.Get("trk_V")
	if rec.Status != model.StatusPending || rec.Attempts != 1 || !strings.Contains(rec.LastError, "проверка") {
		t.Fatalf("rec=%+v", rec)
	}
	if _, err := os.Stat(filepath.Join(env.lib, "A", "v.flac")); !os.IsNotExist(err) {
		t.Fatalf("непроверенный файл не должен попадать в библиотеку: %v", err)
	}
}

func TestEngineManualSoulseekAndNoRecipes(t *testing.T) {
	env := newTestEnv(t)
	eng := env.newEngine(nil) // slskd.url пуст → manual
	track := model.Track{ID: "trk_M", ISRC: "M", Title: "Manual",
		Source: &model.Recipe{Type: "soulseek", Query: "Artist Track"}}
	noRecipe := model.Track{ID: "trk_N", ISRC: "N", Title: "NoRecipe"}
	ctx := context.Background()
	sum, err := eng.RunPass(ctx, []model.Track{track, noRecipe})
	if err != nil || sum.NeedsManual != 2 {
		t.Fatalf("sum=%+v err=%v", sum, err)
	}
	rec := env.store.Get("trk_M")
	if rec.Status != model.StatusNeedsManual || !strings.Contains(rec.LastError, "slskd не настроен") {
		t.Fatalf("rec=%+v", rec)
	}
	recN := env.store.Get("trk_N")
	if recN.Status != model.StatusNeedsManual || !strings.Contains(recN.LastError, "нет рецептов") {
		t.Fatalf("recN=%+v", recN)
	}
	// Повторно needs_manual пропускаются.
	sum, err = eng.RunPass(ctx, []model.Track{track, noRecipe})
	if err != nil || sum.Skipped != 2 || sum.Processed != 0 {
		t.Fatalf("skip: sum=%+v err=%v", sum, err)
	}
	// С --retry-manual перепроверяются.
	eng.RetryManual = true
	sum, err = eng.RunPass(ctx, []model.Track{track})
	if err != nil || sum.NeedsManual != 1 || sum.Processed != 1 {
		t.Fatalf("retry-manual: sum=%+v err=%v", sum, err)
	}
}

func TestEngineLocalPresenceBySHAAndDuration(t *testing.T) {
	env := newTestEnv(t)
	content := "existing-local-file"
	dest := filepath.Join(env.lib, "A", "exists.flac")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	fe := &fakeExec{}
	eng := env.newEngine(map[string]executors.Executor{"fake": fe})
	track := model.Track{
		ID: "trk_L", ISRC: "L", Title: "Local", Path: "A/exists.flac", Format: "flac",
		DurationMS: 125434, SHA256: sha256Hex(content),
		Source: &model.Recipe{Type: "fake"},
	}
	ctx := context.Background()
	sum, err := eng.RunPass(ctx, []model.Track{track})
	if err != nil || sum.Present != 1 || sum.Processed != 0 || fe.calls != 0 {
		t.Fatalf("present: sum=%+v calls=%d err=%v", sum, fe.calls, err)
	}
	rec := env.store.Get("trk_L")
	if rec == nil || rec.Status != model.StatusDone || rec.SHA256 != sha256Hex(content) || rec.ImportedPath != "A/exists.flac" {
		t.Fatalf("rec=%+v", rec)
	}
	// Быстрый путь по mtime/size.
	sum, _ = eng.RunPass(ctx, []model.Track{track})
	if sum.Present != 1 || fe.calls != 0 {
		t.Fatalf("fast path: sum=%+v calls=%d", sum, fe.calls)
	}
	// Несовпадение sha в манифесте → файл считается отсутствующим.
	trackBadSHA := track
	trackBadSHA.SHA256 = strings.Repeat("0", 64)
	sum, _ = eng.RunPass(ctx, []model.Track{trackBadSHA})
	if sum.Present != 0 || sum.Processed != 1 || fe.calls != 1 {
		t.Fatalf("sha mismatch: sum=%+v calls=%d", sum, fe.calls)
	}
}

func TestEngineLocalPresenceByDuration(t *testing.T) {
	env := newTestEnv(t)
	content := "dur-file"
	dest := filepath.Join(env.lib, "A", "dur.flac")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	fe := &fakeExec{}
	eng := env.newEngine(map[string]executors.Executor{"fake": fe})
	track := model.Track{
		ID: "trk_DUR", ISRC: "DUR", Title: "Dur", Path: "A/dur.flac", Format: "flac",
		DurationMS: 100000, SHA256: sha256Hex(content),
		Source: &model.Recipe{Type: "fake"},
	}
	// ffprobe сообщает 104000 мс → расхождение 4000 > 3000 → не локальный.
	env.setProbe("flac", 104000)
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Present != 0 || sum.Processed != 1 {
		t.Fatalf("duration mismatch: sum=%+v err=%v", sum, err)
	}
	// В пределах допуска 3000 → локальный.
	env.setProbe("flac", 103000)
	eng2 := &Engine{Cfg: env.cfg, Store: env.store, Verifier: verify.New(env.cfg.Verify, nil),
		Importer: importer.New(env.lib, nil), Executors: map[string]executors.Executor{"fake": fe},
		Log: discardLogger(), Library: env.lib, Incoming: env.incoming, Now: func() time.Time { return env.now }}
	// Удаляем записи state, чтобы проверка шла полным путём.
	if err := env.store.Set("trk_DUR", nil); err != nil {
		t.Fatal(err)
	}
	sum, err = eng2.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Present != 1 || sum.Processed != 0 {
		t.Fatalf("duration within tolerance: sum=%+v err=%v", sum, err)
	}
}

func TestEngineLimitOnlyAndPathTraversal(t *testing.T) {
	env := newTestEnv(t)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("content-" + r.URL.Path))
	}))
	defer srv.Close()
	mk := func(id string) model.Track {
		return model.Track{ID: "trk_" + id, ISRC: id, Title: id, DurationMS: 125434, Format: "flac",
			Path: "A/" + id + ".flac", Source: &model.Recipe{Type: "http", URL: srv.URL + "/" + id + ".flac"}}
	}
	tracks := []model.Track{mk("A"), mk("B"), mk("C")}
	eng := env.newEngine(nil)
	eng.Limit = 1
	sum, err := eng.RunPass(context.Background(), tracks)
	if err != nil || sum.Processed != 1 || sum.Done != 1 || requests.Load() != 1 {
		t.Fatalf("limit: sum=%+v requests=%d err=%v", sum, requests.Load(), err)
	}
	// Все три трека присутствуют в state: один done, остальные pending.
	if env.store.Get("trk_A").Status != model.StatusDone || env.store.Get("trk_B").Status != model.StatusPending ||
		env.store.Get("trk_C").Status != model.StatusPending {
		t.Fatalf("state после limit: A=%+v B=%+v C=%+v", env.store.Get("trk_A"), env.store.Get("trk_B"), env.store.Get("trk_C"))
	}
	// --only (нижний регистр) обрабатывает только B.
	eng.Limit = 0
	eng.Only = "b"
	sum, err = eng.RunPass(context.Background(), tracks)
	if err != nil || sum.Active != 1 || sum.Done != 1 || requests.Load() != 2 {
		t.Fatalf("only: sum=%+v requests=%d err=%v", sum, requests.Load(), err)
	}
	if env.store.Get("trk_B").Status != model.StatusDone || env.store.Get("trk_C").Status != model.StatusPending {
		t.Fatalf("state после only")
	}
	// --only списком через запятую обрабатывает несколько треков (альбом).
	eng.Only = "A,C"
	sum, err = eng.RunPass(context.Background(), tracks)
	if err != nil || sum.Active != 2 || sum.Done != 1 || requests.Load() != 3 {
		t.Fatalf("only list: sum=%+v requests=%d err=%v", sum, requests.Load(), err)
	}
	if env.store.Get("trk_C").Status != model.StatusDone {
		t.Fatalf("state после only list: C=%+v", env.store.Get("trk_C"))
	}

	// Path traversal: файл не должен выйти за пределы библиотеки.
	eng.Only = ""
	evil := model.Track{ID: "trk_EVIL", ISRC: "EVIL", Title: "evil", DurationMS: 125434, Format: "flac",
		Path: "../escape.flac", Source: &model.Recipe{Type: "http", URL: srv.URL + "/evil.flac"}}
	sum, err = eng.RunPass(context.Background(), []model.Track{evil})
	if err != nil || sum.RetryScheduled != 1 {
		t.Fatalf("traversal: sum=%+v err=%v", sum, err)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "library", "..", "escape.flac")); !os.IsNotExist(err) {
		t.Fatalf("path traversal сработал!")
	}
	if _, err := os.Stat(filepath.Join(env.lib, "escape.flac")); !os.IsNotExist(err) {
		t.Fatalf("файл не должен оказаться в корне библиотеки")
	}
}

func TestEngineDerivesPathWhenEmpty(t *testing.T) {
	env := newTestEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("audio"))
	}))
	defer srv.Close()
	track := model.Track{
		ID: "trk_DER", ISRC: "DER", Title: "Мой трек", Artists: []string{"Артист"},
		Album: "Альбом", AlbumArtist: "Артист", TrackNo: 7, DurationMS: 125434, Format: "flac",
		Source: &model.Recipe{Type: "http", URL: srv.URL + "/x"},
	}
	eng := env.newEngine(nil)
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Done != 1 {
		t.Fatalf("sum=%+v err=%v", sum, err)
	}
	rec := env.store.Get("trk_DER")
	want := "Артист/Альбом/07 - Мой трек.flac"
	if rec == nil || rec.ImportedPath != want {
		t.Fatalf("rec=%+v want path %q", rec, want)
	}
	if _, err := os.Stat(filepath.Join(env.lib, filepath.FromSlash(want))); err != nil {
		t.Fatalf("файл по выведенному пути не найден: %v", err)
	}
}

func TestEngineCanceledContextDoesNotBurnAttempts(t *testing.T) {
	env := newTestEnv(t)
	fe := &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		return model.FetchResult{}, ctx.Err()
	}}
	eng := env.newEngine(map[string]executors.Executor{"fake": fe})
	track := model.Track{ID: "trk_C", ISRC: "C", Title: "Cancel", Source: &model.Recipe{Type: "fake"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sum, err := eng.RunPass(ctx, []model.Track{track})
	if err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if sum.Canceled == 0 && sum.Processed == 0 {
		t.Fatalf("ожидалась отмена: %+v", sum)
	}
	if rec := env.store.Get("trk_C"); rec != nil && rec.Attempts != 0 {
		t.Fatalf("отмена не должна сжигать попытки: %+v", rec)
	}
}

func TestEngineYouTubeLossyForcedAndLosslessRejected(t *testing.T) {
	env := newTestEnv(t)
	env.setProbe("flac", 125434)
	yt := &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return model.FetchResult{}, err
		}
		p := filepath.Join(workDir, "out.audio")
		if err := os.WriteFile(p, []byte("audio"), 0o644); err != nil {
			return model.FetchResult{}, err
		}
		return model.FetchResult{Path: p, SourceType: "youtube"}, nil
	}}
	eng := env.newEngine(map[string]executors.Executor{"youtube": yt})
	ctx := context.Background()
	// 1) YouTube всегда помечается lossy, даже если ffprobe вернул flac-контейнер.
	okTrack := model.Track{ID: "trk_YT1", ISRC: "YT1", Title: "Y", DurationMS: 125434, Path: "A/y.flac",
		Source: &model.Recipe{Type: "youtube", VideoID: "v"}}
	sum, err := eng.RunPass(ctx, []model.Track{okTrack})
	if err != nil || sum.Done != 1 {
		t.Fatalf("youtube done: sum=%+v err=%v", sum, err)
	}
	rec := env.store.Get("trk_YT1")
	if rec == nil || !rec.Lossy || rec.SourceType != "youtube" {
		t.Fatalf("youtube должен быть lossy=true: %+v", rec)
	}
	// 2) При строгой политике lossless манифест ожидает lossless-формат — YouTube-рецепт отклоняется ДО exec.Fetch,
	//    сразу needs_manual (без скачивания и без 3 попыток).
	eng.Cfg.QualityPreference = config.QualityLossless
	losslessTrack := model.Track{ID: "trk_YT2", ISRC: "YT2", Title: "Y2", DurationMS: 125434, Format: "flac",
		Path: "A/y2.flac", Source: &model.Recipe{Type: "youtube", VideoID: "v"}}
	sum, err = eng.RunPass(ctx, []model.Track{losslessTrack})
	if err != nil || sum.NeedsManual != 1 || sum.RetryScheduled != 0 {
		t.Fatalf("youtube+flac: sum=%+v err=%v", sum, err)
	}
	if yt.calls != 1 {
		t.Fatalf("YouTube-исполнитель не должен вызываться для lossless-трека: calls=%d", yt.calls)
	}
	if r := env.store.Get("trk_YT2"); r == nil || !strings.Contains(r.LastError, "lossless") {
		t.Fatalf("ожидалась ошибка lossless-формата: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(env.lib, "A", "y2.flac")); !os.IsNotExist(err) {
		t.Fatalf("lossless-трек не должен импортироваться из YouTube: %v", err)
	}
	// 3) Рецепт обещает lossless (quality flac_16_44100) — тоже ManualError до запуска.
	promiseTrack := model.Track{ID: "trk_YT3", ISRC: "YT3", Title: "Y3", DurationMS: 125434,
		Path: "A/y3.flac", Source: &model.Recipe{Type: "youtube", VideoID: "v", Quality: "flac_16_44100"}}
	sum, err = eng.RunPass(ctx, []model.Track{promiseTrack})
	if err != nil || sum.NeedsManual != 1 || sum.RetryScheduled != 0 {
		t.Fatalf("youtube promise: sum=%+v err=%v", sum, err)
	}
	if yt.calls != 1 {
		t.Fatalf("YouTube-исполнитель не должен вызываться при обещании lossless: calls=%d", yt.calls)
	}
	if r := env.store.Get("trk_YT3"); r == nil || !strings.Contains(r.LastError, "обещает lossless") {
		t.Fatalf("ожидалась ошибка обещания lossless: %+v", r)
	}
}

func TestEngineManualRecipeFallsBackToAltSource(t *testing.T) {
	env := newTestEnv(t)
	env.setProbe("flac", 125434)
	// slskd.url задан, но без api_key/username/password → ManualError в do, а не failed.
	env.cfg.Slskd.URL = "http://127.0.0.1:1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http-audio"))
	}))
	defer srv.Close()
	eng := env.newEngine(nil)
	httpRecipe := model.Recipe{Type: "http", URL: srv.URL + "/x.flac"}
	tracks := []model.Track{
		{ID: "trk_MAN1", ISRC: "MAN1", Title: "M1", DurationMS: 125434, Format: "flac", Path: "A/m1.flac",
			Source: &model.Recipe{Type: "manual"}, AltSources: []model.Recipe{httpRecipe}},
		{ID: "trk_MAN2", ISRC: "MAN2", Title: "M2", DurationMS: 125434, Format: "flac", Path: "A/m2.flac",
			Source: &model.Recipe{Type: "soulseek", Query: "q"}, AltSources: []model.Recipe{httpRecipe}},
	}
	sum, err := eng.RunPass(context.Background(), tracks)
	if err != nil || sum.Done != 2 || sum.NeedsManual != 0 {
		t.Fatalf("manual fallback: sum=%+v err=%v", sum, err)
	}
	for _, id := range []string{"trk_MAN1", "trk_MAN2"} {
		rec := env.store.Get(id)
		if rec == nil || rec.Status != model.StatusDone || rec.SourceType != "http" {
			t.Fatalf("%s: %+v", id, rec)
		}
	}
	// Явный manual без альтернатив остаётся needs_manual.
	onlyManual := model.Track{ID: "trk_MAN3", ISRC: "MAN3", Title: "M3",
		Source: &model.Recipe{Type: "manual"}}
	sum, err = eng.RunPass(context.Background(), []model.Track{onlyManual})
	if err != nil || sum.NeedsManual != 1 {
		t.Fatalf("manual only: sum=%+v err=%v", sum, err)
	}
}

func TestEngineHTTPSecretQueryNotLeaked(t *testing.T) {
	env := newTestEnv(t)
	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	eng := env.newEngine(BuildExecutors(env.cfg, env.incoming, log))
	eng.Log = log
	// Сервер рвёт соединение: ошибка http.Client.Do содержит URL с query.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hj, ok := w.(http.Hijacker); ok {
			if c, _, err := hj.Hijack(); err == nil {
				_ = c.Close()
				return
			}
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	track := model.Track{ID: "trk_SEC", ISRC: "SEC", Title: "S", DurationMS: 125434, Format: "flac",
		Path: "A/s.flac", Source: &model.Recipe{Type: "http", URL: srv.URL + "/file.flac?token=SECRET_QUERY&sig=SECRET_SIG"}}
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.RetryScheduled != 1 {
		t.Fatalf("sum=%+v err=%v", sum, err)
	}
	if strings.Contains(logBuf.String(), "SECRET_") {
		t.Fatalf("секрет в логах: %s", logBuf.String())
	}
	rec := env.store.Get("trk_SEC")
	if rec == nil || strings.Contains(rec.LastError, "SECRET_") {
		t.Fatalf("секрет в LastError: %+v", rec)
	}
	stateBytes, err := os.ReadFile(env.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stateBytes), "SECRET_") {
		t.Fatalf("секрет в state-файле: %s", stateBytes)
	}
}

func TestEngineLocalPresenceChecksManifestSize(t *testing.T) {
	env := newTestEnv(t)
	content := "size-check-file"
	dest := filepath.Join(env.lib, "A", "size.flac")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	fe := &fakeExec{}
	eng := env.newEngine(map[string]executors.Executor{"fake": fe})
	track := model.Track{ID: "trk_SZ", ISRC: "SZ", Title: "S", Path: "A/size.flac", Format: "flac",
		DurationMS: 125434, SHA256: sha256Hex(content), SizeBytes: int64(len(content) + 1),
		Source: &model.Recipe{Type: "fake"}}
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Present != 0 || sum.Processed != 1 {
		t.Fatalf("несовпадение размера должно считать трек отсутствующим: sum=%+v err=%v", sum, err)
	}
	if err := env.store.Set("trk_SZ", nil); err != nil {
		t.Fatal(err)
	}
	track.SizeBytes = int64(len(content))
	sum, err = eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Present != 1 || sum.Processed != 0 {
		t.Fatalf("совпадающий размер должен считаться локальным: sum=%+v err=%v", sum, err)
	}
}

func TestEngineWorkdirHashAndCleanup(t *testing.T) {
	env := newTestEnv(t)
	r1 := model.Recipe{Type: "http", URL: "http://example.org/a.flac"}
	r2 := model.Recipe{Type: "http", URL: "http://example.org/b.flac"}
	if recipeHash(r1) == recipeHash(r2) {
		t.Fatal("хеш рецепта должен различаться для разных URL")
	}
	if n1, n2 := workDirName("trk_A", 0, r1), workDirName("trk_A", 0, r2); n1 == n2 {
		t.Fatalf("workdir должен содержать хеш рецепта: %q vs %q", n1, n2)
	}
	// После успешной загрузки workdir трека очищается.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("workdir-audio"))
	}))
	defer srv.Close()
	track := model.Track{ID: "trk_WD", ISRC: "WD", Title: "W", DurationMS: 125434, Format: "flac",
		Path: "A/w.flac", Source: &model.Recipe{Type: "http", URL: srv.URL + "/w.flac"}}
	eng := env.newEngine(nil)
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Done != 1 {
		t.Fatalf("sum=%+v err=%v", sum, err)
	}
	entries, err := os.ReadDir(filepath.Join(env.incoming, ".work"))
	if err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "trk_WD-") {
				t.Fatalf("workdir трека не очищен: %s", e.Name())
			}
		}
	}
}

func TestEngineYouTubeLosslessTrackFallsBackToAlt(t *testing.T) {
	env := newTestEnv(t)
	env.setProbe("flac", 125434)
	yt := &fakeExec{}
	eng := env.newEngine(map[string]executors.Executor{"youtube": yt})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http-audio"))
	}))
	defer srv.Close()
	// youtube-рецепт отваливается сразу ManualError, alt http успешен.
	track := model.Track{ID: "trk_ALT", ISRC: "ALT", Title: "Alt", DurationMS: 125434, Format: "flac",
		Path:       "A/alt.flac",
		Source:     &model.Recipe{Type: "youtube", VideoID: "v"},
		AltSources: []model.Recipe{{Type: "http", URL: srv.URL + "/x.flac"}}}
	// Подменяем http-исполнитель на реальный через BuildExecutors не выйдет (передан свой map),
	// поэтому используем отдельный engine с youtube+http.
	eng = env.newEngine(BuildExecutors(env.cfg, env.incoming, nil))
	eng.Executors["youtube"] = yt
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Done != 1 || sum.NeedsManual != 0 {
		t.Fatalf("sum=%+v err=%v", sum, err)
	}
	if yt.calls != 0 {
		t.Fatalf("youtube не должен вызываться: calls=%d", yt.calls)
	}
	if r := env.store.Get("trk_ALT"); r == nil || r.Status != model.StatusDone || r.SourceType != "http" {
		t.Fatalf("rec=%+v", r)
	}
}

func TestEngineLosslessSourceRejectsLossyFallback(t *testing.T) {
	env := newTestEnv(t)
	env.setProbe("opus", 125434)
	env.cfg.Retry.MaxAttempts = 1
	bad := &fakeExec{}
	alt := &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return model.FetchResult{}, err
		}
		p := filepath.Join(workDir, "lossy.opus")
		if err := os.WriteFile(p, []byte("opus"), 0o644); err != nil {
			return model.FetchResult{}, err
		}
		return model.FetchResult{Path: p, SourceType: "alt"}, nil
	}}
	eng := env.newEngine(map[string]executors.Executor{"bad": bad, "alt": alt})
	eng.Cfg.QualityPreference = config.QualityLossless
	track := model.Track{ID: "trk_SRC", ISRC: "SRC", Title: "Src", DurationMS: 125434,
		Path:       "A/src.opus",
		Source:     &model.Recipe{Type: "bad", Quality: "flac_16_44100"},
		AltSources: []model.Recipe{{Type: "alt"}}}
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.NeedsManual != 1 || sum.Done != 0 {
		t.Fatalf("sum=%+v err=%v", sum, err)
	}
	rec := env.store.Get("trk_SRC")
	if rec == nil || rec.Status != model.StatusNeedsManual || !strings.Contains(rec.LastError, "lossy") {
		t.Fatalf("rec=%+v", rec)
	}
	if _, err := os.Stat(filepath.Join(env.lib, "A", "src.opus")); !os.IsNotExist(err) {
		t.Fatalf("lossy-fallback не должен импортироваться при lossless-ожидании: %v", err)
	}
}

func TestEngineCanceledContextDoesNotAdvanceManualRecipes(t *testing.T) {
	env := newTestEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	alt := &fakeExec{}
	main := &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		cancel()
		return model.FetchResult{}, model.Manual("manual reason")
	}}
	eng := env.newEngine(map[string]executors.Executor{"main": main, "alt": alt})
	track := model.Track{ID: "trk_CAN", ISRC: "CAN", Title: "Cancel",
		Source: &model.Recipe{Type: "main"}, AltSources: []model.Recipe{{Type: "alt"}}}
	sum, err := eng.RunPass(ctx, []model.Track{track})
	if err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if main.calls != 1 || alt.calls != 0 || sum.Canceled != 1 {
		t.Fatalf("отмена не должна перебирать рецепты: main=%d alt=%d sum=%+v", main.calls, alt.calls, sum)
	}
	rec := env.store.Get("trk_CAN")
	if rec == nil || rec.Status != model.StatusPending || rec.RecipeIndex != 0 || rec.Attempts != 0 {
		t.Fatalf("rec=%+v", rec)
	}
}

func TestEngineSoundCloudLossyForcedAndLosslessRejected(t *testing.T) {
	env := newTestEnv(t)
	env.setProbe("flac", 125434)
	sc := &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			return model.FetchResult{}, err
		}
		p := filepath.Join(workDir, "out.audio")
		if err := os.WriteFile(p, []byte("audio"), 0o644); err != nil {
			return model.FetchResult{}, err
		}
		return model.FetchResult{Path: p, SourceType: "soundcloud"}, nil
	}}
	eng := env.newEngine(map[string]executors.Executor{"soundcloud": sc})
	ctx := context.Background()
	// 1) SoundCloud всегда помечается lossy, даже если ffprobe вернул flac-контейнер.
	okTrack := model.Track{ID: "trk_SC1", ISRC: "SC1", Title: "SC", DurationMS: 125434, Path: "A/sc.flac",
		Source: &model.Recipe{Type: "soundcloud", URL: "https://soundcloud.com/artist/track"}}
	sum, err := eng.RunPass(ctx, []model.Track{okTrack})
	if err != nil || sum.Done != 1 {
		t.Fatalf("soundcloud done: sum=%+v err=%v", sum, err)
	}
	rec := env.store.Get("trk_SC1")
	if rec == nil || !rec.Lossy || rec.SourceType != "soundcloud" {
		t.Fatalf("soundcloud должен быть lossy=true: %+v", rec)
	}
	// 2) При строгой политике lossless манифест ожидает lossless-формат — SoundCloud-рецепт отклоняется до exec.Fetch.
	eng.Cfg.QualityPreference = config.QualityLossless
	losslessTrack := model.Track{ID: "trk_SC2", ISRC: "SC2", Title: "SC2", DurationMS: 125434, Format: "flac",
		Path: "A/sc2.flac", Source: &model.Recipe{Type: "soundcloud", URL: "https://soundcloud.com/artist/track2"}}
	sum, err = eng.RunPass(ctx, []model.Track{losslessTrack})
	if err != nil || sum.NeedsManual != 1 || sum.RetryScheduled != 0 {
		t.Fatalf("soundcloud+flac: sum=%+v err=%v", sum, err)
	}
	if sc.calls != 1 {
		t.Fatalf("SoundCloud-исполнитель не должен вызываться для lossless-трека: calls=%d", sc.calls)
	}
	if r := env.store.Get("trk_SC2"); r == nil || !strings.Contains(r.LastError, "lossless") {
		t.Fatalf("ожидалась ошибка lossless-формата: %+v", r)
	}
	// 3) Рецепт обещает lossless — тоже ManualError до запуска.
	promiseTrack := model.Track{ID: "trk_SC3", ISRC: "SC3", Title: "SC3", DurationMS: 125434,
		Path: "A/sc3.flac", Source: &model.Recipe{Type: "soundcloud", URL: "https://soundcloud.com/artist/track3", Quality: "flac_16_44100"}}
	sum, err = eng.RunPass(ctx, []model.Track{promiseTrack})
	if err != nil || sum.NeedsManual != 1 || sum.RetryScheduled != 0 {
		t.Fatalf("soundcloud promise: sum=%+v err=%v", sum, err)
	}
	if sc.calls != 1 {
		t.Fatalf("SoundCloud-исполнитель не должен вызываться при обещании lossless: calls=%d", sc.calls)
	}
	if r := env.store.Get("trk_SC3"); r == nil || !strings.Contains(r.LastError, "обещает lossless") {
		t.Fatalf("ожидалась ошибка обещания lossless: %+v", r)
	}
	// 4) Fallback на alt http для lossless-контракта: soundcloud пропускается, http скачивает flac.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http-flac-audio"))
	}))
	defer srv.Close()
	sc.calls = 0
	eng2 := env.newEngine(BuildExecutors(env.cfg, env.incoming, nil))
	eng2.Executors["soundcloud"] = sc
	fallbackTrack := model.Track{ID: "trk_SC4", ISRC: "SC4", Title: "SC4", DurationMS: 125434, Format: "flac",
		Path:       "A/sc4.flac",
		Source:     &model.Recipe{Type: "soundcloud", URL: "https://soundcloud.com/artist/track4"},
		AltSources: []model.Recipe{{Type: "http", URL: srv.URL + "/track.flac"}}}
	sum, err = eng2.RunPass(ctx, []model.Track{fallbackTrack})
	if err != nil || sum.Done != 1 || sum.NeedsManual != 0 {
		t.Fatalf("soundcloud fallback: sum=%+v err=%v", sum, err)
	}
	if sc.calls != 0 {
		t.Fatalf("soundcloud не должен вызываться для lossless-контракта: calls=%d", sc.calls)
	}
	if r := env.store.Get("trk_SC4"); r == nil || r.Status != model.StatusDone || r.SourceType != "http" {
		t.Fatalf("fallback rec=%+v", r)
	}
}

func TestEngineCleanupAfterFetchOnVerifyFailRetryAndAlt(t *testing.T) {
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	t.Run("verify fail исчерпание попыток вызывает Cleanup", func(t *testing.T) {
		env := newTestEnv(t)
		env.setProbe("mp3", 125434) // не совпадает с flac
		env.cfg.Retry.MaxAttempts = 1
		ft := &fakeTorrentExec{hash: hash}
		eng := env.newEngine(map[string]executors.Executor{"torrent": ft})
		track := model.Track{ID: "trk_TCF1", ISRC: "TCF1", Title: "C", DurationMS: 125434, Format: "flac",
			Path: "A/c1.flac", Source: &model.Recipe{Type: "torrent", InfoHash: hash}}
		sum, err := eng.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.Failed != 1 {
			t.Fatalf("sum=%+v err=%v", sum, err)
		}
		if ft.fetchCalls != 1 || ft.cleanupCalls != 1 {
			t.Fatalf("ожидался Cleanup после успешного Fetch при ошибке Verify: fetch=%d cleanup=%d", ft.fetchCalls, ft.cleanupCalls)
		}
		rec := env.store.Get("trk_TCF1")
		if rec == nil || rec.Status != model.StatusFailed || rec.CleanupHash != "" {
			t.Fatalf("rec=%+v", rec)
		}
		if rec.TorrentHash != hash {
			t.Fatalf("хеш торрента должен сохраняться в state: %+v", rec)
		}
	})

	t.Run("retry того же рецепта: Cleanup и восстановление хеша", func(t *testing.T) {
		env := newTestEnv(t)
		env.setProbe("mp3", 125434)
		env.cfg.Retry.MaxAttempts = 2
		ft := &fakeTorrentExec{hash: hash}
		eng := env.newEngine(map[string]executors.Executor{"torrent": ft})
		track := model.Track{ID: "trk_TCF2", ISRC: "TCF2", Title: "C2", DurationMS: 125434, Format: "flac",
			Path: "A/c2.flac", Source: &model.Recipe{Type: "torrent", InfoHash: hash}}
		sum, err := eng.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.RetryScheduled != 1 {
			t.Fatalf("pass1 sum=%+v err=%v", sum, err)
		}
		if ft.cleanupCalls != 1 {
			t.Fatalf("Cleanup на ошибке Verify: cleanupCalls=%d", ft.cleanupCalls)
		}
		rec := env.store.Get("trk_TCF2")
		if rec == nil || rec.TorrentHash != hash || rec.CleanupHash != "" {
			t.Fatalf("state после retry: %+v", rec)
		}
		// Имитируем рестарт: новый executor без in-memory хеша и новый Engine на том же state.
		env.now = env.now.Add(11 * time.Millisecond)
		env.setProbe("flac", 125434)
		ft2 := &fakeTorrentExec{}
		eng2 := env.newEngine(map[string]executors.Executor{"torrent": ft2})
		sum, err = eng2.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.Done != 1 {
			t.Fatalf("pass2 sum=%+v err=%v", sum, err)
		}
		if len(ft2.restored) == 0 || ft2.restored[0] != hash {
			t.Fatalf("после рестарта хеш должен восстанавливаться из state: %v", ft2.restored)
		}
		if ft2.cleanupCalls != 1 {
			t.Fatalf("Cleanup после успешного импорта: cleanupCalls=%d", ft2.cleanupCalls)
		}
		rec = env.store.Get("trk_TCF2")
		if rec == nil || rec.Status != model.StatusDone || rec.CleanupHash != "" {
			t.Fatalf("rec=%+v", rec)
		}
	})

	t.Run("переход на alt-рецепт вызывает Cleanup старого", func(t *testing.T) {
		env := newTestEnv(t)
		env.setProbe("mp3", 125434)
		env.cfg.Retry.MaxAttempts = 1
		ft := &fakeTorrentExec{hash: hash}
		eng := env.newEngine(map[string]executors.Executor{"torrent": ft})
		track := model.Track{ID: "trk_TCF3", ISRC: "TCF3", Title: "C3", DurationMS: 125434, Format: "flac",
			Path:       "A/c3.flac",
			Source:     &model.Recipe{Type: "torrent", InfoHash: hash},
			AltSources: []model.Recipe{{Type: "manual"}}}
		sum, err := eng.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.NeedsManual != 1 {
			t.Fatalf("sum=%+v err=%v", sum, err)
		}
		if ft.fetchCalls != 1 || ft.cleanupCalls != 1 {
			t.Fatalf("Cleanup при уходе с рецепта: fetch=%d cleanup=%d", ft.fetchCalls, ft.cleanupCalls)
		}
	})

	t.Run("ошибка Cleanup после успешного импорта сохраняется и повторяется", func(t *testing.T) {
		env := newTestEnv(t)
		env.setProbe("flac", 125434)
		env.cfg.Retry.MaxAttempts = 1
		ft := &fakeTorrentExec{hash: hash, cleanupErrs: 1}
		eng := env.newEngine(map[string]executors.Executor{"torrent": ft})
		track := model.Track{ID: "trk_TCF5", ISRC: "TCF5", Title: "C5", DurationMS: 125434, Format: "flac",
			Path: "A/c5.flac", Source: &model.Recipe{Type: "torrent", InfoHash: hash}}
		sum, err := eng.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.Done != 1 {
			t.Fatalf("pass1 sum=%+v err=%v", sum, err)
		}
		rec := env.store.Get("trk_TCF5")
		if rec == nil || rec.Status != model.StatusDone || rec.CleanupHash != hash {
			t.Fatalf("ошибка Cleanup после импорта должна сохраняться в state: %+v", rec)
		}
		sum, err = eng.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.Present != 1 {
			t.Fatalf("pass2 sum=%+v err=%v", sum, err)
		}
		if ft.hashCleanupCalls != 1 || len(ft.hashCleanups) != 1 || ft.hashCleanups[0] != hash {
			t.Fatalf("повторная очистка done-трека по hash: calls=%d hashes=%v", ft.hashCleanupCalls, ft.hashCleanups)
		}
		rec = env.store.Get("trk_TCF5")
		if rec == nil || rec.CleanupHash != "" {
			t.Fatalf("CleanupHash должен очищаться: %+v", rec)
		}
	})

	t.Run("ошибка Cleanup сохраняется и повторяется на следующем проходе", func(t *testing.T) {
		env := newTestEnv(t)
		env.setProbe("mp3", 125434)
		env.cfg.Retry.MaxAttempts = 1
		ft := &fakeTorrentExec{hash: hash, cleanupErrs: 1}
		eng := env.newEngine(map[string]executors.Executor{"torrent": ft})
		track := model.Track{ID: "trk_TCF4", ISRC: "TCF4", Title: "C4", DurationMS: 125434, Format: "flac",
			Path: "A/c4.flac", Source: &model.Recipe{Type: "torrent", InfoHash: hash}}
		sum, err := eng.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.Failed != 1 {
			t.Fatalf("pass1 sum=%+v err=%v", sum, err)
		}
		rec := env.store.Get("trk_TCF4")
		if rec == nil || rec.CleanupHash != hash {
			t.Fatalf("ошибка Cleanup должна сохраняться в state: %+v", rec)
		}
		sum, err = eng.RunPass(context.Background(), []model.Track{track})
		if err != nil {
			t.Fatalf("pass2 err=%v", err)
		}
		_ = sum
		if ft.hashCleanupCalls != 1 || len(ft.hashCleanups) != 1 || ft.hashCleanups[0] != hash {
			t.Fatalf("повторная очистка по hash: calls=%d hashes=%v", ft.hashCleanupCalls, ft.hashCleanups)
		}
		rec = env.store.Get("trk_TCF4")
		if rec == nil || rec.CleanupHash != "" {
			t.Fatalf("CleanupHash должен очищаться после успешного повтора: %+v", rec)
		}
	})
}

func TestEngineProxySecretNotInLastErrorOrState(t *testing.T) {
	env := newTestEnv(t)
	const secret = "SECRET_ENGINE_PROXY_42"
	const proxyURL = "socks5://user:" + secret + "@127.0.0.1:1080"
	bin := t.TempDir()
	script := filepath.Join(bin, "yt-dlp-fail")
	body := "#!/bin/sh\necho 'ERROR proxy " + proxyURL + " args: ' \"$*\" >&2\nexit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	env.cfg.YouTube.Proxy = proxyURL
	env.cfg.YouTube.Bin = script
	env.cfg.Retry.MaxAttempts = 1
	var logBuf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	eng := env.newEngine(nil)
	eng.Log = log
	eng.Executors = BuildExecutors(env.cfg, env.incoming, log)
	track := model.Track{ID: "trk_PX", ISRC: "PX", Title: "Proxy", DurationMS: 125434,
		Source: &model.Recipe{Type: "youtube", VideoID: "v"}}
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Failed != 1 {
		t.Fatalf("sum=%+v err=%v", sum, err)
	}
	rec := env.store.Get("trk_PX")
	if rec == nil || !strings.Contains(rec.LastError, "yt-dlp завершился") {
		t.Fatalf("rec=%+v", rec)
	}
	if strings.Contains(rec.LastError, secret) || strings.Contains(rec.LastError, proxyURL) {
		t.Fatalf("секрет прокси в LastError: %q", rec.LastError)
	}
	stateBytes, err := os.ReadFile(env.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stateBytes), secret) || strings.Contains(string(stateBytes), proxyURL) {
		t.Fatalf("секрет прокси в state: %s", stateBytes)
	}
	logs := logBuf.String()
	if strings.Contains(logs, secret) || strings.Contains(logs, proxyURL) {
		t.Fatalf("секрет прокси в логах: %s", logs)
	}
	if !strings.Contains(logs, `"proxy":"on"`) {
		t.Fatalf("в логах должен быть только proxy=on: %s", logs)
	}
}

func TestBuildExecutorsIncludesSoundCloud(t *testing.T) {
	cfg := config.Default()
	execs := BuildExecutors(cfg, t.TempDir(), nil)
	for _, typ := range []string{"torrent", "youtube", "soundcloud", "soulseek", "http"} {
		if execs[typ] == nil {
			t.Errorf("BuildExecutors не зарегистрировал %q", typ)
		}
	}
}

func TestRemoveTrackWorkdirsExactMatch(t *testing.T) {
	env := newTestEnv(t)
	work := filepath.Join(env.incoming, ".work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	valid := "trk_A-0-0123456789abcdef"
	others := []string{
		"trk_A-notaworkdir",
		"trk_A-0-xyz",
		"trk_A-0-0123456789abcde",
		"trk_A-x-0123456789abcdef",
		"trk_AB-0-0123456789abcdef",
	}
	for _, d := range append([]string{valid}, others...) {
		if err := os.MkdirAll(filepath.Join(work, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	eng := &Engine{Incoming: env.incoming}
	eng.removeTrackWorkdirs("trk_A")
	if _, err := os.Stat(filepath.Join(work, valid)); !os.IsNotExist(err) {
		t.Fatalf("валидный workdir трека не удалён: %v", err)
	}
	for _, d := range others {
		if _, err := os.Stat(filepath.Join(work, d)); err != nil {
			t.Fatalf("посторонний каталог %s удалён: %v", d, err)
		}
	}
}

func readLogFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(data)
}

func TestEngineTaggingWithCoverAndManifestSHA(t *testing.T) {
	env := newTestEnv(t)
	content := "fake-audio-tagged"
	var requests, coverRequests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	coverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coverRequests.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("cover-jpeg-bytes"))
	}))
	defer coverSrv.Close()
	t.Setenv("FAKE_TAG_MARK", "1")
	var logBuf bytes.Buffer
	track := model.Track{
		ID: "trk_TAG1", ISRC: "TAG1", Title: "Track", Artists: []string{"Artist", "Guest"},
		Album: "Album", AlbumArtist: "Artist", ReleaseDate: "2024-05-01", TrackNo: 2, DiscNo: 1,
		RecordLabel: "Label", Lyrics: "line1\nline2", ArtworkURL: coverSrv.URL + "/cover.jpg",
		DurationMS: 125434, Format: "flac", Path: "Artist/Album/01 - Track.flac",
		SHA256: sha256Hex(content), SizeBytes: int64(len(content)),
		Source: &model.Recipe{Type: "http", URL: srv.URL + "/track.flac"},
	}
	eng := env.newEngine(nil)
	eng.Log = slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	eng.Tagger = tagwriter.New(env.cfg.Tagging, eng.Log)
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Done != 1 {
		t.Fatalf("RunPass: sum=%+v err=%v log=%s", sum, err, logBuf.String())
	}
	dest := filepath.Join(env.lib, "Artist", "Album", "01 - Track.flac")
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != content+"TAGGED" {
		t.Fatalf("протегированный файл: %q %v", data, err)
	}
	rec := env.store.Get("trk_TAG1")
	if rec == nil || rec.Status != model.StatusDone {
		t.Fatalf("rec=%+v", rec)
	}
	if rec.SHA256 != sha256Hex(content+"TAGGED") || rec.ManifestSHA256 != sha256Hex(content) ||
		rec.SizeBytes != int64(len(content)+len("TAGGED")) {
		t.Fatalf("rec sha/manifest/size=%+v", rec)
	}
	calls := readLogFile(t, env.ffmpegLog)
	if !strings.Contains(calls, "-disposition:v:0 attached_pic") || !strings.Contains(calls, "-map 1:v:0") {
		t.Fatalf("tagger не передал обложку в ffmpeg: %s", calls)
	}
	if !strings.Contains(calls, ".ponify-tmp-") {
		t.Fatalf("нет временного выходного файла в аргументах: %s", calls)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "теги записаны") || !strings.Contains(logs, `"has_cover":true`) ||
		!strings.Contains(logs, `"cover_bytes":16`) || !strings.Contains(logs, `"lyrics":true`) {
		t.Fatalf("лог тегирования: %s", logs)
	}
	// Повторный проход с манифестными sha256/size_bytes считает файл присутствующим.
	sum, err = eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Present != 1 || sum.Processed != 0 || requests.Load() != 1 || coverRequests.Load() != 1 {
		t.Fatalf("второй проход: sum=%+v requests=%d cover=%d err=%v", sum, requests.Load(), coverRequests.Load(), err)
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("файл пропал: %v", err)
	}
}

func TestEngineTaggingManifestSizeOnlyStillPresentNextPass(t *testing.T) {
	env := newTestEnv(t)
	content := "size-only-audio"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	t.Setenv("FAKE_TAG_MARK", "1")
	track := model.Track{
		ID: "trk_TAG2", ISRC: "TAG2", Title: "Track", Artists: []string{"Artist"},
		DurationMS: 125434, Format: "flac", Path: "A/size.flac",
		SizeBytes: int64(len(content)),
		Source:    &model.Recipe{Type: "http", URL: srv.URL + "/t.flac"},
	}
	eng := env.newEngine(nil)
	if sum, err := eng.RunPass(context.Background(), []model.Track{track}); err != nil || sum.Done != 1 {
		t.Fatalf("RunPass: %+v %v", sum, err)
	}
	rec := env.store.Get("trk_TAG2")
	if rec == nil || rec.ManifestSizeBytes != int64(len(content)) {
		t.Fatalf("rec=%+v", rec)
	}
	if sum, err := eng.RunPass(context.Background(), []model.Track{track}); err != nil || sum.Present != 1 || sum.Processed != 0 {
		t.Fatalf("второй проход: %+v %v", sum, err)
	}
}

func TestEngineTaggingErrorDoesNotFailImport(t *testing.T) {
	env := newTestEnv(t)
	content := "audio-untagged"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	t.Setenv("FAKE_TAG_FAIL", "1")
	track := model.Track{
		ID: "trk_TAG3", ISRC: "TAG3", Title: "Track", Artists: []string{"Artist"},
		DurationMS: 125434, Format: "flac", Path: "A/fail.flac",
		Source: &model.Recipe{Type: "http", URL: srv.URL + "/t.flac"},
	}
	var logBuf bytes.Buffer
	eng := env.newEngine(nil)
	eng.Log = slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	// Tagger создаётся с логом движка, чтобы проверить Warn.
	eng.Tagger = tagwriter.New(env.cfg.Tagging, eng.Log)
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Done != 1 {
		t.Fatalf("ошибка тегирования не должна ломать импорт: sum=%+v err=%v", sum, err)
	}
	dest := filepath.Join(env.lib, "A", "fail.flac")
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != content {
		t.Fatalf("файл должен быть импортирован без тегов: %q %v", data, err)
	}
	rec := env.store.Get("trk_TAG3")
	if rec == nil || rec.Status != model.StatusDone || rec.SHA256 != sha256Hex(content) || rec.ManifestSHA256 != "" {
		t.Fatalf("rec=%+v", rec)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "ffmpeg не записал теги") || !strings.Contains(logs, "запись тегов/обложки не удалась") {
		t.Fatalf("ожидался Warn о тегировании: %s", logs)
	}
}

func TestEngineTaggingDisabledSkipsFFmpegAndCover(t *testing.T) {
	env := newTestEnv(t)
	env.cfg.Tagging.Enabled = false
	content := "audio-disabled"
	var coverRequests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	coverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coverRequests.Add(1)
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpg"))
	}))
	defer coverSrv.Close()
	t.Setenv("FAKE_TAG_MARK", "1")
	track := model.Track{
		ID: "trk_TAG4", ISRC: "TAG4", Title: "Track", Artists: []string{"Artist"},
		ArtworkURL: coverSrv.URL + "/cover.jpg", DurationMS: 125434, Format: "flac",
		Path: "A/off.flac", Source: &model.Recipe{Type: "http", URL: srv.URL + "/t.flac"},
	}
	eng := env.newEngine(nil)
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Done != 1 {
		t.Fatalf("RunPass: %+v %v", sum, err)
	}
	dest := filepath.Join(env.lib, "A", "off.flac")
	if data, _ := os.ReadFile(dest); string(data) != content {
		t.Fatalf("файл должен быть без тегов: %q", data)
	}
	if calls := readLogFile(t, env.ffmpegLog); calls != "" {
		t.Fatalf("ffmpeg тегирования не должен вызываться: %s", calls)
	}
	if coverRequests.Load() != 0 {
		t.Fatalf("обложка не должна скачиваться: %d", coverRequests.Load())
	}
}

func TestEngineTaggingMissingFFmpegWarnsButImports(t *testing.T) {
	env := newTestEnv(t)
	env.cfg.Tagging.FFmpeg = filepath.Join(t.TempDir(), "no-such-ffmpeg")
	content := "audio-no-ffmpeg"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	track := model.Track{
		ID: "trk_TAG5", ISRC: "TAG5", Title: "Track", Artists: []string{"Artist"},
		DurationMS: 125434, Format: "flac", Path: "A/nobin.flac",
		Source: &model.Recipe{Type: "http", URL: srv.URL + "/t.flac"},
	}
	var logBuf bytes.Buffer
	eng := env.newEngine(nil)
	eng.Log = slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	eng.Tagger = tagwriter.New(env.cfg.Tagging, eng.Log)
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Done != 1 {
		t.Fatalf("RunPass: %+v %v", sum, err)
	}
	if !strings.Contains(logBuf.String(), "запись тегов/обложки не удалась") {
		t.Fatalf("нет Warn: %s", logBuf.String())
	}
	if data, _ := os.ReadFile(filepath.Join(env.lib, "A", "nobin.flac")); string(data) != content {
		t.Fatalf("файл изменён: %q", data)
	}
}

func TestEngineManifestSameSizeDifferentSHAIsNotPresent(t *testing.T) {
	env := newTestEnv(t)
	content := "audio-manifest-checks"
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	t.Setenv("FAKE_TAG_MARK", "1")
	base := model.Track{
		ID: "trk_TAG_SHA", ISRC: "TAGSHA1", Title: "Track", Artists: []string{"Artist"},
		DurationMS: 125434, Format: "flac", Path: "A/check.flac",
		SHA256: sha256Hex(content), SizeBytes: int64(len(content)),
		Source: &model.Recipe{Type: "http", URL: srv.URL + "/t.flac"},
	}
	eng := env.newEngine(nil)
	if sum, err := eng.RunPass(context.Background(), []model.Track{base}); err != nil || sum.Done != 1 {
		t.Fatalf("первый проход: %+v %v", sum, err)
	}
	rec := env.store.Get("trk_TAG_SHA")
	if rec == nil || rec.ManifestSHA256 != sha256Hex(content) || rec.ManifestSizeBytes != int64(len(content)) {
		t.Fatalf("rec=%+v", rec)
	}
	// Тот же размер, что в манифесте (и manifest_size_bytes), но другой SHA256.
	wrong := base
	wrong.SHA256 = strings.Repeat("b", 64)
	if wrong.SHA256 == base.SHA256 {
		t.Fatal("тестовый SHA должен отличаться")
	}
	sum, err := eng.RunPass(context.Background(), []model.Track{wrong})
	if err != nil {
		t.Fatalf("второй проход: %v", err)
	}
	if sum.Present != 0 || sum.Processed != 1 || requests.Load() != 2 {
		t.Fatalf("трек с тем же размером, но другим SHA не должен считаться present: sum=%+v requests=%d", sum, requests.Load())
	}
}

func TestEngineTamperedTaggedFileIsNotPresent(t *testing.T) {
	env := newTestEnv(t)
	content := "audio-tamper-check"
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(content))
	}))
	defer srv.Close()
	t.Setenv("FAKE_TAG_MARK", "1")
	track := model.Track{
		ID: "trk_TAG_TAMPER", ISRC: "TAGTAMPER", Title: "Track", Artists: []string{"Artist"},
		DurationMS: 125434, Format: "flac", Path: "A/tamper.flac",
		SHA256: sha256Hex(content), SizeBytes: int64(len(content)),
		Source: &model.Recipe{Type: "http", URL: srv.URL + "/t.flac"},
	}
	eng := env.newEngine(nil)
	if sum, err := eng.RunPass(context.Background(), []model.Track{track}); err != nil || sum.Done != 1 {
		t.Fatalf("первый проход: %+v %v", sum, err)
	}
	rec := env.store.Get("trk_TAG_TAMPER")
	if rec == nil {
		t.Fatal("нет записи state")
	}
	dest := filepath.Join(env.lib, "A", "tamper.flac")
	// Файл изменён локально: тот же размер, что у протегированного rec, но другой контент и mtime.
	tampered := strings.Repeat("x", int(rec.SizeBytes))
	if err := os.WriteFile(dest, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(dest, future, future); err != nil {
		t.Fatal(err)
	}
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil {
		t.Fatalf("второй проход: %v", err)
	}
	if sum.Present != 0 || sum.Processed != 1 || requests.Load() != 2 {
		t.Fatalf("изменённый протегированный файл не должен считаться present: sum=%+v requests=%d", sum, requests.Load())
	}
	rec2 := env.store.Get("trk_TAG_TAMPER")
	if rec2 == nil || rec2.Status != model.StatusDone || rec2.SHA256 != sha256Hex(content+"TAGGED") {
		t.Fatalf("после повторной загрузки rec=%+v", rec2)
	}
}

func TestEngineQualityPolicyBestLosslessLossy(t *testing.T) {
	makeExec := func(sourceType string, fail bool, order *[]string) executors.Executor {
		return &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
			*order = append(*order, sourceType)
			if fail {
				return model.FetchResult{}, errors.New("boom")
			}
			_ = os.MkdirAll(workDir, 0o755)
			p := filepath.Join(workDir, "out.audio")
			_ = os.WriteFile(p, []byte("data-"+sourceType), 0o644)
			return model.FetchResult{Path: p, SourceType: sourceType}, nil
		}}
	}

	t.Run("best: lossless первым, fallback на lossy при сбое", func(t *testing.T) {
		env := newTestEnv(t)
		env.cfg.Retry.MaxAttempts = 1
		env.cfg.QualityPreference = config.QualityBest
		env.setProbe("opus", 125434)
		var order []string
		eng := env.newEngine(map[string]executors.Executor{
			"torrent": makeExec("torrent", true, &order),
			"youtube": makeExec("youtube", false, &order),
		})
		track := model.Track{
			ID: "trk_Q1", ISRC: "Q1", Title: "Q1", DurationMS: 125434, Format: "flac", Path: "A/q1.flac",
			Source:     &model.Recipe{Type: "youtube", VideoID: "v"},
			AltSources: []model.Recipe{{Type: "torrent", InfoHash: "abc"}},
		}
		sum, err := eng.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.Done != 1 {
			t.Fatalf("sum=%+v err=%v", sum, err)
		}
		if len(order) != 2 || order[0] != "torrent" || order[1] != "youtube" {
			t.Fatalf("ожидался порядок [torrent youtube], получено %v", order)
		}
	})

	t.Run("lossy: приоритет lossy перед lossless", func(t *testing.T) {
		env := newTestEnv(t)
		env.cfg.QualityPreference = config.QualityLossy
		env.setProbe("opus", 125434)
		var order []string
		eng := env.newEngine(map[string]executors.Executor{
			"torrent": makeExec("torrent", false, &order),
			"youtube": makeExec("youtube", false, &order),
		})
		track := model.Track{
			ID: "trk_Q2", ISRC: "Q2", Title: "Q2", DurationMS: 125434, Format: "flac", Path: "A/q2.flac",
			Source:     &model.Recipe{Type: "torrent", InfoHash: "abc", Quality: "flac_16_44100"},
			AltSources: []model.Recipe{{Type: "youtube", VideoID: "v"}},
		}
		sum, err := eng.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.Done != 1 {
			t.Fatalf("sum=%+v err=%v", sum, err)
		}
		if len(order) != 1 || order[0] != "youtube" {
			t.Fatalf("ожидался приоритет youtube, получено %v", order)
		}
	})

	t.Run("lossless: строгий отказ при отсутствии lossless", func(t *testing.T) {
		env := newTestEnv(t)
		env.cfg.QualityPreference = config.QualityLossless
		var order []string
		eng := env.newEngine(map[string]executors.Executor{
			"youtube": makeExec("youtube", false, &order),
		})
		track := model.Track{
			ID: "trk_Q3", ISRC: "Q3", Title: "Q3", DurationMS: 125434, Path: "A/q3.opus",
			Source: &model.Recipe{Type: "youtube", VideoID: "v"},
		}
		sum, err := eng.RunPass(context.Background(), []model.Track{track})
		if err != nil || sum.NeedsManual != 1 || len(order) != 0 {
			t.Fatalf("sum=%+v err=%v order=%v", sum, err, order)
		}
		if rec := env.store.Get("trk_Q3"); rec == nil || !strings.Contains(rec.LastError, "lossless_unavailable") {
			t.Fatalf("rec=%+v", rec)
		}
	})
}

func TestEngineForceIgnoresBackoffAndNeedsManual(t *testing.T) {
	env := newTestEnv(t)
	env.setProbe("flac", 125434)
	failNext := true
	exec := &fakeExec{fn: func(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
		if failNext {
			return model.FetchResult{}, errors.New("temp error")
		}
		_ = os.MkdirAll(workDir, 0o755)
		p := filepath.Join(workDir, "ok.flac")
		_ = os.WriteFile(p, []byte("flac"), 0o644)
		return model.FetchResult{Path: p, SourceType: "http"}, nil
	}}
	eng := env.newEngine(map[string]executors.Executor{"http": exec})
	track := model.Track{
		ID: "trk_F1", ISRC: "F1", Title: "F1", DurationMS: 125434, Path: "A/f1.flac",
		Source: &model.Recipe{Type: "http", URL: "https://example.com/f1.flac"},
	}
	sum, err := eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.RetryScheduled != 1 {
		t.Fatalf("первый проход: sum=%+v err=%v", sum, err)
	}
	failNext = false
	// Без Force — пропуск по NextRetryAt.
	sum, err = eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Skipped != 1 {
		t.Fatalf("без force должен быть skipped: sum=%+v err=%v", sum, err)
	}
	// С Force — игнорирует NextRetryAt и скачивает.
	eng.Force = true
	sum, err = eng.RunPass(context.Background(), []model.Track{track})
	if err != nil || sum.Done != 1 {
		t.Fatalf("с force должен скачаться: sum=%+v err=%v", sum, err)
	}
}

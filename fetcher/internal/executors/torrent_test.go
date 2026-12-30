package executors

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
)

type torrentMock struct {
	mu            sync.Mutex
	hash          string
	files         []map[string]any
	progress      float64
	state         string
	stopState     string
	savePath      string
	paused        bool
	stoppedAdd    bool
	started       int
	stopped       int
	deleted       int
	delFiles      bool
	prioLog       []string
	addedURLs     string
	order         []string
	filesCalls    int
	filesRequests int
	infoRequests  int
	filesDelay    int
	filesEmpty    bool
	failFilesAt   int
	failInfoAt    int
	progressPlan  []float64
	failPrio      bool
	exists        bool
	loggedIn      bool
	filesAtStop   []int

	addCalls            int
	added               bool
	listCalls           int
	listAfterAdd        int
	hashAppearAfterList int
	failListHashesAt    int
	extraNewHashes      []string
	stoppedHashes       []string
	deletedHashes       []string
}

func (m *torrentMock) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "ok", Path: "/"})
		_, _ = w.Write([]byte("Ok."))
	})
	auth := func(w http.ResponseWriter, r *http.Request) bool {
		if _, err := r.Cookie("SID"); err != nil {
			w.WriteHeader(http.StatusForbidden)
			return false
		}
		return true
	}
	mux.HandleFunc("/api/v2/torrents/add", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		_ = r.ParseForm()
		m.mu.Lock()
		defer m.mu.Unlock()
		m.order = append(m.order, "add")
		m.addCalls++
		m.added = true
		m.addedURLs = r.Form.Get("urls")
		m.savePath = r.Form.Get("savepath")
		m.paused = r.Form.Get("paused") == "true"
		m.stoppedAdd = r.Form.Get("stopped") == "true"
		m.state = "downloading"
		m.exists = true
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		hashesParam := r.URL.Query().Get("hashes")
		if hashesParam == "" {
			// ListHashes: имитируем асинхронное появление .torrent-URL в списке торрентов.
			m.listCalls++
			if m.failListHashesAt > 0 && m.listCalls == m.failListHashesAt {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if m.added {
				m.listAfterAdd++
			}
			var list []map[string]any
			if m.added && m.listAfterAdd > m.hashAppearAfterList {
				if m.hash != "" {
					list = append(list, map[string]any{"hash": m.hash})
				}
				for _, h := range m.extraNewHashes {
					list = append(list, map[string]any{"hash": h})
				}
			}
			if list == nil {
				list = []map[string]any{}
			}
			_ = json.NewEncoder(w).Encode(list)
			return
		}
		m.infoRequests++
		if m.failInfoAt > 0 && m.infoRequests == m.failInfoAt {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if hashesParam != m.hash || !m.exists {
			_ = json.NewEncoder(w).Encode([]any{})
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"hash": m.hash, "name": "album", "save_path": m.savePath, "state": m.state,
			"progress": m.progress, "size": 1000, "downloaded": int64(m.progress * 1000),
		}})
	})
	mux.HandleFunc("/api/v2/torrents/files", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.order = append(m.order, "files")
		m.filesRequests++
		if m.failFilesAt > 0 && m.filesRequests == m.failFilesAt {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if m.filesEmpty || m.filesRequests <= m.filesDelay {
			_ = json.NewEncoder(w).Encode([]any{})
			return
		}
		if len(m.progressPlan) > 0 && len(m.files) > 0 {
			idx := m.filesCalls
			if idx >= len(m.progressPlan) {
				idx = len(m.progressPlan) - 1
			}
			m.filesCalls++
			m.files[0]["progress"] = m.progressPlan[idx]
		}
		_ = json.NewEncoder(w).Encode(m.files)
	})
	mux.HandleFunc("/api/v2/torrents/filePrio", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		_ = r.ParseForm()
		m.mu.Lock()
		if m.failPrio {
			m.mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		m.order = append(m.order, "filePrio")
		m.prioLog = append(m.prioLog, r.Form.Get("id")+":"+r.Form.Get("priority"))
		m.mu.Unlock()
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/torrents/start", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		m.order = append(m.order, "start")
		m.started++
		if m.state != "" && m.state != "uploading" && m.state != "stalledUP" && m.state != "forcedUP" {
			m.state = "downloading"
		}
		m.mu.Unlock()
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/torrents/stop", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		_ = r.ParseForm()
		m.mu.Lock()
		m.order = append(m.order, "stop")
		m.stopped++
		m.stoppedHashes = append(m.stoppedHashes, r.Form.Get("hashes"))
		m.filesAtStop = append(m.filesAtStop, m.filesRequests)
		if m.stopState != "" {
			m.state = m.stopState
		} else {
			m.state = "stoppedDL"
		}
		m.mu.Unlock()
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/torrents/delete", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		_ = r.ParseForm()
		m.mu.Lock()
		m.order = append(m.order, "delete")
		m.deleted++
		m.deletedHashes = append(m.deletedHashes, r.Form.Get("hashes"))
		m.delFiles = r.Form.Get("deleteFiles") == "true"
		m.exists = false
		m.mu.Unlock()
		_, _ = w.Write([]byte("Ok."))
	})
	return mux
}

func orderIndex(order []string, name string) int {
	for i, op := range order {
		if op == name {
			return i
		}
	}
	return -1
}

func lastOrderIndex(order []string, name string) int {
	for i := len(order) - 1; i >= 0; i-- {
		if order[i] == name {
			return i
		}
	}
	return -1
}

func TestTorrentFetchSuccess(t *testing.T) {
	hash := strings.Repeat("a", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash: hash,
		files: []map[string]any{
			{"index": 0, "name": "album/01 - Track.flac", "size": 12, "progress": 1.0, "priority": 1},
			{"index": 1, "name": "album/02 - Other.mp3", "size": 10, "progress": 0.0, "priority": 1},
		},
		state: "downloading",
	}
	if err := os.MkdirAll(filepath.Join(incoming, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(incoming, "album", "01 - Track.flac"), []byte("audio-bytes!"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.progress = 1.0
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.Timeout = config.Duration(2 * time.Second)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.DeleteAfterImport = true
	tr := NewTorrent(cfg, incoming, 0, nil)
	recipe := model.Recipe{Type: "torrent", InfoHash: hash, Files: []string{"01 - Track.flac"}}
	track := model.Track{ISRC: "TEST1", Title: "Track", Artists: []string{"Artist"}}
	var statuses []string
	res, err := tr.Fetch(context.Background(), track, recipe, t.TempDir(), func(st model.Status) { statuses = append(statuses, st) })
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	want := filepath.Join(incoming, "album", "01 - Track.flac")
	if res.Path != want || res.SourceType != "torrent" {
		t.Fatalf("res=%+v want=%q", res, want)
	}
	if m.paused || m.stoppedAdd {
		t.Fatalf("новый торрент должен добавляться запущенным (paused=%v stopped=%v)", m.paused, m.stoppedAdd)
	}
	// Порядок: add(running) → files → stop → filePrio → start.
	addI := orderIndex(m.order, "add")
	filesI := orderIndex(m.order, "files")
	stopI := orderIndex(m.order, "stop")
	prioI := orderIndex(m.order, "filePrio")
	startI := lastOrderIndex(m.order, "start")
	if addI < 0 || filesI < 0 || stopI < 0 || prioI < 0 || startI < 0 ||
		!(addI < filesI && filesI < stopI && stopI < prioI && prioI < startI) {
		t.Fatalf("неверный порядок вызовов: %v", m.order)
	}
	if len(m.prioLog) != 2 || m.prioLog[0] != "1:0" || m.prioLog[1] != "0:1" {
		t.Fatalf("приоритеты: %v", m.prioLog)
	}
	if m.started != 1 {
		t.Fatalf("start=%d", m.started)
	}
	if len(statuses) < 2 || statuses[0] != model.StatusSearching || statuses[len(statuses)-1] != model.StatusDownloading {
		t.Fatalf("статусы: %v", statuses)
	}
	if err := tr.Cleanup(context.Background(), track, recipe); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if m.deleted != 1 || !m.delFiles {
		t.Fatalf("delete=%d delFiles=%v", m.deleted, m.delFiles)
	}
}

func TestTorrentFetchTimeoutStopsTorrent(t *testing.T) {
	hash := strings.Repeat("b", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash:     hash,
		state:    "downloading",
		progress: 0.1,
		savePath: incoming,
		files:    []map[string]any{{"index": 0, "name": "x.flac", "size": 100, "progress": 0.1, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.Timeout = config.Duration(120 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.PollInterval = config.Duration(20 * time.Millisecond)
	tr := NewTorrent(cfg, incoming, 0, nil)
	_, err := tr.Fetch(context.Background(), model.Track{Title: "x"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "таймаут") {
		t.Fatalf("ожидался таймаут: %v", err)
	}
	if m.stopped == 0 {
		t.Fatalf("при таймауте торрент должен останавливаться: stopped=%d", m.stopped)
	}
}

func TestTorrentExistingTorrentReused(t *testing.T) {
	hash := strings.Repeat("c", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash: hash, state: "uploading", progress: 1.0, savePath: incoming, exists: true,
		files: []map[string]any{{"index": 0, "name": "song.flac", "size": 5, "progress": 1.0, "priority": 1}},
	}
	if err := os.WriteFile(filepath.Join(incoming, "song.flac"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	res, err := tr.Fetch(context.Background(), model.Track{Title: "Song"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil)
	if err != nil || res.Path != filepath.Join(incoming, "song.flac") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if m.addedURLs != "" {
		t.Fatalf("существующий торрент не должен добавляться повторно: %q", m.addedURLs)
	}
	if m.started != 0 || m.stopped != 0 || len(m.prioLog) != 0 {
		t.Fatalf("завершённый существующий торрент не должен перезапускаться: started=%d stopped=%d prio=%v", m.started, m.stopped, m.prioLog)
	}
}

func TestTorrentNotConfigured(t *testing.T) {
	tr := NewTorrent(config.Default().QBT, t.TempDir(), 0, nil)
	_, err := tr.Fetch(context.Background(), model.Track{Title: "x"}, model.Recipe{InfoHash: "a"}, t.TempDir(), nil)
	if err == nil {
		t.Fatal("ожидалась ошибка ненастроенного qbt")
	}
}

func TestTorrentWaitsForSelectedFileProgress(t *testing.T) {
	hash := strings.Repeat("d", 40)
	incoming := t.TempDir()
	if err := os.MkdirAll(filepath.Join(incoming, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(incoming, "album", "01 - Track.flac"), []byte("audio-bytes!"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &torrentMock{
		hash: hash,
		files: []map[string]any{
			{"index": 0, "name": "album/01 - Track.flac", "size": 12, "progress": 0.5, "priority": 1},
		},
		state:        "downloading",
		progress:     1.0, // прогресс торрента уже 1, но выбранный файл ещё 0.5
		progressPlan: []float64{0.5, 0.5, 0.5, 1.0},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	res, err := tr.Fetch(context.Background(), model.Track{Title: "Track"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil)
	if err != nil || res.Path != filepath.Join(incoming, "album", "01 - Track.flac") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if m.filesCalls < 4 {
		t.Fatalf("ожидался опрос files до прогресса выбранного файла: filesCalls=%d", m.filesCalls)
	}
}

func TestTorrentMaxSizeBeforeStart(t *testing.T) {
	hash := strings.Repeat("e", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash: hash, state: "downloading", progress: 0.0, savePath: incoming,
		files: []map[string]any{{"index": 0, "name": "big.flac", "size": 100, "progress": 1.0, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 50, nil)
	_, err := tr.Fetch(context.Background(), model.Track{Title: "Big"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "превышает лимит") {
		t.Fatalf("ожидалась ошибка лимита до старта: %v", err)
	}
	if m.started != 0 {
		t.Fatalf("торрент не должен стартовать при превышении лимита: started=%d", m.started)
	}
	if m.stopped == 0 {
		t.Fatal("торрент должен останавливаться при ошибке лимита")
	}
}

func TestTorrentMaxSizeAfterDownload(t *testing.T) {
	hash := strings.Repeat("f", 40)
	incoming := t.TempDir()
	if err := os.WriteFile(filepath.Join(incoming, "big.flac"), []byte(strings.Repeat("x", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	// Размер в списке файлов неизвестен (0), фактический файл 100 байт > лимита 50.
	m := &torrentMock{
		hash: hash, state: "downloading", progress: 1.0, savePath: incoming,
		files: []map[string]any{{"index": 0, "name": "big.flac", "size": 0, "progress": 1.0, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 50, nil)
	_, err := tr.Fetch(context.Background(), model.Track{Title: "Big"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "превышает лимит") {
		t.Fatalf("ожидалась ошибка лимита после скачивания: %v", err)
	}
	if m.started == 0 || m.stopped == 0 {
		t.Fatalf("started=%d stopped=%d", m.started, m.stopped)
	}
}

func TestTorrentStopsOnFilePrioError(t *testing.T) {
	hash := strings.Repeat("a", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash: hash, state: "downloading", progress: 0.0, savePath: incoming, failPrio: true,
		files: []map[string]any{{"index": 0, "name": "x.flac", "size": 10, "progress": 0.0, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	if _, err := tr.Fetch(context.Background(), model.Track{Title: "X"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil); err == nil {
		t.Fatal("ожидалась ошибка filePrio")
	}
	if m.stopped == 0 {
		t.Fatal("при ошибке filePrio торрент должен останавливаться")
	}
}

func TestTorrentStopsOnTransientInfoError(t *testing.T) {
	hash := strings.Repeat("1", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash: hash, state: "uploading", progress: 0.5, savePath: incoming, exists: true,
		files:      []map[string]any{{"index": 0, "name": "song.flac", "size": 10, "progress": 0.5, "priority": 1}},
		failInfoAt: 2,
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	if _, err := tr.Fetch(context.Background(), model.Track{Title: "Song"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil); err == nil {
		t.Fatal("ожидалась ошибка транзиентного Info")
	}
	if m.stopped == 0 {
		t.Fatal("при ошибке Info торрент должен останавливаться")
	}
}

func TestTorrentStopsOnTransientFilesError(t *testing.T) {
	hash := strings.Repeat("2", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash: hash, state: "downloading", progress: 0.5, savePath: incoming,
		files:       []map[string]any{{"index": 0, "name": "song.flac", "size": 10, "progress": 0.5, "priority": 1}},
		failFilesAt: 2, // 1-й Files (ожидание filelist) успешен, 2-й в цикле ожидания — 500
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	if _, err := tr.Fetch(context.Background(), model.Track{Title: "Song"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil); err == nil {
		t.Fatal("ожидалась ошибка транзиентного Files")
	}
	if m.stopped == 0 {
		t.Fatal("при ошибке Files торрент должен останавливаться")
	}
}

func TestTorrentWaitsForDeferredFilelist(t *testing.T) {
	hash := strings.Repeat("3", 40)
	incoming := t.TempDir()
	if err := os.WriteFile(filepath.Join(incoming, "song.flac"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &torrentMock{
		hash:       hash,
		progress:   1.0,
		savePath:   incoming,
		filesDelay: 2, // первые два запроса files пустые (метаданные ещё не пришли)
		files:      []map[string]any{{"index": 0, "name": "song.flac", "size": 5, "progress": 1.0, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	res, err := tr.Fetch(context.Background(), model.Track{Title: "Song"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil)
	if err != nil || res.Path != filepath.Join(incoming, "song.flac") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if m.filesRequests < 4 {
		t.Fatalf("ожидался опрос files до появления filelist: filesRequests=%d", m.filesRequests)
	}
	if len(m.filesAtStop) == 0 || m.filesAtStop[0] < 3 {
		t.Fatalf("stop должен вызываться после получения filelist: filesAtStop=%v", m.filesAtStop)
	}
	if m.paused || m.stoppedAdd {
		t.Fatalf("add должен быть running: paused=%v stopped=%v", m.paused, m.stoppedAdd)
	}
	if orderIndex(m.order, "add") > orderIndex(m.order, "stop") || orderIndex(m.order, "stop") > orderIndex(m.order, "filePrio") ||
		orderIndex(m.order, "filePrio") > lastOrderIndex(m.order, "start") {
		t.Fatalf("неверный порядок вызовов: %v", m.order)
	}
	if m.started != 1 {
		t.Fatalf("start=%d", m.started)
	}
}

func TestTorrentMetadataTimeoutStopsAndDeletesNew(t *testing.T) {
	hash := strings.Repeat("4", 40)
	incoming := t.TempDir()
	m := &torrentMock{hash: hash, savePath: incoming, filesEmpty: true}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(80 * time.Millisecond)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	_, err := tr.Fetch(context.Background(), model.Track{Title: "NoMeta"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "метаданных") || !strings.Contains(err.Error(), "таймаут") {
		t.Fatalf("ожидался таймаут метаданных: %v", err)
	}
	if m.stopped == 0 {
		t.Fatal("при таймауте метаданных торрент должен останавливаться")
	}
	if m.deleted != 1 || !m.delFiles {
		t.Fatalf("только что добавленный торрент должен удаляться с файлами: deleted=%d delFiles=%v", m.deleted, m.delFiles)
	}
	if m.started != 0 {
		t.Fatalf("до получения filelist старт не должен вызываться: started=%d", m.started)
	}
}

func TestTorrentMetadataTimeoutExistingStaysStopped(t *testing.T) {
	hash := strings.Repeat("5", 40)
	incoming := t.TempDir()
	m := &torrentMock{hash: hash, state: "uploading", progress: 0.5, savePath: incoming, exists: true, filesEmpty: true}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(80 * time.Millisecond)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	_, err := tr.Fetch(context.Background(), model.Track{Title: "ExistingNoMeta"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "метаданных") {
		t.Fatalf("ожидался таймаут метаданных: %v", err)
	}
	if m.stopped == 0 {
		t.Fatal("существующий торрент при ошибке должен останавливаться")
	}
	if m.deleted != 0 {
		t.Fatalf("существующий торрент удалять нельзя: deleted=%d", m.deleted)
	}
	if m.started != 0 {
		t.Fatalf("существующий активный торрент не должен перезапускаться: started=%d", m.started)
	}
}

func TestTorrentExistingStoppedStartsForMetadataAndRestarts(t *testing.T) {
	hash := strings.Repeat("6", 40)
	incoming := t.TempDir()
	if err := os.WriteFile(filepath.Join(incoming, "song.flac"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &torrentMock{
		hash: hash, state: "stoppedDL", stopState: "pausedDL", progress: 0.5, savePath: incoming, exists: true,
		filesDelay: 1,
		files: []map[string]any{
			{"index": 0, "name": "song.flac", "size": 5, "progress": 1.0, "priority": 1},
			{"index": 1, "name": "other.mp3", "size": 10, "progress": 0.0, "priority": 1},
		},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	res, err := tr.Fetch(context.Background(), model.Track{Title: "Song"}, model.Recipe{InfoHash: hash}, t.TempDir(), nil)
	if err != nil || res.Path != filepath.Join(incoming, "song.flac") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if m.addedURLs != "" {
		t.Fatalf("существующий торрент не должен добавляться: %q", m.addedURLs)
	}
	if m.started != 2 {
		t.Fatalf("ожидался старт для метаданных и финальный старт: started=%d order=%v", m.started, m.order)
	}
	if m.stopped == 0 {
		t.Fatal("ожидалась остановка перед filePrio")
	}
	if len(m.filesAtStop) == 0 || m.filesAtStop[0] < 2 {
		t.Fatalf("stop должен быть после получения filelist: filesAtStop=%v", m.filesAtStop)
	}
	if len(m.prioLog) != 2 || m.prioLog[0] != "1:0" || m.prioLog[1] != "0:1" {
		t.Fatalf("приоритеты: %v", m.prioLog)
	}
	firstStart := orderIndex(m.order, "start")
	stopI := orderIndex(m.order, "stop")
	prioI := orderIndex(m.order, "filePrio")
	lastStart := lastOrderIndex(m.order, "start")
	if !(firstStart < stopI && stopI < prioI && prioI < lastStart) {
		t.Fatalf("неверный порядок вызовов: %v", m.order)
	}
}

func TestTorrentCleanupSeedingOffAndDelete(t *testing.T) {
	hash := strings.Repeat("7", 40)
	m := &torrentMock{hash: hash}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	track := model.Track{Title: "Song"}
	recipe := model.Recipe{Type: "torrent", InfoHash: hash}

	cfgStop := config.Default().QBT
	cfgStop.URL = srv.URL
	cfgStop.DeleteAfterImport = false
	trStop := NewTorrent(cfgStop, t.TempDir(), 0, nil)
	if err := trStop.Cleanup(context.Background(), track, recipe); err != nil {
		t.Fatalf("Cleanup(false): %v", err)
	}
	if m.stopped != 1 || m.deleted != 0 {
		t.Fatalf("при delete_after_import=false должен быть stop без delete: stopped=%d deleted=%d", m.stopped, m.deleted)
	}

	cfgDel := config.Default().QBT
	cfgDel.URL = srv.URL
	cfgDel.DeleteAfterImport = true
	trDel := NewTorrent(cfgDel, t.TempDir(), 0, nil)
	if err := trDel.Cleanup(context.Background(), track, recipe); err != nil {
		t.Fatalf("Cleanup(true): %v", err)
	}
	if m.deleted != 1 || !m.delFiles || m.stopped != 1 {
		t.Fatalf("при delete_after_import=true должен быть delete с файлами: deleted=%d delFiles=%v stopped=%d", m.deleted, m.delFiles, m.stopped)
	}
}

func TestTorrentAsyncTorrentURLHashDiscoveryRepeatFetchAndCleanup(t *testing.T) {
	hash := strings.Repeat("8", 40)
	incoming := t.TempDir()
	if err := os.WriteFile(filepath.Join(incoming, "song.flac"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &torrentMock{
		hash:                hash,
		progress:            1.0,
		savePath:            incoming,
		hashAppearAfterList: 1, // первые 2 опроса ListHashes после add пустые, затем появляется ровно один новый хеш
		files:               []map[string]any{{"index": 0, "name": "song.flac", "size": 5, "progress": 1.0, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	recipe := model.Recipe{Type: "torrent", URL: "https://example.org/a.torrent"}
	track := model.Track{ISRC: "ASYNC1", Title: "Song"}
	res, err := tr.Fetch(context.Background(), track, recipe, t.TempDir(), nil)
	if err != nil || res.Path != filepath.Join(incoming, "song.flac") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if m.addCalls != 1 || m.paused || m.stoppedAdd {
		t.Fatalf("add должен быть один и running: calls=%d paused=%v stopped=%v", m.addCalls, m.paused, m.stoppedAdd)
	}
	if got := tr.ResolvedHash(track, recipe); got != hash {
		t.Fatalf("ResolvedHash=%q want %q", got, hash)
	}
	// Повторный Fetch того же рецепта не должен повторно добавлять .torrent-URL.
	res2, err := tr.Fetch(context.Background(), track, recipe, t.TempDir(), nil)
	if err != nil || res2.Path != res.Path {
		t.Fatalf("res2=%+v err=%v", res2, err)
	}
	if m.addCalls != 1 {
		t.Fatalf("повторный Fetch не должен делать add: addCalls=%d", m.addCalls)
	}
	if err := tr.Cleanup(context.Background(), track, recipe); err != nil {
		t.Fatalf("Cleanup по запомненному хешу: %v", err)
	}
	m.mu.Lock()
	stopped := append([]string(nil), m.stoppedHashes...)
	m.mu.Unlock()
	if len(stopped) == 0 || stopped[len(stopped)-1] != hash {
		t.Fatalf("Cleanup должен остановить торрент по запомненному хешу: stopped=%v", stopped)
	}
}

func TestTorrentAsyncTorrentURLHashTimeout(t *testing.T) {
	hash := strings.Repeat("9", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash:                hash,
		savePath:            incoming,
		hashAppearAfterList: 1 << 30,
		files:               []map[string]any{{"index": 0, "name": "x.flac", "size": 5, "progress": 1.0, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(80 * time.Millisecond)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	_, err := tr.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "torrent", URL: "https://example.org/t.torrent"}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "таймаут") || !strings.Contains(err.Error(), "хеш") {
		t.Fatalf("ожидался таймаут поиска хеша: %v", err)
	}
	if m.addCalls != 1 {
		t.Fatalf("addCalls=%d", m.addCalls)
	}
	if m.started != 0 || m.deleted != 0 {
		t.Fatalf("без найденного хеша нельзя стартовать/удалять чужое: started=%d deleted=%d", m.started, m.deleted)
	}
}

func TestTorrentAsyncTorrentURLHashListErrorCleansFound(t *testing.T) {
	hash := strings.Repeat("a", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash:             hash,
		savePath:         incoming,
		failListHashesAt: 2, // 1-й ListHashes до add успешен, 2-й после add — 500
		files:            []map[string]any{{"index": 0, "name": "x.flac", "size": 5, "progress": 1.0, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	_, err := tr.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "torrent", URL: "https://example.org/e.torrent"}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "поиск хеша") {
		t.Fatalf("ожидалась ошибка поиска хеша: %v", err)
	}
	if m.deleted != 1 || !m.delFiles || len(m.deletedHashes) != 1 || m.deletedHashes[0] != hash {
		t.Fatalf("найденный после ошибки хеш должен удаляться с файлами: deleted=%d delFiles=%v hashes=%v", m.deleted, m.delFiles, m.deletedHashes)
	}
	if len(m.stoppedHashes) == 0 || m.stoppedHashes[0] != hash {
		t.Fatalf("перед удалением торрент должен останавливаться: %v", m.stoppedHashes)
	}
}

func TestTorrentAsyncTorrentURLHashAmbiguityDoesNotDeleteOthers(t *testing.T) {
	hash := strings.Repeat("b", 40)
	other := strings.Repeat("c", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash:                hash,
		savePath:            incoming,
		hashAppearAfterList: 0,
		extraNewHashes:      []string{other},
		files:               []map[string]any{{"index": 0, "name": "x.flac", "size": 5, "progress": 1.0, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	_, err := tr.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "torrent", URL: "https://example.org/amb.torrent"}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "однозначно") {
		t.Fatalf("ожидалась ошибка неоднозначности: %v", err)
	}
	if m.deleted != 0 || m.stopped != 0 {
		t.Fatalf("при нескольких новых хешах чужие торренты удалять/останавливать нельзя: deleted=%d stopped=%d", m.deleted, m.stopped)
	}
}

func TestTorrentKnownHashInfoErrorAfterAddStopsAndDeletes(t *testing.T) {
	hash := strings.Repeat("d", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash:       hash,
		savePath:   incoming,
		failInfoAt: 2, // 1-й Info до add — пусто, 2-й Info после add — 500
		files:      []map[string]any{{"index": 0, "name": "x.flac", "size": 5, "progress": 1.0, "priority": 1}},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	if _, err := tr.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "torrent", InfoHash: hash}, t.TempDir(), nil); err == nil {
		t.Fatal("ожидалась ошибка Info после add")
	}
	if m.stopped == 0 || m.deleted != 1 || !m.delFiles {
		t.Fatalf("добавленный торрент при ошибке Info должен останавливаться и удаляться с файлами: stopped=%d deleted=%d delFiles=%v", m.stopped, m.deleted, m.delFiles)
	}
}

func TestTorrentCompletedExistingMissingFileRestartsAndFailsFast(t *testing.T) {
	hash := strings.Repeat("e", 40)
	incoming := t.TempDir()
	m := &torrentMock{
		hash: hash, state: "uploading", progress: 1.0, savePath: incoming, exists: true,
		files: []map[string]any{
			{"index": 0, "name": "song.flac", "size": 5, "progress": 1.0, "priority": 1},
			{"index": 1, "name": "other.mp3", "size": 10, "progress": 1.0, "priority": 1},
		},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(30 * time.Minute)
	tr := NewTorrent(cfg, incoming, 0, nil)
	start := time.Now()
	_, err := tr.Fetch(context.Background(), model.Track{Title: "Song"}, model.Recipe{Type: "torrent", InfoHash: hash, Files: []string{"song.flac"}}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "отсутствует") {
		t.Fatalf("ожидалась быстрая ошибка отсутствия файла: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("не должен ждать qbt.timeout: %s", time.Since(start))
	}
	if m.started == 0 || m.stopped == 0 || len(m.prioLog) != 2 {
		t.Fatalf("должен быть stop→filePrio→start: started=%d stopped=%d prio=%v", m.started, m.stopped, m.prioLog)
	}
}

func TestTorrentCompletedExistingSelectedPriorityZeroRestarts(t *testing.T) {
	hash := strings.Repeat("f", 40)
	incoming := t.TempDir()
	if err := os.WriteFile(filepath.Join(incoming, "song.flac"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &torrentMock{
		hash: hash, state: "uploading", progress: 1.0, savePath: incoming, exists: true,
		progressPlan: []float64{0.0, 1.0},
		files: []map[string]any{
			{"index": 0, "name": "song.flac", "size": 5, "progress": 0.0, "priority": 0},
			{"index": 1, "name": "other.mp3", "size": 10, "progress": 1.0, "priority": 1},
		},
	}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.MetadataTimeout = config.Duration(time.Second)
	cfg.Timeout = config.Duration(time.Second)
	tr := NewTorrent(cfg, incoming, 0, nil)
	res, err := tr.Fetch(context.Background(), model.Track{Title: "Song"}, model.Recipe{Type: "torrent", InfoHash: hash, Files: []string{"song.flac"}}, t.TempDir(), nil)
	if err != nil || res.Path != filepath.Join(incoming, "song.flac") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if m.started == 0 || m.stopped == 0 {
		t.Fatalf("выбранный файл с progress<1/priority 0 требует stop→filePrio→start: started=%d stopped=%d", m.started, m.stopped)
	}
	if len(m.prioLog) != 2 || m.prioLog[0] != "1:0" || m.prioLog[1] != "0:1" {
		t.Fatalf("приоритеты: %v", m.prioLog)
	}
}

func TestTorrentWaitStoppedErrorStates(t *testing.T) {
	for _, state := range []string{"error", "missingFiles"} {
		t.Run(state, func(t *testing.T) {
			hash := strings.Repeat("a", 40)
			incoming := t.TempDir()
			m := &torrentMock{
				hash: hash, savePath: incoming, stopState: state,
				files: []map[string]any{{"index": 0, "name": "x.flac", "size": 5, "progress": 0.0, "priority": 1}},
			}
			srv := httptest.NewServer(m.handler())
			defer srv.Close()
			cfg := config.Default().QBT
			cfg.URL = srv.URL
			cfg.PollInterval = config.Duration(10 * time.Millisecond)
			cfg.MetadataTimeout = config.Duration(time.Second)
			cfg.Timeout = config.Duration(time.Second)
			tr := NewTorrent(cfg, incoming, 0, nil)
			_, err := tr.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "torrent", InfoHash: hash}, t.TempDir(), nil)
			if err == nil || !strings.Contains(err.Error(), state) {
				t.Fatalf("ожидалась ошибка состояния %s: %v", state, err)
			}
			if m.stopped == 0 {
				t.Fatal("ожидался stop при ошибке ожидания остановки")
			}
		})
	}
}

func TestTorrentRestoreHashCleanupAfterRestart(t *testing.T) {
	hash := strings.Repeat("7", 40)
	m := &torrentMock{hash: hash}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().QBT
	cfg.URL = srv.URL
	tr := NewTorrent(cfg, t.TempDir(), 0, nil)
	track := model.Track{ISRC: "R1", Title: "Restore"}
	recipe := model.Recipe{Type: "torrent", URL: "https://example.org/restore.torrent"}
	tr.RestoreHash(track, recipe, hash)
	if err := tr.Cleanup(context.Background(), track, recipe); err != nil {
		t.Fatalf("Cleanup после RestoreHash: %v", err)
	}
	if len(m.stoppedHashes) != 1 || m.stoppedHashes[0] != hash {
		t.Fatalf("ожидался stop по восстановленному хешу: %v", m.stoppedHashes)
	}
}

func TestTorrentStoppedStateNames(t *testing.T) {
	for _, state := range []string{"pausedDL", "pausedUP", "stoppedDL", "stoppedUP", "pausedDL (forced)", "stoppedUP"} {
		if !isStoppedTorrentState(state) {
			t.Errorf("состояние %q должно считаться остановленным", state)
		}
	}
	for _, state := range []string{"downloading", "uploading", "stalledDL", "queuedDL", "error", "missingFiles", ""} {
		if isStoppedTorrentState(state) {
			t.Errorf("состояние %q не должно считаться остановленным", state)
		}
	}
	for _, state := range []string{"error", "missingFiles"} {
		if !isErrorTorrentState(state) {
			t.Errorf("состояние %q должно считаться ошибкой", state)
		}
	}
	if isErrorTorrentState("pausedDL") || isErrorTorrentState("downloading") {
		t.Fatal("обычные состояния не должны считаться ошибкой")
	}
}

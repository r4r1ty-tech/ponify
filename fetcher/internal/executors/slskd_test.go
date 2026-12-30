package executors

import (
	"context"
	"encoding/json"
	"errors"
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

type slskdMock struct {
	mu          sync.Mutex
	apiKey      string
	searches    map[string]int // id -> polls
	responses   []map[string]any
	downloads   map[string][]map[string]any
	states      []string
	poll        int
	transfers   []string
	searchCalls int
}

func (m *slskdMock) handler() http.Handler {
	mux := http.NewServeMux()
	checkKey := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-API-Key") != m.apiKey {
			w.WriteHeader(http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("/api/v0/searches", func(w http.ResponseWriter, r *http.Request) {
		if !checkKey(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.searchCalls++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		id, _ := body["id"].(string)
		if id == "" {
			id = "generated"
		}
		if _, ok := m.searches[id]; !ok {
			m.searches[id] = 0
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "searchText": body["searchText"]})
	})
	mux.HandleFunc("/api/v0/searches/", func(w http.ResponseWriter, r *http.Request) {
		if !checkKey(w, r) {
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/api/v0/searches/")
		if strings.HasSuffix(path, "/responses") {
			_ = json.NewEncoder(w).Encode(m.responses)
			return
		}
		id := path
		m.mu.Lock()
		m.searches[id]++
		n := m.searches[id]
		m.mu.Unlock()
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if n < 2 {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "responses": []any{}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "responses": m.responses})
	})
	mux.HandleFunc("/api/v0/transfers/downloads/", func(w http.ResponseWriter, r *http.Request) {
		if !checkKey(w, r) {
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/api/v0/transfers/downloads/")
		if r.Method == http.MethodPost {
			peer := strings.Split(rest, "/")[0]
			var body []map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.mu.Lock()
			m.transfers = append(m.transfers, peer)
			for _, b := range body {
				if fn, ok := b["filename"].(string); ok {
					m.downloads[peer] = append(m.downloads[peer], map[string]any{
						"id": "tr-1", "filename": fn, "state": "Queued", "size": b["size"],
					})
				}
			}
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		peer := strings.Split(rest, "/")[0]
		m.mu.Lock()
		state := "Completed, Succeeded"
		if m.poll < len(m.states) {
			state = m.states[m.poll]
			m.poll++
		}
		m.mu.Unlock()
		var files []map[string]any
		for _, d := range m.downloads[peer] {
			cp := map[string]any{}
			for k, v := range d {
				cp[k] = v
			}
			cp["state"] = state
			files = append(files, cp)
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"username": peer,
			"directories": []map[string]any{{
				"directory": "Music",
				"files":     files,
			}},
		}})
	})
	return mux
}

func TestSlskdFetchSuccessAndSelect(t *testing.T) {
	downloads := t.TempDir()
	// slskd сохраняет файл с тем же basename в downloads_dir.
	wantFile := filepath.Join(downloads, "Artist", "Track.flac")
	if err := os.MkdirAll(filepath.Dir(wantFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wantFile, []byte("flac-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	payload := []byte("flac-content")
	responses := []map[string]any{
		{"username": "peer1", "files": []map[string]any{
			{"filename": `Music\Artist\Track.flac`, "size": len(payload), "length": 210, "bitDepth": 16, "sampleRate": 44100, "isLocked": false},
			{"filename": `Music\Artist\Track.mp3`, "size": 50, "length": 210, "isLocked": false},
		}},
		{"username": "peer2", "files": []map[string]any{
			{"filename": `Other\Track.flac`, "size": len(payload), "length": 20, "isLocked": true},
		}},
	}
	m := &slskdMock{apiKey: "APIKEY123", searches: map[string]int{}, responses: responses,
		downloads: map[string][]map[string]any{}, states: []string{"InProgress", "Completed, Succeeded"}}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().Slskd
	cfg.URL = srv.URL
	cfg.APIKey = "APIKEY123"
	cfg.DownloadsDir = downloads
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.SearchTimeout = config.Duration(time.Second)
	cfg.TransferTimeout = config.Duration(time.Second)
	s := NewSlskd(cfg, 0, nil)
	track := model.Track{ISRC: "T", Title: "Track", Artists: []string{"Artist"}, DurationMS: 210000}
	var statuses []string
	res, err := s.Fetch(context.Background(), track, model.Recipe{Type: "soulseek", Query: "Artist Track", Quality: "flac"}, t.TempDir(),
		func(st model.Status) { statuses = append(statuses, st) })
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.Path != wantFile || res.SourceType != "soulseek" {
		t.Fatalf("res=%+v", res)
	}
	if m.searchCalls != 1 || len(m.transfers) != 1 || m.transfers[0] != "peer1" {
		t.Fatalf("searchCalls=%d transfers=%v", m.searchCalls, m.transfers)
	}
	if len(statuses) < 2 || statuses[0] != model.StatusSearching || statuses[len(statuses)-1] != model.StatusDownloading {
		t.Fatalf("статусы: %v", statuses)
	}
}

func TestSlskdManualAndNoResults(t *testing.T) {
	t.Run("manual без URL", func(t *testing.T) {
		cfg := config.Default().Slskd
		s := NewSlskd(cfg, 0, nil)
		_, err := s.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "soulseek", Query: "q"}, t.TempDir(), nil)
		if !model.IsManual(err) {
			t.Fatalf("ожидалась manual-ошибка: %v", err)
		}
	})
	t.Run("manual режим", func(t *testing.T) {
		cfg := config.Default().Slskd
		cfg.URL = "http://127.0.0.1:1"
		cfg.Mode = "manual"
		s := NewSlskd(cfg, 0, nil)
		_, err := s.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "soulseek", Query: "q"}, t.TempDir(), nil)
		if !model.IsManual(err) {
			t.Fatalf("ожидалась manual-ошибка: %v", err)
		}
	})
	t.Run("нет ответов поиска", func(t *testing.T) {
		m := &slskdMock{apiKey: "k", searches: map[string]int{}, downloads: map[string][]map[string]any{}}
		srv := httptest.NewServer(m.handler())
		defer srv.Close()
		cfg := config.Default().Slskd
		cfg.URL = srv.URL
		cfg.APIKey = "k"
		cfg.PollInterval = config.Duration(10 * time.Millisecond)
		cfg.SearchTimeout = config.Duration(80 * time.Millisecond)
		s := NewSlskd(cfg, 0, nil)
		_, err := s.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "soulseek", Query: "q"}, t.TempDir(), nil)
		if err == nil || !strings.Contains(err.Error(), "таймаут поиска") {
			t.Fatalf("err=%v", err)
		}
	})
	t.Run("нет downloads_dir", func(t *testing.T) {
		m := &slskdMock{apiKey: "k", searches: map[string]int{}, downloads: map[string][]map[string]any{},
			responses: []map[string]any{{"username": "p", "files": []map[string]any{{"filename": "A/song.flac", "size": 2, "length": 100}}}}}
		srv := httptest.NewServer(m.handler())
		defer srv.Close()
		cfg := config.Default().Slskd
		cfg.URL = srv.URL
		cfg.APIKey = "k"
		cfg.PollInterval = config.Duration(10 * time.Millisecond)
		cfg.SearchTimeout = config.Duration(time.Second)
		s := NewSlskd(cfg, 0, nil)
		_, err := s.Fetch(context.Background(), model.Track{Title: "song"}, model.Recipe{Query: "song"}, t.TempDir(), nil)
		if err == nil || !strings.Contains(err.Error(), "downloads_dir") {
			t.Fatalf("err=%v", err)
		}
	})
}

func TestSelectSlskdFile(t *testing.T) {
	responses := []peerResponse{
		{Username: "peerA", Files: []remoteFile{
			{Filename: `Music\A\song.mp3`, Size: 10, Length: 100},
			{Filename: `Music\A\song.flac`, Size: 100, Length: 100, BitDepth: 16, SampleRate: 44100},
		}},
		{Username: "peerB", Files: []remoteFile{
			{Filename: `Music\B\song.flac`, Size: 100, Length: 250},
		}},
	}
	track := model.Track{Title: "Song", DurationMS: 100000}
	peer, f, err := SelectSlskdFile(responses, model.Recipe{Quality: "flac"}, track, 0)
	if err != nil || peer != "peerA" || !strings.HasSuffix(f.Filename, ".flac") {
		t.Fatalf("выбор по длительности/качеству: peer=%q file=%+v err=%v", peer, f, err)
	}
	peer, f, err = SelectSlskdFile(responses, model.Recipe{Peer: "peerB", RemotePath: `Music\B\song.flac`}, track, 0)
	if err != nil || peer != "peerB" {
		t.Fatalf("выбор по peer/remote_path: peer=%q file=%+v err=%v", peer, f, err)
	}
	if _, _, err := SelectSlskdFile(nil, model.Recipe{}, track, 0); err == nil {
		t.Fatal("ожидалась ошибка при пустых ответах")
	}
}

func TestSlskdMissingAPIKey(t *testing.T) {
	m := &slskdMock{apiKey: "right", searches: map[string]int{}, downloads: map[string][]map[string]any{}}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().Slskd
	cfg.URL = srv.URL
	cfg.APIKey = "wrong"
	s := NewSlskd(cfg, 0, nil)
	_, err := s.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Query: "q"}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("ожидалась ошибка 401: %v", err)
	}
}

func TestSlskdRequestTimeout(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer srv.Close()
	defer close(block)
	cfg := config.Default().Slskd
	cfg.URL = srv.URL
	cfg.APIKey = "k"
	cfg.RequestTimeout = config.Duration(80 * time.Millisecond)
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.SearchTimeout = config.Duration(time.Second)
	s := NewSlskd(cfg, 0, nil)
	start := time.Now()
	_, err := s.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Query: "q"}, t.TempDir(), nil)
	if err == nil {
		t.Fatal("ожидалась ошибка таймаута запроса")
	}
	if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
		t.Fatalf("таймаут запроса не сработал вовремя: %s", elapsed)
	}
	// Таймаут session-логина (username/password без API-ключа).
	cfg2 := config.Default().Slskd
	cfg2.URL = srv.URL
	cfg2.Username = "u"
	cfg2.Password = "p"
	cfg2.RequestTimeout = config.Duration(80 * time.Millisecond)
	s2 := NewSlskd(cfg2, 0, nil)
	start = time.Now()
	if _, _, err := s2.do(context.Background(), http.MethodGet, "/api/v0/searches/x", nil, nil); err == nil {
		t.Fatal("ожидалась ошибка таймаута login")
	}
	if elapsed := time.Since(start); elapsed > 900*time.Millisecond {
		t.Fatalf("таймаут login не сработал вовремя: %s", elapsed)
	}
}

func TestSlskdMaxSize(t *testing.T) {
	responses := []peerResponse{
		{Username: "a", Files: []remoteFile{{Filename: "A/song.flac", Size: 1000, Length: 100}}},
		{Username: "b", Files: []remoteFile{{Filename: "B/song.mp3", Size: 50, Length: 100}}},
	}
	peer, f, err := SelectSlskdFile(responses, model.Recipe{}, model.Track{Title: "Song", DurationMS: 100000}, 100)
	if err != nil || peer != "b" || f.Size != 50 {
		t.Fatalf("peer=%q file=%+v err=%v", peer, f, err)
	}
	if _, _, err := SelectSlskdFile(responses, model.Recipe{Peer: "a"}, model.Track{Title: "Song"}, 100); err == nil || !strings.Contains(err.Error(), "лимит размера") {
		t.Fatalf("ожидалась ошибка лимита: %v", err)
	}
	// Проверка размера скачанного файла после завершения.
	downloads := t.TempDir()
	if err := os.WriteFile(filepath.Join(downloads, "song.mp3"), []byte(strings.Repeat("x", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &slskdMock{apiKey: "k", searches: map[string]int{},
		downloads: map[string][]map[string]any{},
		responses: []map[string]any{{"username": "b", "files": []map[string]any{{"filename": "B/song.mp3", "size": 0, "length": 100}}}}}
	srv := httptest.NewServer(m.handler())
	defer srv.Close()
	cfg := config.Default().Slskd
	cfg.URL = srv.URL
	cfg.APIKey = "k"
	cfg.DownloadsDir = downloads
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.SearchTimeout = config.Duration(time.Second)
	cfg.TransferTimeout = config.Duration(time.Second)
	s := NewSlskd(cfg, 60, nil)
	_, err = s.Fetch(context.Background(), model.Track{Title: "song", DurationMS: 100000}, model.Recipe{Query: "song"}, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "превышает лимит") {
		t.Fatalf("ожидалась ошибка лимита после скачивания: %v", err)
	}
}

func TestSlskdWaitResponsesContentChangeAndTimeout(t *testing.T) {
	t.Run("same count changes content", func(t *testing.T) {
		var mu sync.Mutex
		calls := 0
		lengths := []float64{100, 210, 210, 210}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			idx := calls
			if idx >= len(lengths) {
				idx = len(lengths) - 1
			}
			calls++
			l := lengths[idx]
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "id", "responses": []map[string]any{{
					"username": "p", "files": []map[string]any{{"filename": "A/song.flac", "size": 10, "length": l}},
				}},
			})
		}))
		defer srv.Close()
		cfg := config.Default().Slskd
		cfg.URL = srv.URL
		cfg.APIKey = "k"
		cfg.PollInterval = config.Duration(10 * time.Millisecond)
		cfg.SearchTimeout = config.Duration(time.Second)
		s := NewSlskd(cfg, 0, nil)
		resp, err := s.waitResponses(context.Background(), "id")
		if err != nil || len(resp) != 1 || len(resp[0].Files) != 1 {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		if resp[0].Files[0].Length != 210 {
			t.Fatalf("ожидалось обновлённое содержимое (210), получено %v", resp[0].Files[0].Length)
		}
		if calls < 3 {
			t.Fatalf("ожидалось >=3 опроса до стабилизации, было %d", calls)
		}
	})
	t.Run("timeout returns last responses", func(t *testing.T) {
		var mu sync.Mutex
		counter := 100.0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			counter++
			l := counter
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "id", "responses": []map[string]any{{
					"username": "p", "files": []map[string]any{{"filename": "A/song.flac", "size": 10, "length": l}},
				}},
			})
		}))
		defer srv.Close()
		cfg := config.Default().Slskd
		cfg.URL = srv.URL
		cfg.APIKey = "k"
		cfg.PollInterval = config.Duration(10 * time.Millisecond)
		cfg.SearchTimeout = config.Duration(120 * time.Millisecond)
		s := NewSlskd(cfg, 0, nil)
		resp, err := s.waitResponses(context.Background(), "id")
		if err != nil {
			t.Fatalf("на таймауте должен вернуться последний resp: %v", err)
		}
		if len(resp) != 1 || resp[0].Files[0].Length <= 101 {
			t.Fatalf("resp=%+v", resp)
		}
	})
}

func TestSlskdSessionTokenCachedAndRefreshedOn401(t *testing.T) {
	var mu sync.Mutex
	sessionCalls := 0
	force401 := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/api/v0/session" {
			sessionCalls++
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "TOK" + string(rune('0'+sessionCalls))})
			return
		}
		if force401 {
			force401 = false
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		want := "Bearer TOK" + string(rune('0'+sessionCalls))
		if r.Header.Get("Authorization") != want {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "ok"})
	}))
	defer srv.Close()
	cfg := config.Default().Slskd
	cfg.URL = srv.URL
	cfg.Username = "u"
	cfg.Password = "SECRETPASS"
	cfg.RequestTimeout = config.Duration(time.Second)
	s := NewSlskd(cfg, 0, nil)
	for i := 0; i < 2; i++ {
		var out map[string]any
		if _, _, err := s.do(context.Background(), http.MethodGet, "/api/v0/searches/test", nil, &out); err != nil {
			t.Fatalf("do %d: %v", i, err)
		}
	}
	if sessionCalls != 1 {
		t.Fatalf("токен должен кэшироваться: sessionCalls=%d", sessionCalls)
	}
	mu.Lock()
	force401 = true
	mu.Unlock()
	var out map[string]any
	if _, _, err := s.do(context.Background(), http.MethodGet, "/api/v0/searches/test", nil, &out); err != nil {
		t.Fatalf("повтор после 401: %v", err)
	}
	if sessionCalls != 2 {
		t.Fatalf("после 401 должен быть повторный логин: sessionCalls=%d", sessionCalls)
	}
}

func TestSlskdRequiresAuth(t *testing.T) {
	cfg := config.Default().Slskd
	cfg.URL = "http://127.0.0.1:1"
	cfg.APIKey = ""
	cfg.Username = ""
	cfg.Password = ""
	s := NewSlskd(cfg, 0, nil)
	_, err := s.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Type: "soulseek", Query: "q"}, t.TempDir(), nil)
	if !model.IsManual(err) || !strings.Contains(err.Error(), "не заданы api_key или username/password") {
		t.Fatalf("без api_key и username/password ожидалась manual-ошибка: %v", err)
	}
	if _, _, err := s.do(context.Background(), http.MethodGet, "/api/v0/searches/x", nil, nil); !model.IsManual(err) {
		t.Fatalf("do должен возвращать ManualError: %v", err)
	}
	// username без пароля — тоже ManualError.
	cfg.Username = "u"
	cfg.Password = ""
	s2 := NewSlskd(cfg, 0, nil)
	if _, err := s2.Fetch(context.Background(), model.Track{Title: "T"}, model.Recipe{Query: "q"}, t.TempDir(), nil); !model.IsManual(err) {
		t.Fatalf("username без пароля: ожидалась manual-ошибка: %v", err)
	}
}

func TestSlskdFindDownloadedPriority(t *testing.T) {
	dir := t.TempDir()
	writeAt := func(rel string, size int, mod time.Time) string {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
		return p
	}
	now := time.Now()
	// Регрессия: раньше файл с тем же размером перезаписывал best более старым (b/ старше a/).
	newerA := writeAt("a/song.flac", 10, now.Add(-time.Minute))
	_ = writeAt("b/song.flac", 10, now.Add(-2*time.Hour))
	// Несовпавший размер новее — должен быть отброшен.
	_ = writeAt("c/song.flac", 99, now)
	cfg := config.Default().Slskd
	cfg.DownloadsDir = dir
	s := NewSlskd(cfg, 0, nil)
	got, err := s.findDownloaded(remoteFile{Filename: `Music\Artist\song.flac`, Size: 10}, "no-peer")
	if err != nil || got != newerA {
		t.Fatalf("ожидался самый свежий файл точного размера %q, получено %q err=%v", newerA, got, err)
	}
	// peer-подкаталог имеет приоритет даже перед более свежим файлом.
	peerFile := writeAt("peer1/Artist/song.flac", 10, now.Add(-3*time.Hour))
	got, err = s.findDownloaded(remoteFile{Filename: `Music\Artist\song.flac`, Size: 10}, "peer1")
	if err != nil || got != peerFile {
		t.Fatalf("ожидался файл в peer-подкаталоге %q, получено %q err=%v", peerFile, got, err)
	}
	// Если подходящего размера нет вовсе — ошибка, а не чужой файл.
	if _, err := s.findDownloaded(remoteFile{Filename: `song.flac`, Size: 7}, "peer1"); err == nil || !strings.Contains(err.Error(), "размером 7") {
		t.Fatalf("несовпавший размер должен отбрасываться: %v", err)
	}
	// Без указания peer выбирается самый свежий среди точного размера (peer1 старее newerA).
	got, err = s.findDownloaded(remoteFile{Filename: `song.flac`, Size: 10}, "")
	if err != nil || got != newerA {
		t.Fatalf("без peer ожидался %q, получено %q err=%v", newerA, got, err)
	}
}

func TestSlskdWaitResponsesCanceledContextReturnsError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		c := calls
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "id", "responses": []map[string]any{{
				"username": "p", "files": []map[string]any{{"filename": "A/song.flac", "size": 10, "length": float64(100 + c)}},
			}},
		})
		if c == 2 {
			cancel()
		}
	}))
	defer srv.Close()
	cfg := config.Default().Slskd
	cfg.URL = srv.URL
	cfg.APIKey = "k"
	cfg.PollInterval = config.Duration(10 * time.Millisecond)
	cfg.SearchTimeout = config.Duration(2 * time.Second)
	s := NewSlskd(cfg, 0, nil)
	resp, err := s.waitResponses(ctx, "id")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("при отмене контекста ожидалась context.Canceled, получено err=%v resp=%+v", err, resp)
	}
	if resp != nil {
		t.Fatalf("при отмене не должен возвращаться последний resp: %+v", resp)
	}
}

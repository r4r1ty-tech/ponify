package qbit

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockQBT struct {
	mu          sync.Mutex
	user, pass  string
	torrents    map[string]*TorrentInfo
	files       []TorrentFile
	addPaused   bool
	addStopped  bool
	addSave     string
	addResponse string
	prios       []string
	started     []string
	stopped     []string
	deleted     []string
	delFiles    []bool
	force403    bool
	loginCount  int
}

func newMockQBT(t *testing.T) (*mockQBT, *httptest.Server) {
	m := &mockQBT{user: "admin", pass: "SECRETPASS123", torrents: map[string]*TorrentInfo{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.loginCount++
		_ = r.ParseForm()
		if r.Form.Get("username") == m.user && r.Form.Get("password") == m.pass {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "secret-cookie-value", Path: "/"})
			_, _ = w.Write([]byte("Ok."))
			return
		}
		_, _ = w.Write([]byte("Fails."))
	})
	auth := func(w http.ResponseWriter, r *http.Request) bool {
		if m.force403 {
			w.WriteHeader(http.StatusForbidden)
			return false
		}
		c, err := r.Cookie("SID")
		if err != nil || c.Value != "secret-cookie-value" {
			w.WriteHeader(http.StatusForbidden)
			return false
		}
		return true
	}
	mux.HandleFunc("/api/v2/torrents/add", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		_ = r.ParseForm()
		m.addPaused = r.Form.Get("paused") == "true"
		m.addStopped = r.Form.Get("stopped") == "true"
		m.addSave = r.Form.Get("savepath")
		if m.addResponse != "" {
			_, _ = w.Write([]byte(m.addResponse))
			return
		}
		h := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		if u := r.Form.Get("urls"); strings.Contains(u, "urn:btih:") {
			if i := strings.Index(u, "urn:btih:"); i >= 0 {
				rest := u[i+len("urn:btih:"):]
				if e := strings.IndexAny(rest, "&"); e >= 0 {
					rest = rest[:e]
				}
				h = strings.ToLower(rest)
			}
		}
		m.torrents[h] = &TorrentInfo{Hash: h, Name: "album", SavePath: m.addSave, Category: r.Form.Get("category"), State: "downloading", Progress: 0}
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		hashes := r.URL.Query().Get("hashes")
		out := []TorrentInfo{}
		for h, ti := range m.torrents {
			if hashes == "" || strings.Contains(hashes, h) {
				out = append(out, *ti)
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/api/v2/torrents/files", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(m.files)
	})
	mux.HandleFunc("/api/v2/torrents/filePrio", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		_ = r.ParseForm()
		m.prios = append(m.prios, r.Form.Get("id")+"="+r.Form.Get("priority"))
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/torrents/start", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		_ = r.ParseForm()
		m.started = append(m.started, r.Form.Get("hashes"))
		for _, ti := range m.torrents {
			ti.State = "downloading"
		}
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/torrents/stop", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		_ = r.ParseForm()
		m.stopped = append(m.stopped, r.Form.Get("hashes"))
		_, _ = w.Write([]byte("Ok."))
	})
	mux.HandleFunc("/api/v2/torrents/delete", func(w http.ResponseWriter, r *http.Request) {
		if !auth(w, r) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		_ = r.ParseForm()
		m.deleted = append(m.deleted, r.Form.Get("hashes"))
		m.delFiles = append(m.delFiles, r.Form.Get("deleteFiles") == "true")
		delete(m.torrents, strings.ToLower(r.Form.Get("hashes")))
		_, _ = w.Write([]byte("Ok."))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return m, srv
}

func TestClientFullCycleAndNoSecretsInLogs(t *testing.T) {
	m, srv := newMockQBT(t)
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c := New(srv.URL, "admin", "SECRETPASS123", log)
	ctx := context.Background()
	if err := c.Login(ctx); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := c.AddTorrent(ctx, []string{"magnet:?xt=urn:btih:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}, "/incoming", "ponify"); err != nil {
		t.Fatalf("AddTorrent: %v", err)
	}
	if m.addPaused || m.addStopped || m.addSave != "/incoming" {
		t.Fatalf("новый торрент должен добавляться запущенным: paused=%v stopped=%v save=%q", m.addPaused, m.addStopped, m.addSave)
	}
	hash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	info, err := c.Info(ctx, hash)
	if err != nil || info == nil || info.State != "downloading" {
		t.Fatalf("Info: %+v %v", info, err)
	}
	files := []TorrentFile{{Index: 0, Name: "album/01.flac"}, {Index: 1, Name: "album/readme.txt"}}
	m.files = files
	gotFiles, err := c.Files(ctx, hash)
	if err != nil || len(gotFiles) != 2 || gotFiles[0].Name != "album/01.flac" {
		t.Fatalf("Files: %+v %v", gotFiles, err)
	}
	if err := c.SetFilePriority(ctx, hash, []int{1}, 0); err != nil {
		t.Fatal(err)
	}
	if err := c.SetFilePriority(ctx, hash, []int{0}, 1); err != nil {
		t.Fatal(err)
	}
	if len(m.prios) != 2 || m.prios[0] != "1=0" || m.prios[1] != "0=1" {
		t.Fatalf("prios: %v", m.prios)
	}
	if err := c.StartTorrent(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if err := c.StopTorrent(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteTorrent(ctx, hash, true); err != nil {
		t.Fatal(err)
	}
	if len(m.started) != 1 || len(m.stopped) != 1 || len(m.deleted) != 1 || !m.delFiles[0] {
		t.Fatalf("calls: start=%v stop=%v del=%v delFiles=%v", m.started, m.stopped, m.deleted, m.delFiles)
	}
	// Повторный логин после 403.
	m.force403 = true
	if _, err := c.Info(ctx, hash); err == nil {
		t.Fatal("ожидалась ошибка 403")
	}
	m.force403 = false
	if _, err := c.Info(ctx, hash); err != nil {
		t.Fatalf("повторный вход после 403: %v", err)
	}
	logs := buf.String()
	if strings.Contains(logs, "SECRETPASS123") || strings.Contains(logs, "secret-cookie-value") {
		t.Fatalf("утечка секрета в логах: %s", logs)
	}
}

func TestClientWrongPasswordNoSecretInErrorOrLogs(t *testing.T) {
	_, srv := newMockQBT(t)
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	c := New(srv.URL, "admin", "WRONGSECRET999", log)
	err := c.Login(context.Background())
	if err == nil {
		t.Fatal("ожидалась ошибка логина")
	}
	if strings.Contains(err.Error(), "WRONGSECRET999") {
		t.Fatalf("пароль в тексте ошибки: %v", err)
	}
	c2 := New(srv.URL, "admin", "WRONGSECRET999", log)
	if err := c2.AddTorrent(context.Background(), []string{"magnet:?xt=urn:btih:abc"}, "/in", "ponify"); err == nil {
		t.Fatal("ожидалась ошибка авторизации")
	}
	if strings.Contains(buf.String(), "WRONGSECRET999") {
		t.Fatalf("пароль в логах: %s", buf.String())
	}
}

func TestClientNotConfigured(t *testing.T) {
	c := New("", "u", "p", nil)
	if c.Configured() {
		t.Fatal("пустой URL не должен считаться настроенным")
	}
	if err := c.Login(context.Background()); err == nil {
		t.Fatal("ожидалась ошибка")
	}
}

func TestClientRequestTimeoutAndCanceledContext(t *testing.T) {
	if New("http://x", "", "", nil).hc.Timeout != 30*time.Second {
		t.Fatal("ожидался таймаут 30s")
	}
	_, srv := newMockQBT(t)
	c := New(srv.URL, "admin", "SECRETPASS123", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.AddTorrent(ctx, []string{"magnet:?xt=urn:btih:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}, "/incoming", "ponify"); err == nil {
		t.Fatal("ожидалась ошибка отменённого контекста")
	}
}

func TestAddTorrentRejectsFailsBody(t *testing.T) {
	m, srv := newMockQBT(t)
	m.addResponse = "Fails."
	c := New(srv.URL, "admin", "SECRETPASS123", nil)
	if err := c.AddTorrent(context.Background(), []string{"magnet:?xt=urn:btih:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}, "/incoming", "ponify"); err == nil || !strings.Contains(err.Error(), "add отклонён") {
		t.Fatalf("ожидалась ошибка Fails.: %v", err)
	}
}

// Package qbit — минимальный клиент qBittorrent Web API v2 (login, add, files, filePrio, info, start/stop, delete).
package qbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/sanitize"
)

// Client — клиент qBittorrent Web API v2. Пароль и cookie никогда не логируются.
type Client struct {
	base     string
	username string
	password string
	hc       *http.Client
	log      *slog.Logger
	mu       sync.Mutex
	loggedIn bool
}

// TorrentFile — элемент списка файлов торрента.
type TorrentFile struct {
	Index    int     `json:"index"`
	Name     string  `json:"name"`
	Size     int64   `json:"size"`
	Progress float64 `json:"progress"`
	Priority int     `json:"priority"`
}

// TorrentInfo — элемент списка торрентов.
type TorrentInfo struct {
	Hash        string  `json:"hash"`
	Name        string  `json:"name"`
	SavePath    string  `json:"save_path"`
	ContentPath string  `json:"content_path"`
	Category    string  `json:"category"`
	State       string  `json:"state"`
	Progress    float64 `json:"progress"`
	Size        int64   `json:"size"`
	Downloaded  int64   `json:"downloaded"`
	DlSpeed     int64   `json:"dlspeed"`
	ETA         int64   `json:"eta"`
}

// New создаёт клиент. Таймаут HTTP-запроса — 30 секунд по умолчанию.
func New(baseURL, username, password string, log *slog.Logger) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{
		base:     strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		username: username,
		password: password,
		hc: &http.Client{
			Jar:     jar,
			Timeout: 30 * time.Second,
		},
		log: log,
	}
}

// Configured сообщает, задан ли URL qBittorrent.
func (c *Client) Configured() bool {
	return c != nil && c.base != ""
}

// Login выполняет POST /api/v2/auth/login и сохраняет cookie в jar.
func (c *Client) Login(ctx context.Context) error {
	if !c.Configured() {
		return errors.New("qBittorrent не настроен (qbt.url пуст)")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loginLocked(ctx)
}

func (c *Client) loginLocked(ctx context.Context) error {
	form := url.Values{}
	form.Set("username", c.username)
	form.Set("password", c.password)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", c.base)
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("qbt login: %w", sanitize.HTTPError(req.URL, err))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	text := strings.TrimSpace(string(body))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("qbt login: статус %d", resp.StatusCode)
	}
	if text != "Ok." && text != "ok." && !strings.EqualFold(text, "ok") {
		return fmt.Errorf("qbt login отклонён (статус %d)", resp.StatusCode)
	}
	c.loggedIn = true
	if c.log != nil {
		c.log.Debug("qbt: вход выполнен")
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string, form url.Values, out any) error {
	if !c.Configured() {
		return errors.New("qBittorrent не настроен (qbt.url пуст)")
	}
	for attempt := 0; attempt < 2; attempt++ {
		c.mu.Lock()
		needLogin := !c.loggedIn
		if needLogin {
			if err := c.loginLocked(ctx); err != nil {
				c.mu.Unlock()
				return err
			}
		}
		c.mu.Unlock()

		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
		if err != nil {
			return err
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		req.Header.Set("Referer", c.base)
		resp, err := c.hc.Do(req)
		if err != nil {
			return fmt.Errorf("qbt %s %s: %w", method, pathOnly(path), sanitize.HTTPError(req.URL, err))
		}
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if rerr != nil {
			return fmt.Errorf("qbt %s %s: чтение ответа: %w", method, pathOnly(path), rerr)
		}
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
			c.mu.Lock()
			c.loggedIn = false
			c.mu.Unlock()
			if attempt == 0 {
				continue
			}
			return fmt.Errorf("qbt %s %s: доступ запрещён (%d)", method, pathOnly(path), resp.StatusCode)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("qbt %s %s: статус %d: %s", method, pathOnly(path), resp.StatusCode, snippet(data))
		}
		if out == nil && strings.HasPrefix(pathOnly(path), "/api/v2/torrents/add") {
			if bodyText := strings.TrimSpace(string(data)); bodyText != "" && !strings.EqualFold(bodyText, "Ok.") {
				return fmt.Errorf("qbt add отклонён: %s", snippet(data))
			}
		}
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("qbt %s %s: разбор JSON: %w", method, pathOnly(path), err)
			}
		}
		if c.log != nil {
			c.log.Debug("qbt запрос", "method", method, "path", pathOnly(path), "status", resp.StatusCode)
		}
		return nil
	}
	return errors.New("qbt: не удалось выполнить запрос после повторного входа")
}

func pathOnly(p string) string {
	if i := strings.IndexByte(p, '?'); i >= 0 {
		return p[:i]
	}
	return p
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// AddTorrent добавляет magnet/URL в qBittorrent запущенным (paused=false, stopped=false).
// На qBittorrent 5.x остановленный при добавлении магнит не получает метаданные/filelist,
// поэтому торрент стартует сразу, а остановка выполняется после появления файлов.
// Необязательный аргумент paused оставлен для совместимости сигнатуры и игнорируется:
// политика — всегда добавлять запущенным.
func (c *Client) AddTorrent(ctx context.Context, urls []string, savePath, category string, _ ...bool) error {
	if len(urls) == 0 {
		return errors.New("qbt add: пустой список url")
	}
	form := url.Values{}
	form.Set("urls", strings.Join(urls, "\n"))
	if savePath != "" {
		form.Set("savepath", savePath)
	}
	if category != "" {
		form.Set("category", category)
	}
	// Передаём оба параметра для совместимости qBittorrent 4.x (paused) и 5.x (stopped).
	form.Set("paused", "false")
	form.Set("stopped", "false")
	return c.do(ctx, http.MethodPost, "/api/v2/torrents/add", form, nil)
}

// Info возвращает информацию о торренте по хешу (nil, если не найден).
func (c *Client) Info(ctx context.Context, hash string) (*TorrentInfo, error) {
	q := url.Values{}
	q.Set("hashes", strings.ToLower(hash))
	var list []TorrentInfo
	if err := c.do(ctx, http.MethodGet, "/api/v2/torrents/info?"+q.Encode(), nil, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	info := list[0]
	return &info, nil
}

// ListHashes возвращает множество хешей всех торрентов.
func (c *Client) ListHashes(ctx context.Context) (map[string]struct{}, error) {
	var list []TorrentInfo
	if err := c.do(ctx, http.MethodGet, "/api/v2/torrents/info", nil, &list); err != nil {
		return nil, err
	}
	out := make(map[string]struct{}, len(list))
	for _, t := range list {
		out[strings.ToLower(t.Hash)] = struct{}{}
	}
	return out, nil
}

// Files возвращает список файлов торрента.
func (c *Client) Files(ctx context.Context, hash string) ([]TorrentFile, error) {
	q := url.Values{}
	q.Set("hash", strings.ToLower(hash))
	var files []TorrentFile
	if err := c.do(ctx, http.MethodGet, "/api/v2/torrents/files?"+q.Encode(), nil, &files); err != nil {
		return nil, err
	}
	return files, nil
}

// SetFilePriority устанавливает приоритет (0 — не качать, 1 — качать) для файлов с указанными индексами.
func (c *Client) SetFilePriority(ctx context.Context, hash string, ids []int, priority int) error {
	if len(ids) == 0 {
		return nil
	}
	const chunk = 100
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		parts := make([]string, 0, end-start)
		for _, id := range ids[start:end] {
			parts = append(parts, strconv.Itoa(id))
		}
		form := url.Values{}
		form.Set("hash", strings.ToLower(hash))
		form.Set("id", strings.Join(parts, "|"))
		form.Set("priority", strconv.Itoa(priority))
		if err := c.do(ctx, http.MethodPost, "/api/v2/torrents/filePrio", form, nil); err != nil {
			return err
		}
	}
	return nil
}

// StartTorrent возобновляет торрент.
func (c *Client) StartTorrent(ctx context.Context, hash string) error {
	form := url.Values{}
	form.Set("hashes", strings.ToLower(hash))
	return c.do(ctx, http.MethodPost, "/api/v2/torrents/start", form, nil)
}

// StopTorrent останавливает торрент.
func (c *Client) StopTorrent(ctx context.Context, hash string) error {
	form := url.Values{}
	form.Set("hashes", strings.ToLower(hash))
	return c.do(ctx, http.MethodPost, "/api/v2/torrents/stop", form, nil)
}

// DeleteTorrent удаляет торрент из qBittorrent (опционально с файлами).
func (c *Client) DeleteTorrent(ctx context.Context, hash string, deleteFiles bool) error {
	form := url.Values{}
	form.Set("hashes", strings.ToLower(hash))
	form.Set("deleteFiles", strconv.FormatBool(deleteFiles))
	return c.do(ctx, http.MethodPost, "/api/v2/torrents/delete", form, nil)
}

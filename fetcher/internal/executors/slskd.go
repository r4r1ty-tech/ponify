package executors

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/r4r1ty-tech/ponify/fetcher/internal/config"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/model"
	"github.com/r4r1ty-tech/ponify/fetcher/internal/sanitize"
)

const defaultSlskdStallTimeout = 120 * time.Second

// Slskd — исполнитель рецепта soulseek через slskd REST API (или manual-режим).
type Slskd struct {
	CFG          config.Slskd
	MaxSizeBytes int64
	Log          *slog.Logger
	HC           *http.Client
	StallTimeout time.Duration

	mu    sync.Mutex
	token string
}

// NewSlskd создаёт исполнителя Soulseek с общим лимитом размера файла maxSize байт.
func NewSlskd(cfg config.Slskd, maxSize int64, log *slog.Logger) *Slskd {
	reqTimeout := cfg.RequestTimeout.D()
	if reqTimeout <= 0 {
		reqTimeout = 30 * time.Second
	}
	return &Slskd{CFG: cfg, MaxSizeBytes: maxSize, Log: log, HC: &http.Client{Timeout: reqTimeout}}
}

func (s *Slskd) requestTimeout() time.Duration {
	if d := s.CFG.RequestTimeout.D(); d > 0 {
		return d
	}
	return 30 * time.Second
}

type remoteFile struct {
	Filename   string  `json:"filename"`
	Size       int64   `json:"size"`
	Length     float64 `json:"length"`
	BitRate    int     `json:"bitRate"`
	BitDepth   int     `json:"bitDepth"`
	SampleRate int     `json:"sampleRate"`
	IsLocked   bool    `json:"isLocked"`
}

type peerResponse struct {
	Username string       `json:"username"`
	Files    []remoteFile `json:"files"`
}

type searchState struct {
	ID         string         `json:"id"`
	SearchText string         `json:"searchText"`
	Responses  []peerResponse `json:"responses"`
}

func (s *Slskd) baseURL() string {
	return strings.TrimRight(strings.TrimSpace(s.CFG.URL), "/")
}

// requireAuth требует api_key либо username/password; иначе ручной разбор (переход к alt-рецептам).
func (s *Slskd) requireAuth() error {
	if strings.TrimSpace(s.CFG.APIKey) != "" {
		return nil
	}
	if strings.TrimSpace(s.CFG.Username) != "" && s.CFG.Password != "" {
		return nil
	}
	return model.Manual("slskd: не заданы api_key или username/password")
}

func (s *Slskd) httpClient() *http.Client {
	if s.HC != nil {
		return s.HC
	}
	return http.DefaultClient
}

func (s *Slskd) do(ctx context.Context, method, path string, body any, out any) (int, []byte, error) {
	base := s.baseURL()
	if base == "" {
		return 0, nil, model.Manual("slskd не настроен (slskd.url пуст)")
	}
	if err := s.requireAuth(); err != nil {
		return 0, nil, err
	}
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		rctx, cancel := context.WithTimeout(ctx, s.requestTimeout())
		var rdr io.Reader
		if payload != nil {
			rdr = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(rctx, method, base+path, rdr)
		if err != nil {
			cancel()
			return 0, nil, fmt.Errorf("slskd %s %s: некорректный URL", method, path)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "application/json")
		if s.CFG.APIKey != "" {
			req.Header.Set("X-API-Key", s.CFG.APIKey)
		} else if s.CFG.Username != "" {
			token, terr := s.sessionToken(rctx)
			if terr != nil {
				cancel()
				return 0, nil, terr
			}
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := s.httpClient().Do(req)
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return 0, nil, ctx.Err()
			}
			return 0, nil, fmt.Errorf("slskd %s %s: %w", method, path, sanitize.HTTPError(req.URL, err))
		}
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		status := resp.StatusCode
		resp.Body.Close()
		cancel()
		if rerr != nil {
			return status, nil, fmt.Errorf("slskd %s %s: чтение ответа: %w", method, path, rerr)
		}
		if status == http.StatusUnauthorized && s.CFG.APIKey == "" && s.CFG.Username != "" && attempt == 0 {
			// Токен сессии мог истечь — сбрасываем и пробуем войти заново.
			s.invalidateToken()
			continue
		}
		if status < 200 || status >= 300 {
			return status, data, fmt.Errorf("slskd %s %s: статус %d", method, path, status)
		}
		if out != nil && len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return status, data, fmt.Errorf("slskd %s %s: разбор JSON: %w", method, path, err)
			}
		}
		return status, data, nil
	}
	return 0, nil, fmt.Errorf("slskd %s %s: ошибка авторизации", method, path)
}

func (s *Slskd) invalidateToken() {
	s.mu.Lock()
	s.token = ""
	s.mu.Unlock()
}

func (s *Slskd) sessionToken(ctx context.Context) (string, error) {
	if err := s.requireAuth(); err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.token != "" {
		tok := s.token
		s.mu.Unlock()
		return tok, nil
	}
	s.mu.Unlock()
	rctx, cancel := context.WithTimeout(ctx, s.requestTimeout())
	defer cancel()
	body := map[string]string{"username": s.CFG.Username, "password": s.CFG.Password}
	data, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, s.baseURL()+"/api/v0/session", bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("slskd login: некорректный URL")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("slskd login: %w", sanitize.HTTPError(req.URL, err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("slskd login: статус %d", resp.StatusCode)
	}
	trim := bytes.TrimSpace(raw)
	var obj struct {
		Token string `json:"token"`
	}
	var token string
	if json.Unmarshal(trim, &obj) == nil && obj.Token != "" {
		token = obj.Token
	} else {
		var str string
		if json.Unmarshal(trim, &str) == nil && str != "" {
			token = str
		} else if len(trim) > 0 && len(trim) < 4096 {
			token = string(trim)
		}
	}
	if token == "" {
		return "", errors.New("slskd login: не удалось получить токен")
	}
	s.mu.Lock()
	s.token = token
	s.mu.Unlock()
	if s.Log != nil {
		s.Log.Debug("slskd: сессия установлена")
	}
	return token, nil
}

func newSearchID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("ponify-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// Fetch ищет трек в slskd, выбирает файл и ожидает завершения трансфера.
func (s *Slskd) Fetch(ctx context.Context, track model.Track, recipe model.Recipe, workDir string, progress func(model.Status)) (model.FetchResult, error) {
	if strings.EqualFold(s.CFG.Mode, "manual") || s.baseURL() == "" {
		if strings.EqualFold(s.CFG.Mode, "manual") {
			return model.FetchResult{}, model.Manual("soulseek: режим manual")
		}
		return model.FetchResult{}, model.Manual("soulseek: slskd не настроен")
	}
	query := strings.TrimSpace(recipe.Query)
	if query == "" {
		query = strings.TrimSpace(track.ArtistLine() + " " + track.Title)
	}
	if query == "" {
		return model.FetchResult{}, errors.New("soulseek-рецепт без query")
	}
	report(progress, model.StatusSearching)

	searchID := newSearchID()
	reqBody := map[string]any{"id": searchID, "searchText": query}
	var created searchState
	if _, _, err := s.do(ctx, http.MethodPost, "/api/v0/searches", reqBody, &created); err != nil {
		return model.FetchResult{}, err
	}
	if created.ID != "" {
		searchID = created.ID
	}
	responses, err := s.waitResponses(ctx, searchID)
	if err != nil {
		return model.FetchResult{}, err
	}
	// Удаляем поиск из slskd (не критично).
	cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, _, _ = s.do(cleanCtx, http.MethodDelete, "/api/v0/searches/"+url.PathEscape(searchID), nil, nil)
	cancel()

	peer, file, err := SelectSlskdFile(responses, recipe, track, s.MaxSizeBytes)
	if err != nil {
		return model.FetchResult{}, err
	}
	if s.MaxSizeBytes > 0 && file.Size > s.MaxSizeBytes {
		return model.FetchResult{}, fmt.Errorf("soulseek: файл %q размером %d байт превышает лимит %d", baseNameAny(file.Filename), file.Size, s.MaxSizeBytes)
	}
	report(progress, model.StatusDownloading)
	transferID, err := s.enqueueDownload(ctx, peer, file)
	if err != nil {
		return model.FetchResult{}, err
	}
	if err := s.waitTransfer(ctx, track.Label(), peer, file.Filename, transferID); err != nil {
		return model.FetchResult{}, err
	}
	local, err := s.findDownloaded(file, peer)
	if err != nil {
		return model.FetchResult{}, err
	}
	if s.MaxSizeBytes > 0 {
		if st, serr := os.Stat(local); serr == nil && st.Size() > s.MaxSizeBytes {
			return model.FetchResult{}, fmt.Errorf("soulseek: скачанный файл %q размером %d байт превышает лимит %d", baseNameAny(file.Filename), st.Size(), s.MaxSizeBytes)
		}
	}
	if s.Log != nil {
		s.Log.Info("slskd скачал", "isrc", track.Label(), "peer", redactPeer(peer), "file", baseNameAny(file.Filename))
	}
	return model.FetchResult{Path: local, SourceType: "soulseek"}, nil
}

func responsesSignature(resp []peerResponse) string {
	data, err := json.Marshal(resp)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *Slskd) waitResponses(ctx context.Context, id string) ([]peerResponse, error) {
	timeout := s.CFG.SearchTimeout.D()
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	poll := s.CFG.PollInterval.D()
	if poll <= 0 {
		poll = time.Second
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var last []peerResponse
	lastSig := ""
	stable := 0
	timeoutResult := func() ([]peerResponse, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(last) > 0 {
			return last, nil
		}
		return nil, fmt.Errorf("slskd: таймаут поиска (%s)", timeout)
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		var st searchState
		_, _, err := s.do(waitCtx, http.MethodGet, "/api/v0/searches/"+url.PathEscape(id), nil, &st)
		if err != nil {
			if waitCtx.Err() != nil {
				return timeoutResult()
			}
			return nil, err
		}
		resp := st.Responses
		if len(resp) == 0 {
			var extra []peerResponse
			if _, _, eerr := s.do(waitCtx, http.MethodGet, "/api/v0/searches/"+url.PathEscape(id)+"/responses", nil, &extra); eerr == nil && len(extra) > 0 {
				resp = extra
			}
		}
		if len(resp) > 0 {
			last = resp
			sig := responsesSignature(resp)
			if sig == lastSig {
				stable++
			} else {
				stable = 0
				lastSig = sig
			}
			if stable >= 1 {
				return resp, nil
			}
		}
		select {
		case <-waitCtx.Done():
			return timeoutResult()
		case <-ticker.C:
		}
	}
}

// SelectSlskdFile выбирает подходящий удалённый файл из ответов поиска.
func SelectSlskdFile(responses []peerResponse, recipe model.Recipe, track model.Track, maxSize int64) (string, remoteFile, error) {
	type cand struct {
		peer  string
		file  remoteFile
		score float64
	}
	var cands []cand
	oversized := 0
	wantPeer := strings.ToLower(strings.TrimSpace(recipe.Peer))
	wantPath := normalizeRemotePath(recipe.RemotePath)
	for _, r := range responses {
		for _, f := range r.Files {
			name := normalizeRemotePath(f.Filename)
			if name == "" {
				continue
			}
			if recipe.RemotePath == "" && !isAudioName(f.Filename) {
				continue
			}
			if maxSize > 0 && f.Size > maxSize {
				oversized++
				continue
			}
			score := 0.0
			if wantPeer != "" {
				if strings.ToLower(strings.TrimSpace(r.Username)) != wantPeer {
					continue
				}
				score += 5000
			}
			if wantPath != "" {
				base := normalizeRemotePath(baseNameAny(recipe.RemotePath))
				if name == wantPath {
					score += 100000
				} else if strings.HasSuffix(name, "/"+base) || baseNameAny(name) == base {
					score += 50000
				} else {
					continue
				}
			}
			if f.IsLocked {
				score -= 1000
			} else {
				score += 100
			}
			if track.DurationMS > 0 && f.Length > 0 {
				diff := int64(f.Length*1000+0.5) - track.DurationMS
				if diff < 0 {
					diff = -diff
				}
				if diff <= 3000 {
					score += 2000
				} else {
					score -= 200
				}
			}
			score += titleScore(f.Filename, track)
			// Качество: предпочитаем lossless при ожидании flac, иначе просто lossless > lossy.
			ext := strings.ToLower(filepath.Ext(strings.ReplaceAll(f.Filename, "\\", "/")))
			if ext == ".flac" || ext == ".wav" || ext == ".ape" || ext == ".alac" || ext == ".aiff" {
				score += 300
			}
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(recipe.Quality)), "flac") && (ext == ".flac" || ext == ".ape" || ext == ".wav") {
				score += 200
			}
			if f.BitDepth > 16 || f.SampleRate > 44100 {
				score += 10
			}
			if strings.Contains(strings.ToLower(r.Username), "ponify") {
				// без спец-бонусов
			}
			cands = append(cands, cand{peer: r.Username, file: f, score: score})
		}
	}
	if len(cands) == 0 {
		if oversized > 0 {
			return "", remoteFile{}, fmt.Errorf("soulseek: все кандидаты (%d) превышают лимит размера %d байт", oversized, maxSize)
		}
		return "", remoteFile{}, fmt.Errorf("soulseek: подходящий файл не найден (ответов: %d)", len(responses))
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		if cands[i].peer != cands[j].peer {
			return cands[i].peer < cands[j].peer
		}
		return cands[i].file.Filename < cands[j].file.Filename
	})
	return cands[0].peer, cands[0].file, nil
}

func normalizeRemotePath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	return strings.ToLower(strings.TrimPrefix(p, "/"))
}

func (s *Slskd) enqueueDownload(ctx context.Context, peer string, file remoteFile) (string, error) {
	body := []map[string]any{{"filename": file.Filename, "size": file.Size}}
	var raw json.RawMessage
	_, data, err := s.do(ctx, http.MethodPost, "/api/v0/transfers/downloads/"+url.PathEscape(peer), body, &raw)
	if err != nil {
		return "", err
	}
	// Ищем id трансфера в ответе.
	if id, ok := findTransferID(data, file.Filename); ok {
		return id, nil
	}
	return "", nil
}

func (s *Slskd) waitTransfer(ctx context.Context, label, peer, remote, id string) error {
	timeout := s.CFG.TransferTimeout.D()
	if timeout <= 0 {
		timeout = 20 * time.Minute
	}
	stallTimeout := s.StallTimeout
	if stallTimeout <= 0 {
		stallTimeout = defaultSlskdStallTimeout
	}
	poll := s.CFG.PollInterval.D()
	if poll <= 0 {
		poll = time.Second
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	lastBytes := int64(-1)
	lastAdvance := time.Now()
	lastProgressLog := time.Time{}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		var raw json.RawMessage
		_, data, err := s.do(waitCtx, http.MethodGet, "/api/v0/transfers/downloads/"+url.PathEscape(peer), nil, &raw)
		if err != nil {
			if id != "" && ctx.Err() == nil && waitCtx.Err() == nil {
				var raw2 json.RawMessage
				if _, d2, e2 := s.do(waitCtx, http.MethodGet, "/api/v0/transfers/downloads/"+url.PathEscape(peer)+"/"+url.PathEscape(id), nil, &raw2); e2 == nil {
					data = d2
					err = nil
				}
			}
			if err != nil {
				if waitCtx.Err() != nil && ctx.Err() == nil {
					return fmt.Errorf("slskd: таймаут трансфера (%s)", timeout)
				}
				return err
			}
		}
		state, bytesTransferred, totalBytes, ok := findTransferProgress(data, remote)
		if ok {
			ls := strings.ToLower(strings.TrimSpace(state))
			if strings.Contains(ls, "succeeded") && !strings.Contains(ls, "errored") {
				return nil
			}
			if strings.Contains(ls, "errored") || strings.Contains(ls, "cancelled") || strings.Contains(ls, "timedout") || strings.Contains(ls, "timed out") || strings.Contains(ls, "failed") || strings.Contains(ls, "denied") {
				return fmt.Errorf("slskd: трансфер %s завершился состоянием %q", baseNameAny(remote), state)
			}
			if bytesTransferred > lastBytes {
				lastBytes = bytesTransferred
				lastAdvance = time.Now()
			}
		}
		if time.Since(lastAdvance) >= stallTimeout {
			return fmt.Errorf("slskd: трансфер %s завис без прогресса %s (state=%q)", baseNameAny(remote), stallTimeout, state)
		}
		if s.Log != nil && time.Since(lastProgressLog) >= 5*time.Second {
			lastProgressLog = time.Now()
			s.Log.Info("slskd прогресс", "isrc", label, "bytes", bytesTransferred, "total", totalBytes, "state", state)
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("slskd: таймаут трансфера (%s)", timeout)
		case <-ticker.C:
		}
	}
}

func pathHasPeer(baseDir, filePath, peerLower string) bool {
	if peerLower == "" {
		return false
	}
	rel, err := filepath.Rel(baseDir, filePath)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i := 0; i < len(parts)-1; i++ {
		if strings.ToLower(parts[i]) == peerLower {
			return true
		}
	}
	return false
}

func (s *Slskd) findDownloaded(file remoteFile, peer string) (string, error) {
	dir := s.CFG.DownloadsDir
	if dir == "" {
		return "", errors.New("slskd.downloads_dir не задан: негде искать скачанный файл")
	}
	dir = expandHomePath(dir)
	wantBase := baseNameAny(file.Filename)
	peerLower := strings.ToLower(strings.TrimSpace(peer))
	type candidate struct {
		path      string
		mod       time.Time
		peerMatch bool
	}
	var best *candidate
	mismatched := 0
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.EqualFold(d.Name(), wantBase) {
			return nil
		}
		st, serr := d.Info()
		if serr != nil {
			return nil
		}
		// Точный размер обязателен, если он известен; несовпавшие кандидаты отбрасываются.
		if file.Size > 0 && st.Size() != file.Size {
			mismatched++
			return nil
		}
		cand := candidate{path: p, mod: st.ModTime(), peerMatch: pathHasPeer(dir, p, peerLower)}
		if best == nil {
			cp := cand
			best = &cp
			return nil
		}
		// Приоритет: peer-подкаталог, затем самый свежий файл; при равенстве — лексикографически меньший путь.
		if cand.peerMatch != best.peerMatch {
			if cand.peerMatch {
				cp := cand
				best = &cp
			}
			return nil
		}
		if cand.mod.After(best.mod) || (cand.mod.Equal(best.mod) && cand.path < best.path) {
			cp := cand
			best = &cp
		}
		return nil
	})
	if best == nil {
		if mismatched > 0 && file.Size > 0 {
			return "", fmt.Errorf("slskd: файл %q с ожидаемым размером %d байт не найден в %s (отброшено с другим размером: %d)", wantBase, file.Size, dir, mismatched)
		}
		return "", fmt.Errorf("slskd: скачанный файл %q не найден в %s", wantBase, dir)
	}
	return best.path, nil
}

func expandHomePath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

func redactPeer(peer string) string {
	if len(peer) <= 2 {
		return "**"
	}
	return peer[:1] + "***" + peer[len(peer)-1:]
}

// findTransferState рекурсивно ищет объект трансфера с filename == remote и возвращает его state.
func findTransferState(data []byte, remote string) (string, bool) {
	st, _, _, ok := findTransferProgress(data, remote)
	return st, ok
}

func findTransferProgress(data []byte, remote string) (string, int64, int64, bool) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return "", 0, 0, false
	}
	want := normalizeRemotePath(remote)
	wantBase := normalizeRemotePath(baseNameAny(remote))
	var walk func(any) (string, int64, int64, bool)
	walk = func(x any) (string, int64, int64, bool) {
		switch t := x.(type) {
		case map[string]any:
			if fn, ok := t["filename"].(string); ok {
				st, _ := t["state"].(string)
				norm := normalizeRemotePath(fn)
				if norm == want || normalizeRemotePath(baseNameAny(fn)) == wantBase {
					if st != "" {
						return st, jsonInt64(t["bytesTransferred"]), jsonInt64(t["size"]), true
					}
				}
			}
			for _, vv := range t {
				if s, b, tot, ok := walk(vv); ok {
					return s, b, tot, true
				}
			}
		case []any:
			for _, vv := range t {
				if s, b, tot, ok := walk(vv); ok {
					return s, b, tot, true
				}
			}
		}
		return "", 0, 0, false
	}
	return walk(v)
}

func jsonInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return int64(n)
		}
	case int64:
		return n
	}
	return 0
}

func findTransferID(data []byte, remote string) (string, bool) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return "", false
	}
	want := normalizeRemotePath(remote)
	var walk func(any) (string, bool)
	walk = func(x any) (string, bool) {
		switch t := x.(type) {
		case map[string]any:
			if fn, ok := t["filename"].(string); ok && normalizeRemotePath(fn) == want {
				if id, ok := t["id"].(string); ok && id != "" {
					return id, true
				}
			}
			for _, vv := range t {
				if id, ok := walk(vv); ok {
					return id, true
				}
			}
		case []any:
			for _, vv := range t {
				if id, ok := walk(vv); ok {
					return id, true
				}
			}
		}
		return "", false
	}
	return walk(v)
}

var _ Executor = (*Slskd)(nil)

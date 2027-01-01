package api

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
)

const (
	proxyStreamBufSize     = 64 * 1024
	proxyMaxRedirects      = 10
	proxyRetryAfterSeconds = "5"
	proxyMaxURLLength      = 4096
	proxyMaxYtSearchLen    = 200
)

var errUpstreamIPDisallowed = errors.New("upstream resolves to disallowed IP address")

type proxyLimiter struct {
	mu           sync.Mutex
	maxGlobal    int
	maxPerUser   int
	activeGlobal int
	activeByUser map[string]int
}

func newProxyLimiter(maxGlobal, maxPerUser int) *proxyLimiter {
	if maxGlobal <= 0 {
		maxGlobal = 4
	}
	if maxPerUser <= 0 {
		maxPerUser = 2
	}
	return &proxyLimiter{
		maxGlobal:    maxGlobal,
		maxPerUser:   maxPerUser,
		activeByUser: make(map[string]int),
	}
}

func (l *proxyLimiter) acquire(userKey string) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.activeGlobal >= l.maxGlobal {
		return nil, false
	}
	if l.activeByUser[userKey] >= l.maxPerUser {
		return nil, false
	}
	l.activeGlobal++
	l.activeByUser[userKey]++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.activeGlobal > 0 {
				l.activeGlobal--
			}
			if cur := l.activeByUser[userKey]; cur <= 1 {
				delete(l.activeByUser, userKey)
			} else {
				l.activeByUser[userKey] = cur - 1
			}
		})
	}, true
}

func (s *Server) proxyEnabled() bool {
	return s.proxyEnabledFlag
}

func (s *Server) newProxyHTTPClient(connectTimeout time.Duration) *http.Client {
	dialer := &net.Dialer{
		Timeout:   connectTimeout,
		KeepAlive: 30 * time.Second,
	}
	tr := &http.Transport{
		Proxy:                 nil,
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: connectTimeout,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConns:          32,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := s.lookupProxyIPs(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if !s.isAllowedProxyIP(ip) {
					return nil, errUpstreamIPDisallowed
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr == nil {
				lastErr = errors.New("no upstream IP addresses")
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   0, // No total request timeout for long audio streams.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= proxyMaxRedirects {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("disallowed redirect scheme")
			}
			if req.URL.User != nil {
				return errors.New("userinfo not allowed in redirect URL")
			}
			return nil
		},
	}
}

func (s *Server) isAllowedProxyIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if s.proxyIPAllowed != nil {
		return s.proxyIPAllowed(ip)
	}
	if s.proxyAllowPrivate {
		return ip.IsValid()
	}
	if !ip.IsValid() ||
		ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() ||
		cgnatPrefix.Contains(ip) ||
		thisNetPrefix.Contains(ip) ||
		broadcastPrefix.Contains(ip) {
		return false
	}
	return true
}

func (s *Server) lookupProxyIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{addr.Unmap()}, nil
	}
	var ips []net.IP
	var err error
	if s.proxyLookupIP != nil {
		ips, err = s.proxyLookupIP(ctx, host)
	} else {
		ips, err = net.DefaultResolver.LookupIP(ctx, "ip", host)
	}
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if addr, ok := netip.AddrFromSlice(ip); ok {
			out = append(out, addr.Unmap())
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no IP addresses resolved")
	}
	return out, nil
}

func parseProxyHTTPURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > proxyMaxURLLength {
		return "", errors.New("invalid upstream URL length")
	}
	if !utf8.ValidString(raw) {
		return "", errors.New("invalid UTF-8 in upstream URL")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", errors.New("invalid control/whitespace character in URL")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Hostname() == "" {
		return "", errors.New("upstream URL must be absolute")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("upstream URL scheme must be http or https")
	}
	if u.User != nil {
		return "", errors.New("userinfo is not allowed in upstream URL")
	}
	return u.String(), nil
}

type proxySourceKind int

const (
	proxySourceHTTP proxySourceKind = iota + 1
	proxySourceYouTube
	proxySourceYtSearch
)

func (k proxySourceKind) headerValue() string {
	switch k {
	case proxySourceHTTP:
		return "http"
	case proxySourceYouTube:
		return "youtube"
	case proxySourceYtSearch:
		return "ytsearch"
	default:
		return "unknown"
	}
}

type proxyCandidate struct {
	kind     proxySourceKind
	url      string
	ytTarget string
	lossless bool
	lossy    bool
}

func (c proxyCandidate) key() string {
	switch c.kind {
	case proxySourceHTTP:
		return "http:" + c.url
	case proxySourceYtSearch:
		return "ytsearch:" + c.ytTarget
	default:
		return "youtube:" + c.ytTarget
	}
}

func classifySourceQuality(src map[string]any, rawURL string, trackFormat *string, isYouTube bool) (lossless, lossy bool) {
	if isYouTube {
		return false, true
	}
	q, _ := src["quality"].(string)
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" && trackFormat != nil {
		q = strings.ToLower(strings.TrimSpace(*trackFormat))
	}
	check := func(s string) (bool, bool) {
		switch {
		case strings.Contains(s, "lossless"),
			strings.Contains(s, "flac"),
			strings.Contains(s, "alac"),
			strings.Contains(s, "wav"),
			strings.Contains(s, "aiff"),
			strings.Contains(s, "ape"),
			strings.Contains(s, "dsd"),
			strings.Contains(s, "pcm"):
			return true, false
		case strings.Contains(s, "lossy"),
			strings.Contains(s, "opus"),
			strings.Contains(s, "mp3"),
			strings.Contains(s, "aac"),
			strings.Contains(s, "m4a"),
			strings.Contains(s, "ogg"),
			strings.Contains(s, "vorbis"),
			strings.Contains(s, "wma"),
			strings.Contains(s, "webm"):
			return false, true
		default:
			return false, false
		}
	}
	if l, y := check(q); l || y {
		return l, y
	}
	if u, err := url.Parse(rawURL); err == nil {
		return check(strings.ToLower(u.Path))
	}
	return false, false
}

func buildProxyCandidate(src map[string]any, trackFormat *string) (proxyCandidate, bool) {
	if len(src) == 0 {
		return proxyCandidate{}, false
	}
	typ, _ := src["type"].(string)
	typ = strings.ToLower(strings.TrimSpace(typ))
	switch typ {
	case "http":
		rawURL, _ := src["url"].(string)
		cleanURL, err := parseProxyHTTPURL(rawURL)
		if err != nil {
			return proxyCandidate{}, false
		}
		lossless, lossy := classifySourceQuality(src, cleanURL, trackFormat, false)
		return proxyCandidate{
			kind:     proxySourceHTTP,
			url:      cleanURL,
			lossless: lossless,
			lossy:    lossy,
		}, true
	case "youtube":
		var target string
		if vid, _ := src["video_id"].(string); strings.TrimSpace(vid) != "" {
			vid = strings.TrimSpace(vid)
			if strings.HasPrefix(vid, "-") || strings.ContainsAny(vid, " \t\r\n") {
				return proxyCandidate{}, false
			}
			target = "https://www.youtube.com/watch?v=" + url.QueryEscape(vid)
		} else if rawURL, _ := src["url"].(string); strings.TrimSpace(rawURL) != "" {
			cleanURL, err := parseProxyHTTPURL(rawURL)
			if err != nil || strings.HasPrefix(cleanURL, "-") {
				return proxyCandidate{}, false
			}
			u, err := url.Parse(cleanURL)
			if err != nil {
				return proxyCandidate{}, false
			}
			switch strings.ToLower(u.Hostname()) {
			case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com", "youtu.be":
			default:
				return proxyCandidate{}, false
			}
			target = cleanURL
		} else if q, _ := src["query"].(string); strings.TrimSpace(q) != "" {
			q = sanitizeYtSearchText(q)
			if q == "" {
				return proxyCandidate{}, false
			}
			target = "ytsearch1:" + q
		} else {
			return proxyCandidate{}, false
		}
		return proxyCandidate{
			kind:     proxySourceYouTube,
			ytTarget: target,
			lossless: false,
			lossy:    true,
		}, true
	default:
		return proxyCandidate{}, false
	}
}

func sanitizeYtSearchText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\r' || r == '\n' || r == 0 || unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	cleaned := strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(cleaned) > proxyMaxYtSearchLen {
		runes := []rune(cleaned)
		cleaned = strings.TrimSpace(string(runes[:proxyMaxYtSearchLen]))
	}
	return cleaned
}

func isValidISRC(raw string) bool {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if len(s) != 12 {
		return false
	}
	for i := 0; i < 12; i++ {
		c := s[i]
		switch {
		case i < 2:
			if c < 'A' || c > 'Z' {
				return false
			}
		case i < 5:
			if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
				return false
			}
		default:
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

func buildYtSearchCandidates(tr protocol.Track) []proxyCandidate {
	var out []proxyCandidate
	var title string
	if tr.Title != nil {
		title = sanitizeYtSearchText(*tr.Title)
	}
	var artists []string
	for _, a := range tr.Artists {
		if cleaned := sanitizeYtSearchText(a); cleaned != "" {
			artists = append(artists, cleaned)
		}
	}
	if title != "" {
		var query string
		if len(artists) > 0 {
			query = sanitizeYtSearchText(strings.Join(artists, ", ") + " - " + title)
		} else {
			query = title
		}
		if query != "" {
			out = append(out, proxyCandidate{
				kind:     proxySourceYtSearch,
				ytTarget: "ytsearch1:" + query,
				lossless: false,
				lossy:    true,
			})
		}
	}
	if tr.ISRC != nil {
		isrc := strings.ToUpper(strings.TrimSpace(sanitizeYtSearchText(*tr.ISRC)))
		if isValidISRC(isrc) {
			out = append(out, proxyCandidate{
				kind:     proxySourceYtSearch,
				ytTarget: "ytsearch1:" + isrc,
				lossless: false,
				lossy:    true,
			})
		}
	}
	return out
}

func selectProxyCandidates(tr protocol.Track, quality string, allowYtSearch bool) []proxyCandidate {
	var rawSources []map[string]any
	if tr.Source != nil {
		rawSources = append(rawSources, tr.Source)
	}
	rawSources = append(rawSources, tr.AltSources...)

	candidates := make([]proxyCandidate, 0, len(rawSources))
	seen := make(map[string]struct{}, len(rawSources))
	for i, src := range rawSources {
		var fmtHint *string
		if i == 0 && tr.Source != nil {
			fmtHint = tr.Format
		}
		c, ok := buildProxyCandidate(src, fmtHint)
		if !ok {
			continue
		}
		k := c.key()
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		candidates = append(candidates, c)
	}

	out := make([]proxyCandidate, 0, len(candidates)+2)
	added := make(map[string]struct{}, len(candidates)+2)
	addCandidate := func(c proxyCandidate) {
		k := c.key()
		if _, exists := added[k]; exists {
			return
		}
		added[k] = struct{}{}
		out = append(out, c)
	}

	switch quality {
	case "lossless":
		for _, c := range candidates {
			if c.lossless {
				addCandidate(c)
			}
		}
		return out
	case "lossy":
		for _, c := range candidates {
			if c.lossy && c.kind == proxySourceHTTP {
				addCandidate(c)
			}
		}
		for _, c := range candidates {
			if !c.lossless && c.kind == proxySourceHTTP {
				addCandidate(c)
			}
		}
		for _, c := range candidates {
			if c.kind == proxySourceYouTube {
				addCandidate(c)
			}
		}
		if allowYtSearch {
			for _, c := range buildYtSearchCandidates(tr) {
				addCandidate(c)
			}
		}
		return out
	default: // "best"
		for _, c := range candidates {
			if c.lossless && c.kind == proxySourceHTTP {
				addCandidate(c)
			}
		}
		for _, c := range candidates {
			if c.kind == proxySourceHTTP {
				addCandidate(c)
			}
		}
		for _, c := range candidates {
			if c.kind == proxySourceYouTube {
				addCandidate(c)
			}
		}
		if allowYtSearch {
			for _, c := range buildYtSearchCandidates(tr) {
				addCandidate(c)
			}
		}
		return out
	}
}

func selectProxySource(tr protocol.Track, quality string) (proxyCandidate, bool) {
	candidates := selectProxyCandidates(tr, quality, false)
	if len(candidates) == 0 {
		return proxyCandidate{}, false
	}
	return candidates[0], true
}

func (s *Server) resolveYouTubeStreamURL(ctx context.Context, target string) (string, int, string, string) {
	timeout := s.proxyConnectTimeout
	if timeout < 30*time.Second {
		timeout = 30 * time.Second
	}
	resolveCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(
		resolveCtx,
		s.proxyYtdlpBin,
		"--no-playlist",
		"--no-warnings",
		"-f", "bestaudio/best",
		"-g",
		"--", target,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return "", http.StatusServiceUnavailable, "ytdlp_unavailable", "yt-dlp binary is not available"
		}
		s.logger.Warn("proxy_ytdlp_failed", "error", err, "stderr", strings.TrimSpace(stderr.String()))
		return "", http.StatusBadGateway, "ytdlp_failed", "failed to resolve youtube stream url"
	}

	sc := bufio.NewScanner(&stdout)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		cleanURL, err := parseProxyHTTPURL(line)
		if err != nil {
			s.logger.Warn("proxy_ytdlp_invalid_url", "error", err)
			return "", http.StatusBadGateway, "ytdlp_failed", "yt-dlp returned invalid stream url"
		}
		return cleanURL, 0, "", ""
	}
	return "", http.StatusBadGateway, "ytdlp_failed", "yt-dlp returned empty stream url"
}

func waitRetryBackoff(ctx context.Context, attempt int) bool {
	delay := 300 * time.Millisecond
	for i := 0; i < attempt; i++ {
		delay *= 3
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type streamAttemptOutcome int

const (
	streamOutcomeWritten streamAttemptOutcome = iota + 1
	streamOutcomeCanceled
	streamOutcomeInvalidateAndNextCandidate
	streamOutcomeNextCandidate
	streamOutcomeRetryable
)

type streamAttemptResult struct {
	outcome streamAttemptOutcome
	status  int
	code    string
	msg     string
}

func (s *Server) handleProxyDownload(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticateWithLimiter(w, r, info, s.proxyRateLimiter, "proxy")
	if !ok {
		return
	}
	if !s.proxyEnabled() {
		writeError(w, http.StatusServiceUnavailable, "proxy_download_disabled", "proxy download is disabled")
		return
	}

	q := r.URL.Query()
	trackID := strings.TrimSpace(q.Get("track_id"))
	if trackID == "" {
		writeError(w, http.StatusBadRequest, "invalid_query", "missing track_id")
		return
	}
	quality := strings.ToLower(strings.TrimSpace(q.Get("quality")))
	if quality == "" {
		quality = "best"
	}
	if quality != "best" && quality != "lossless" && quality != "lossy" {
		writeError(w, http.StatusBadRequest, "invalid_query", "quality must be best, lossless, or lossy")
		return
	}

	_, tracks, err := s.loadSnapshot()
	if err != nil {
		s.logger.Error("proxy_snapshot_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to load snapshot")
		return
	}
	var tr *protocol.Track
	for i := range tracks {
		if !tracks[i].Deleted && tracks[i].ID == trackID {
			tr = &tracks[i]
			break
		}
	}
	if tr == nil {
		writeError(w, http.StatusNotFound, "track_not_found", "track not found")
		return
	}

	candidates := selectProxyCandidates(*tr, quality, s.proxyYtSearchEnabled)
	if len(candidates) == 0 {
		writeError(w, http.StatusNotFound, "source_not_found", "no suitable downloadable source for track")
		return
	}

	userKey := info.userID
	if userKey == "" {
		userKey = "device:" + deviceID
	}
	release, acquired := s.proxyLim.acquire(userKey)
	if !acquired {
		w.Header().Set("Retry-After", proxyRetryAfterSeconds)
		writeError(w, http.StatusTooManyRequests, "too_many_streams", "concurrent stream limit exceeded")
		return
	}
	defer release()

	// Disable write deadline immediately after acquiring a stream slot so slow
	// yt-dlp resolution and long audio transfers are never killed prematurely.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	cacheKey := trackID + "|" + quality
	var lastStatus int
	var lastCode, lastMsg string
	failedCandidateKey := ""

	maxAttempts := s.proxyUpstreamRetries
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	// 1. Try sticky cached route first.
	if cached, hit := s.proxyCache.get(cacheKey, s.currentTime()); hit {
		validSticky := false
		for i, c := range candidates {
			if c.key() == cached.candidateKey {
				cached.candidateIdx = i
				validSticky = true
				break
			}
		}
		if validSticky {
			stickyIsHTTP := cached.sourceHeader == proxySourceHTTP.headerValue()
			res := s.tryStreamWithRetries(w, r, cacheKey, trackID, cached.sourceHeader, cached.candidateKey, cached.candidateIdx, cached.streamURL, cached.syntheticETag, maxAttempts, true)
			switch res.outcome {
			case streamOutcomeWritten, streamOutcomeCanceled:
				return
			default:
				s.proxyCache.delete(cacheKey)
				if stickyIsHTTP {
					failedCandidateKey = cached.candidateKey
				}
				lastStatus, lastCode, lastMsg = res.status, res.code, res.msg
			}
		} else {
			s.proxyCache.delete(cacheKey)
		}
	}

	// 2. Walk candidates in priority order.
	for idx, candidate := range candidates {
		ck := candidate.key()
		if failedCandidateKey != "" && ck == failedCandidateKey {
			continue
		}
		sourceHeader := candidate.kind.headerValue()
		streamURL := candidate.url
		if candidate.kind == proxySourceYouTube || candidate.kind == proxySourceYtSearch {
			var status int
			var code, msg string
			streamURL, status, code, msg = s.resolveYouTubeStreamURL(r.Context(), candidate.ytTarget)
			if status != 0 {
				if r.Context().Err() != nil {
					return
				}
				lastStatus, lastCode, lastMsg = status, code, msg
				continue
			}
		}

		res := s.tryStreamWithRetries(w, r, cacheKey, trackID, sourceHeader, ck, idx, streamURL, "", maxAttempts, false)
		switch res.outcome {
		case streamOutcomeWritten, streamOutcomeCanceled:
			return
		default:
			lastStatus, lastCode, lastMsg = res.status, res.code, res.msg
		}
	}

	if lastStatus == 0 {
		lastStatus = http.StatusBadGateway
		lastCode = "upstream_error"
		lastMsg = "all proxy sources failed"
	}
	writeError(w, lastStatus, lastCode, lastMsg)
}

func (s *Server) tryStreamWithRetries(
	w http.ResponseWriter,
	r *http.Request,
	cacheKey, trackID, sourceHeader, candidateKey string,
	candidateIdx int,
	streamURL, knownSyntheticETag string,
	maxAttempts int,
	fromCache bool,
) streamAttemptResult {
	var last streamAttemptResult
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if !waitRetryBackoff(r.Context(), attempt-1) {
				return streamAttemptResult{outcome: streamOutcomeCanceled}
			}
		}
		res := s.streamUpstreamHTTPOnce(w, r, cacheKey, trackID, sourceHeader, candidateKey, candidateIdx, streamURL, knownSyntheticETag, true)
		last = res
		switch res.outcome {
		case streamOutcomeWritten, streamOutcomeCanceled:
			return res
		case streamOutcomeInvalidateAndNextCandidate:
			if fromCache {
				s.proxyCache.delete(cacheKey)
			}
			return res
		case streamOutcomeNextCandidate:
			return res
		case streamOutcomeRetryable:
			// continue retry loop
		}
	}
	return last
}

func (s *Server) streamUpstreamHTTPOnce(
	w http.ResponseWriter,
	r *http.Request,
	cacheKey, trackID, sourceHeader, candidateKey string,
	candidateIdx int,
	upstreamURL, knownSyntheticETag string,
	allowIfRangeFallback bool,
) streamAttemptResult {
	method := r.Method
	if method != http.MethodHead {
		method = http.MethodGet
	}
	upReq, err := http.NewRequestWithContext(r.Context(), method, upstreamURL, nil)
	if err != nil {
		return streamAttemptResult{
			outcome: streamOutcomeNextCandidate,
			status:  http.StatusBadGateway,
			code:    "upstream_error",
			msg:     "invalid upstream request",
		}
	}
	clientRange := r.Header.Get("Range")
	if clientRange != "" && allowIfRangeFallback {
		upReq.Header.Set("Range", clientRange)
	}
	clientIfRange := strings.TrimSpace(r.Header.Get("If-Range"))
	syntheticIfRange := isSyntheticETag(clientIfRange)
	if clientIfRange != "" && !syntheticIfRange && allowIfRangeFallback {
		upReq.Header.Set("If-Range", clientIfRange)
	}

	upResp, err := s.proxyClient.Do(upReq)
	if err != nil {
		if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
			return streamAttemptResult{outcome: streamOutcomeCanceled}
		}
		if errors.Is(err, errUpstreamIPDisallowed) {
			s.logger.Warn("proxy_ssrf_blocked", "error", err)
			return streamAttemptResult{
				outcome: streamOutcomeInvalidateAndNextCandidate,
				status:  http.StatusBadGateway,
				code:    "upstream_blocked",
				msg:     "upstream address is not allowed",
			}
		}
		s.logger.Warn("proxy_upstream_error", "error", err)
		return streamAttemptResult{
			outcome: streamOutcomeRetryable,
			status:  http.StatusBadGateway,
			code:    "upstream_error",
			msg:     fmt.Sprintf("upstream request failed: %v", err),
		}
	}

	switch upResp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		nativeETag := strings.TrimSpace(upResp.Header.Get("ETag"))
		totalBytes := parseTotalBytesFromHeaders(upResp.StatusCode, upResp.Header)
		etag := nativeETag
		syntheticETag := ""
		if etag == "" && totalBytes > 0 {
			syntheticETag = makeSyntheticETag(trackID, sourceHeader, candidateKey, totalBytes)
			etag = syntheticETag
		} else if knownSyntheticETag != "" && nativeETag == "" {
			syntheticETag = knownSyntheticETag
			etag = knownSyntheticETag
		}

		// Local If-Range verification for synthetic ETag: if mismatched on 206,
		// re-request upstream without Range and serve 200 OK.
		if allowIfRangeFallback && syntheticIfRange && upResp.StatusCode == http.StatusPartialContent && clientRange != "" {
			expected := etag
			if expected == "" {
				expected = knownSyntheticETag
			}
			if expected == "" || normalizeETagForCompare(clientIfRange) != normalizeETagForCompare(expected) {
				_ = upResp.Body.Close()
				return s.streamUpstreamHTTPOnce(w, r, cacheKey, trackID, sourceHeader, candidateKey, candidateIdx, upstreamURL, knownSyntheticETag, false)
			}
		}

		defer upResp.Body.Close()

		// Persist working route in sticky cache.
		s.proxyCache.put(cacheKey, resolvedProxyStream{
			streamURL:     upstreamURL,
			sourceHeader:  sourceHeader,
			candidateKey:  candidateKey,
			candidateIdx:  candidateIdx,
			syntheticETag: syntheticETag,
		}, s.currentTime())

		ct := upResp.Header.Get("Content-Type")
		if ct == "" {
			ct = "application/octet-stream"
		}
		w.Header().Set("Content-Type", ct)
		if cl := upResp.Header.Get("Content-Length"); cl != "" {
			w.Header().Set("Content-Length", cl)
		}
		if ar := upResp.Header.Get("Accept-Ranges"); ar != "" {
			w.Header().Set("Accept-Ranges", ar)
		} else {
			w.Header().Set("Accept-Ranges", "bytes")
		}
		if upResp.StatusCode == http.StatusPartialContent {
			if cr := upResp.Header.Get("Content-Range"); cr != "" {
				w.Header().Set("Content-Range", cr)
			}
		}
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.Header().Set("X-Ponify-Proxy-Source", sourceHeader)
		w.Header().Set("X-Ponify-Source-Index", strconv.Itoa(candidateIdx))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(upResp.StatusCode)

		if r.Method != http.MethodHead {
			buf := make([]byte, proxyStreamBufSize)
			if _, err := io.CopyBuffer(w, upResp.Body, buf); err != nil {
				s.logger.Debug("proxy_stream_copy_ended", "error", err)
			}
		}
		return streamAttemptResult{outcome: streamOutcomeWritten}

	case http.StatusRequestedRangeNotSatisfiable:
		defer upResp.Body.Close()
		if cr := upResp.Header.Get("Content-Range"); cr != "" {
			w.Header().Set("Content-Range", cr)
		}
		w.Header().Set("X-Ponify-Proxy-Source", sourceHeader)
		w.Header().Set("X-Ponify-Source-Index", strconv.Itoa(candidateIdx))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return streamAttemptResult{outcome: streamOutcomeWritten}

	case http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		_ = upResp.Body.Close()
		return streamAttemptResult{
			outcome: streamOutcomeInvalidateAndNextCandidate,
			status:  http.StatusBadGateway,
			code:    "upstream_error",
			msg:     fmt.Sprintf("upstream returned status %d", upResp.StatusCode),
		}

	default:
		statusCode := upResp.StatusCode
		_ = upResp.Body.Close()
		outcome := streamOutcomeNextCandidate
		if statusCode == http.StatusTooManyRequests || statusCode >= 500 {
			outcome = streamOutcomeRetryable
		}
		return streamAttemptResult{
			outcome: outcome,
			status:  http.StatusBadGateway,
			code:    "upstream_error",
			msg:     fmt.Sprintf("upstream returned status %d", statusCode),
		}
	}
}

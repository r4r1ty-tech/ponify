// Package api implements the ponify-syncd HTTP API.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/r4r1ty-tech/ponify/server/internal/connect"
	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

const (
	MaxBatchOps       = 500
	MaxBodyBytes      = 1 << 20 // 1 MiB
	maxBodyDrainBytes = 4 * MaxBodyBytes
	bodyDrainTimeout  = time.Second
)

// Server serves the manifest API.
type Server struct {
	store   *store.Store
	logger  *slog.Logger
	version string

	trustedProxies []netip.Prefix
	ipLimiter      *rateLimiter
	deviceLimiter  *rateLimiter

	cacheMu     sync.Mutex
	cacheValid  bool
	cacheSeq    int64
	cacheTracks []protocol.Track

	// now is injectable in tests; defaults to time.Now.
	now func() time.Time
	// touchMu guards lastTouch to throttle last_seen_at writes to ~1/minute/device.
	touchMu   sync.Mutex
	lastTouch map[string]time.Time
	// touchFn is injectable in tests; defaults to store.TouchDevice.
	touchFn func(deviceID, now string) error

	authSecret      string
	tgBotToken      string
	tgBotUsername   string
	tgWebhookSecret string
	allowedTgIDs    map[int64]bool
	tgAPIBaseURL    string
	httpClient      *http.Client

	hub             *connect.Hub
	sseHeartbeat    time.Duration
	ntfyPublicURL   string
	ntfyInternalURL string
	ntfyToken       string
	pushIPAllowed   func(ip netip.Addr) bool
	pushLookupIP    func(ctx context.Context, host string) ([]net.IP, error)

	proxyEnabledFlag     bool
	proxyYtSearchEnabled bool
	proxyYtdlpBin        string
	proxyConnectTimeout  time.Duration
	proxyUpstreamRetries int
	proxyAllowPrivate    bool
	proxyIPAllowed       func(ip netip.Addr) bool
	proxyLookupIP        func(ctx context.Context, host string) ([]net.IP, error)
	proxyLim             *proxyLimiter
	proxyCache           *proxyResolveCache
	proxyRateLimiter     *rateLimiter
	proxyClient          *http.Client
}

func (s *Server) touchDevice(deviceID, now string) error {
	if s.touchFn != nil {
		return s.touchFn(deviceID, now)
	}
	return s.store.TouchDevice(deviceID, now)
}

func (s *Server) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Server) cacheState() (bool, int64) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	return s.cacheValid, s.cacheSeq
}

// New creates an API server handler with the given rate-limit/proxy options.
func New(st *store.Store, logger *slog.Logger, version string, opts Options) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	allowed := map[int64]bool{}
	for _, id := range opts.AllowedTgIDs {
		allowed[id] = true
	}
	tgBase := strings.TrimRight(opts.TgAPIBaseURL, "/")
	if tgBase == "" {
		tgBase = "https://api.telegram.org"
	}
	heartbeat := opts.SSEHeartbeat
	if heartbeat <= 0 {
		heartbeat = defaultSSEHeartbeat
	}
	ytdlpBin := strings.TrimSpace(opts.ProxyYtdlpBin)
	if ytdlpBin == "" {
		ytdlpBin = "yt-dlp"
	}
	proxyTimeout := opts.ProxyConnectTimeout
	if proxyTimeout <= 0 {
		proxyTimeout = 15 * time.Second
	}
	proxyRetries := opts.ProxyUpstreamRetries
	if proxyRetries <= 0 {
		proxyRetries = 2
	} else if proxyRetries > 5 {
		proxyRetries = 5
	}
	allowPrivateEnv := strings.TrimSpace(os.Getenv("PONIFY_PROXY_ALLOW_PRIVATE_UPSTREAM"))
	allowPrivate := opts.ProxyAllowPrivateUpstream || allowPrivateEnv == "1" || strings.EqualFold(allowPrivateEnv, "true")
	srv := &Server{
		store:                st,
		logger:               logger,
		version:              version,
		trustedProxies:       opts.TrustedProxies,
		ipLimiter:            newRateLimiter(opts.UnauthPerMin, opts.UnauthBurst),
		deviceLimiter:        newRateLimiter(opts.DevicePerMin, opts.DeviceBurst),
		authSecret:           opts.AuthSecret,
		tgBotToken:           opts.TgBotToken,
		tgBotUsername:        strings.TrimPrefix(opts.TgBotUsername, "@"),
		tgWebhookSecret:      opts.TgWebhookSecret,
		allowedTgIDs:         allowed,
		tgAPIBaseURL:         tgBase,
		httpClient:           &http.Client{Timeout: 10 * time.Second},
		hub:                  connect.NewHub(),
		sseHeartbeat:         heartbeat,
		ntfyPublicURL:        strings.TrimRight(opts.NtfyPublicURL, "/"),
		ntfyInternalURL:      strings.TrimRight(opts.NtfyInternalURL, "/"),
		ntfyToken:            opts.NtfyToken,
		pushIPAllowed:        opts.PushIPAllowed,
		pushLookupIP:         opts.PushLookupIP,
		proxyEnabledFlag:     !opts.ProxyDisabled,
		proxyYtSearchEnabled: !opts.ProxyYtSearchDisabled,
		proxyYtdlpBin:        ytdlpBin,
		proxyConnectTimeout:  proxyTimeout,
		proxyUpstreamRetries: proxyRetries,
		proxyAllowPrivate:    allowPrivate,
		proxyIPAllowed:       opts.ProxyIPAllowed,
		proxyLookupIP:        opts.ProxyLookupIP,
		proxyLim:             newProxyLimiter(opts.ProxyMaxGlobal, opts.ProxyMaxPerUser),
		proxyCache:           newProxyResolveCache(proxyResolveCacheMaxEntries, opts.ProxyResolveCacheTTL),
		proxyRateLimiter:     newRateLimiter(opts.ProxyPerMin, opts.ProxyBurst),
	}
	srv.proxyClient = srv.newProxyHTTPClient(proxyTimeout)
	return srv
}

type infoKey struct{}

type reqInfo struct {
	deviceID string
	userID   string
	clientIP string
}

type respWriter struct {
	http.ResponseWriter
	status int
	bytes  int
	wrote  bool
}

func (w *respWriter) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.status = code
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *respWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the underlying ResponseWriter
// (read/write deadlines, flushing, hijacking).
func (w *respWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rw := &respWriter{ResponseWriter: w, status: http.StatusOK}
	info := &reqInfo{clientIP: s.clientIP(r)}
	r = r.WithContext(context.WithValue(r.Context(), infoKey{}, info))
	defer func() {
		if rec := recover(); rec != nil {
			s.logger.Error("http_panic", "panic", fmt.Sprint(rec), "stack", string(debug.Stack()))
			if !rw.wrote {
				writeError(rw, http.StatusInternalServerError, "internal_error", "internal error")
			}
		}
		s.logger.Info("http_request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"duration_ms", float64(time.Since(start).Microseconds())/1000.0,
			"device_id", info.deviceID,
			"client_ip", info.clientIP,
			"req_bytes", r.ContentLength,
			"resp_bytes", rw.bytes,
		)
	}()
	s.route(rw, r, info)
}

func (s *Server) route(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch r.URL.Path {
	case "/healthz":
		if !s.allowIP(w, info) {
			return
		}
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		s.handleHealth(w, r)
	case "/v1/time":
		if !s.allowIP(w, info) {
			return
		}
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		s.handleTime(w, r)
	case "/v1/ops":
		switch r.Method {
		case http.MethodPost:
			s.handlePostOps(w, r, info)
		case http.MethodGet:
			s.handleGetOps(w, r, info)
		default:
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", "GET, POST")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		}
	case "/v1/snapshot":
		if r.Method != http.MethodGet {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleSnapshot(w, r, info)
	case "/v1/tracks":
		if r.Method != http.MethodGet {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleSnapshot(w, r, info)
	case "/v1/auth/telegram/start":
		if !s.allowIP(w, info) {
			return
		}
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		s.handleTelegramStart(w, r, info)
	case "/v1/auth/telegram/webhook":
		if !s.allowIP(w, info) {
			return
		}
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		s.handleTelegramWebhook(w, r, info)
	case "/v1/auth/pair/start":
		if !s.allowIP(w, info) {
			return
		}
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		s.handlePairStart(w, r, info)
	case "/v1/auth/pair/approve":
		if r.Method != http.MethodPost {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handlePairApprove(w, r, info)
	case "/v1/auth/poll":
		if !s.allowIP(w, info) {
			return
		}
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		s.handleAuthPoll(w, r, info)
	case "/v1/auth/devices":
		if r.Method != http.MethodGet {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleListAuthDevices(w, r, info)
	case "/v1/connect/stream":
		if r.Method != http.MethodGet {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleConnectStream(w, r, info)
	case "/v1/connect/devices":
		if r.Method != http.MethodGet {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleConnectDevices(w, r, info)
	case "/v1/connect/state":
		if r.Method != http.MethodPost {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleConnectState(w, r, info)
	case "/v1/connect/command":
		if r.Method != http.MethodPost {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleConnectCommand(w, r, info)
	case "/v1/connect/transfer":
		if r.Method != http.MethodPost {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleConnectTransfer(w, r, info)
	case "/v1/connect/event":
		if r.Method != http.MethodPost {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleConnectEvent(w, r, info)
	case "/v1/connect/pending":
		if r.Method != http.MethodGet {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleConnectPending(w, r, info)
	case "/v1/connect/push":
		switch r.Method {
		case http.MethodPut:
			s.handleConnectPushPut(w, r, info)
		case http.MethodDelete:
			s.handleConnectPushDelete(w, r, info)
		default:
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", "PUT, DELETE")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		}
	case "/v1/stats/events":
		switch r.Method {
		case http.MethodPost:
			s.handleStatsEventsPost(w, r, info)
		case http.MethodDelete:
			s.handleStatsEventsDelete(w, r, info)
		default:
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", "POST, DELETE")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		}
	case "/v1/stats/summary":
		if r.Method != http.MethodGet {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleStatsSummary(w, r, info)
	case "/v1/proxy/download":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !s.allowIP(w, info) {
				return
			}
			w.Header().Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleProxyDownload(w, r, info)
	default:
		if strings.HasPrefix(r.URL.Path, "/v1/auth/devices/") && strings.HasSuffix(r.URL.Path, "/revoke") {
			devID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/auth/devices/"), "/revoke")
			if devID != "" && !strings.Contains(devID, "/") {
				if r.Method != http.MethodPost {
					if !s.allowIP(w, info) {
						return
					}
					w.Header().Set("Allow", http.MethodPost)
					writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
					return
				}
				s.handleRevokeAuthDevice(w, r, info, devID)
				return
			}
		}
		if !s.allowIP(w, info) {
			return
		}
		writeError(w, http.StatusNotFound, "not_found", "not found")
	}
}

func requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	w.Header().Set("Allow", method)
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"internal_error","message":"encode failed"}}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

type errorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	var env errorEnvelope
	env.Error.Code = code
	env.Error.Message = message
	writeJSON(w, status, env)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	seq, err := s.store.MaxSeq()
	if err != nil {
		s.logger.Error("health_db_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "database error")
		return
	}
	features := append([]string(nil), protocol.ProtocolFeatures...)
	features = append(features, "auth", "connect", "stats")
	if s.telegramEnabled() {
		features = append(features, "auth_telegram")
	}
	features = append(features, "auth_pair")
	if s.proxyEnabled() {
		features = append(features, "proxy_download")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"version":  s.version,
		"max_seq":  seq,
		"protocol": protocol.ProtocolVersion,
		"features": features,
	})
}

func (s *Server) handleTime(w http.ResponseWriter, r *http.Request) {
	now := s.currentTime().UTC().Truncate(time.Millisecond)
	writeJSON(w, http.StatusOK, map[string]any{
		"time":    protocol.FormatTS(now),
		"unix_ms": now.UnixMilli(),
	})
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request, info *reqInfo) (string, bool) {
	return s.authenticateWithLimiter(w, r, info, s.deviceLimiter, "device")
}

func (s *Server) authenticateWithLimiter(w http.ResponseWriter, r *http.Request, info *reqInfo, limiter *rateLimiter, scope string) (string, bool) {
	deny := func(status int, code, msg string) (string, bool) {
		if !s.allowIP(w, info) {
			return "", false
		}
		writeError(w, status, code, msg)
		return "", false
	}
	h := r.Header.Get("Authorization")
	if h == "" {
		return deny(http.StatusUnauthorized, "unauthorized", "missing Authorization header")
	}
	scheme, token, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t") {
		return deny(http.StatusUnauthorized, "unauthorized", "invalid Authorization header")
	}
	hash := protocol.HashToken(token)
	dev, found, err := s.store.LookupDeviceByTokenHash(hash)
	if err != nil {
		if !s.allowIP(w, info) {
			return "", false
		}
		s.logger.Error("auth_lookup_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "auth lookup failed")
		return "", false
	}
	if !found || subtle.ConstantTimeCompare([]byte(dev.TokenSHA256), []byte(hash)) != 1 {
		return deny(http.StatusUnauthorized, "unauthorized", "invalid token")
	}
	if dev.Revoked {
		info.deviceID = dev.DeviceID
		return deny(http.StatusForbidden, "token_revoked", "device token revoked")
	}
	info.deviceID = dev.DeviceID
	info.userID = dev.UserID
	if limiter != nil {
		d := limiter.allow(dev.DeviceID, s.currentTime())
		if !d.allowed {
			s.writeRateLimited(w, info, scope, d)
			return "", false
		}
	}
	now := s.currentTime().UTC()
	s.touchMu.Lock()
	if s.lastTouch == nil {
		s.lastTouch = map[string]time.Time{}
	}
	last, seen := s.lastTouch[dev.DeviceID]
	if !seen || now.Sub(last) >= time.Minute || now.Before(last) {
		if err := s.touchDevice(dev.DeviceID, protocol.FormatTS(now)); err != nil {
			delete(s.lastTouch, dev.DeviceID)
			s.touchMu.Unlock()
			s.logger.Warn("device_touch_error", "error", err, "device_id", dev.DeviceID)
		} else {
			s.lastTouch[dev.DeviceID] = now
			s.touchMu.Unlock()
		}
	} else {
		s.touchMu.Unlock()
	}
	return dev.DeviceID, true
}

type postBatch struct {
	Ops []json.RawMessage `json:"ops"`
}

// drainOversizeBody reads a bounded part of an oversize request body so that
// net/http can deliver the 413 response before closing the connection. For
// known Content-Length it reads exactly that many bytes; for chunked bodies it
// reads up to limit+1 bytes. Reads are bounded by bodyDrainTimeout so a client
// that declares a large body and stalls cannot pin the handler. It returns true
// when the body was fully drained.
func drainOversizeBody(w http.ResponseWriter, r *http.Request, limit int64) bool {
	rc := http.NewResponseController(w)
	if err := rc.SetReadDeadline(time.Now().Add(bodyDrainTimeout)); err != nil {
		// ResponseRecorder/unsupported writers have no deadline; the body
		// read is still bounded by limit below.
	}
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	if r.ContentLength >= 0 {
		if r.ContentLength > limit {
			return false
		}
		_, err := io.CopyN(io.Discard, r.Body, r.ContentLength)
		return err == nil
	}
	if limit < 0 {
		return false
	}
	n, err := io.Copy(io.Discard, io.LimitReader(r.Body, limit+1))
	if err != nil {
		return false
	}
	return n <= limit
}

func (s *Server) handlePostOps(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	deviceID, ok := s.authenticate(w, r, info)
	if !ok {
		return
	}
	if r.ContentLength > MaxBodyBytes {
		if r.ContentLength <= maxBodyDrainBytes {
			if !drainOversizeBody(w, r, maxBodyDrainBytes) {
				w.Header().Set("Connection", "close")
			}
		} else {
			w.Header().Set("Connection", "close")
		}
		writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 1 MiB")
		return
	}
	maxReader := http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	body, err := io.ReadAll(maxReader)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			if !drainOversizeBody(w, r, maxBodyDrainBytes-MaxBodyBytes) {
				w.Header().Set("Connection", "close")
			}
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "request body exceeds 1 MiB")
			return
		}
		writeError(w, http.StatusBadRequest, "bad_request", "failed to read request body")
		return
	}
	var batch postBatch
	if err := protocol.DecodeStrict(body, &batch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if len(batch.Ops) == 0 {
		writeError(w, http.StatusBadRequest, "empty_batch", "ops must be a non-empty array")
		return
	}
	if len(batch.Ops) > MaxBatchOps {
		writeError(w, http.StatusBadRequest, "too_many_ops", "batch exceeds 500 operations")
		return
	}
	nowTime := s.currentTime().UTC()
	now := protocol.FormatTS(nowTime)
	inserts := make([]protocol.OpInsert, 0, len(batch.Ops))
	for i, raw := range batch.Ops {
		wop, ps, canon, err := protocol.ParseWireOp(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_op", fmt.Sprintf("ops[%d]: %s", i, err.Error()))
			return
		}
		if err := protocol.CheckTSNotFuture(wop.TS, nowTime); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_op", fmt.Sprintf("ops[%d]: %s", i, err.Error()))
			return
		}
		if ps.DeletedAt != nil {
			if err := protocol.CheckTSNotFuture(*ps.DeletedAt, nowTime); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_op", fmt.Sprintf("ops[%d]: deleted_at: %s", i, err.Error()))
				return
			}
		}
		if wop.DeviceID != nil && *wop.DeviceID != deviceID {
			writeError(w, http.StatusForbidden, "device_mismatch", "device_id does not match token")
			return
		}
		inserts = append(inserts, protocol.OpInsert{
			OpID:     wop.OpID,
			DeviceID: deviceID,
			TrackID:  wop.TrackID,
			TS:       wop.TS,
			Payload:  canon,
		})
	}
	accepted, duplicates, maxSeq, err := s.store.InsertOps(inserts, now)
	if err != nil {
		s.logger.Error("ops_insert_error", "error", err, "device_id", deviceID)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to store operations")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accepted":   accepted,
		"duplicates": duplicates,
		"max_seq":    maxSeq,
	})
}

func parseQueryInt(r *http.Request, name string, def int64) (int64, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, errors.New("invalid " + name)
	}
	return n, nil
}

func (s *Server) handleGetOps(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if _, ok := s.authenticate(w, r, info); !ok {
		return
	}
	since, err := parseQueryInt(r, "since", 0)
	if err != nil || since < 0 {
		writeError(w, http.StatusBadRequest, "invalid_query", "since must be a non-negative integer")
		return
	}
	limit, err := parseQueryInt(r, "limit", 500)
	if err != nil || limit < 1 || limit > 500 {
		writeError(w, http.StatusBadRequest, "invalid_query", "limit must be between 1 and 500")
		return
	}
	ops, hasMore, nextSeq, err := s.store.ListOpsSince(since, int(limit))
	if err != nil {
		s.logger.Error("ops_query_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to list operations")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ops":      ops,
		"next_seq": nextSeq,
		"has_more": hasMore,
	})
}

func parseIncludeDeleted(r *http.Request) (bool, error) {
	v := r.URL.Query().Get("include_deleted")
	switch v {
	case "", "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	default:
		return false, errors.New("invalid include_deleted")
	}
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request, info *reqInfo) {
	if _, ok := s.authenticate(w, r, info); !ok {
		return
	}
	includeDeleted, err := parseIncludeDeleted(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_query", "include_deleted must be 0 or 1")
		return
	}
	seq, tracks, err := s.loadSnapshot()
	if err != nil {
		s.logger.Error("snapshot_error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to load snapshot")
		return
	}
	if !includeDeleted {
		active := make([]protocol.Track, 0, len(tracks))
		for _, t := range tracks {
			if !t.Deleted {
				active = append(active, t)
			}
		}
		tracks = active
	}
	writeJSON(w, http.StatusOK, protocol.Snapshot{Seq: seq, Tracks: tracks})
}

// loadSnapshot returns the materialized snapshot, caching it in memory by max seq.
func (s *Server) loadSnapshot() (int64, []protocol.Track, error) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	maxSeq, err := s.store.MaxSeq()
	if err != nil {
		return 0, nil, err
	}
	if s.cacheValid && s.cacheSeq == maxSeq {
		return s.cacheSeq, s.cacheTracks, nil
	}
	ops, seq, err := s.store.AllOpsWithSeq()
	if err != nil {
		return 0, nil, err
	}
	snap, err := protocol.Reduce(ops)
	if err != nil {
		return 0, nil, err
	}
	s.cacheValid = true
	s.cacheSeq = seq
	s.cacheTracks = snap.Tracks
	return seq, snap.Tracks, nil
}

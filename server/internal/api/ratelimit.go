package api

import (
	"context"
	"math"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	rateLimitMaxEntries  = 10000
	rateLimitIdleTTL     = 10 * time.Minute
	rateLimitCleanupTick = time.Minute
)

// Options configures API rate limiting, trusted reverse proxies, auth, and Connect.
type Options struct {
	UnauthPerMin    int
	DevicePerMin    int
	UnauthBurst     int
	DeviceBurst     int
	TrustedProxies  []netip.Prefix
	AuthSecret      string
	TgBotToken      string
	TgBotUsername   string
	TgWebhookSecret string
	AllowedTgIDs    []int64
	TgAPIBaseURL    string
	NtfyPublicURL   string
	NtfyInternalURL string
	NtfyToken       string
	// Injectable hooks for tests (nil = production defaults).
	PushIPAllowed func(ip netip.Addr) bool
	PushLookupIP  func(ctx context.Context, host string) ([]net.IP, error)
	SSEHeartbeat  time.Duration

	ProxyDisabled             bool
	ProxyYtSearchDisabled     bool
	ProxyYtdlpBin             string
	ProxyMaxGlobal            int
	ProxyMaxPerUser           int
	ProxyConnectTimeout       time.Duration
	ProxyResolveCacheTTL      time.Duration
	ProxyUpstreamRetries      int
	ProxyPerMin               int
	ProxyBurst                int
	ProxyAllowPrivateUpstream bool
	ProxyIPAllowed            func(ip netip.Addr) bool
	ProxyLookupIP             func(ctx context.Context, host string) ([]net.IP, error)
}

// DefaultOptions returns production defaults: 60/min (burst 20) per IP for
// unauthenticated traffic and 300/min (burst 60) per device for authenticated
// traffic; loopback is trusted for X-Forwarded-For (local Caddy).
func DefaultOptions() Options {
	prefixes, _ := ParseTrustedProxies("127.0.0.1/32,::1/128")
	return Options{
		UnauthPerMin:         60,
		DevicePerMin:         300,
		UnauthBurst:          20,
		DeviceBurst:          60,
		TrustedProxies:       prefixes,
		ProxyYtdlpBin:        "yt-dlp",
		ProxyMaxGlobal:       16,
		ProxyMaxPerUser:      4,
		ProxyConnectTimeout:  15 * time.Second,
		ProxyResolveCacheTTL: 10 * time.Minute,
		ProxyUpstreamRetries: 2,
		ProxyPerMin:          1200,
		ProxyBurst:           120,
	}
}

// ParseTrustedProxies parses a comma-separated list of IPs / CIDRs.
func ParseTrustedProxies(spec string) ([]netip.Prefix, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	var out []netip.Prefix
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			p, err := netip.ParsePrefix(part)
			if err != nil {
				return nil, err
			}
			if p.Addr().Is4In6() && p.Bits() >= 96 {
				p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
			}
			out = append(out, p.Masked())
			continue
		}
		ip, err := netip.ParseAddr(part)
		if err != nil {
			return nil, err
		}
		ip = ip.Unmap()
		if ip.Is4() {
			out = append(out, netip.PrefixFrom(ip, 32))
		} else {
			out = append(out, netip.PrefixFrom(ip, 128))
		}
	}
	return out, nil
}

func trustedIP(ip netip.Addr, prefixes []netip.Prefix) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func parseIPToken(s string) netip.Addr {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Addr{}
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	s = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
	if i := strings.LastIndexByte(s, '%'); i >= 0 {
		s = s[:i]
	}
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}
	}
	return ip.Unmap()
}

// clientIP resolves the client address. X-Forwarded-For is only consulted when
// the direct peer (RemoteAddr) is a trusted proxy; the chain is walked from the
// right, skipping trusted proxies, so a client-supplied spoofed prefix cannot
// override the hop appended by our proxy.
func (s *Server) clientIP(r *http.Request) string {
	remote := parseIPToken(r.RemoteAddr)
	if remote.IsValid() && trustedIP(remote, s.trustedProxies) {
		var hops []string
		for _, v := range r.Header.Values("X-Forwarded-For") {
			hops = append(hops, strings.Split(v, ",")...)
		}
		for i := len(hops) - 1; i >= 0; i-- {
			ip := parseIPToken(hops[i])
			if !ip.IsValid() {
				continue
			}
			if trustedIP(ip, s.trustedProxies) {
				continue
			}
			return ip.String()
		}
	}
	if remote.IsValid() {
		return remote.String()
	}
	return "unknown"
}

type limitDecision struct {
	allowed    bool
	retryAfter int // seconds
	limit      int // requests per minute
	remaining  int
}

type bucket struct {
	tokens  float64
	last    time.Time
	touched time.Time
}

type rateLimiter struct {
	perMin  int
	rate    float64 // tokens per second
	burst   float64
	maxSize int
	idleTTL time.Duration

	mu          sync.Mutex
	buckets     map[string]*bucket
	lastCleanup time.Time
}

func newRateLimiter(perMin, burst int) *rateLimiter {
	if perMin <= 0 {
		return nil
	}
	if burst <= 0 {
		burst = 1
	}
	return &rateLimiter{
		perMin:      perMin,
		rate:        float64(perMin) / 60.0,
		burst:       float64(burst),
		maxSize:     rateLimitMaxEntries,
		idleTTL:     rateLimitIdleTTL,
		buckets:     map[string]*bucket{},
		lastCleanup: time.Time{},
	}
}

// allow consumes one token for key. Safe for concurrent use; nil limiter allows all.
func (l *rateLimiter) allow(key string, now time.Time) limitDecision {
	if l == nil {
		return limitDecision{allowed: true}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lastCleanup.IsZero() {
		l.lastCleanup = now
	}
	if now.Sub(l.lastCleanup) >= rateLimitCleanupTick {
		l.cleanupLocked(now)
		l.lastCleanup = now
	}
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxSize {
			l.evictLocked(now)
		}
		b = &bucket{tokens: l.burst, last: now, touched: now}
		l.buckets[key] = b
	} else {
		if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
			b.tokens = math.Min(l.burst, b.tokens+elapsed*l.rate)
			b.last = now
		}
		b.touched = now
	}
	if b.tokens >= 1 {
		b.tokens--
		return limitDecision{
			allowed:   true,
			limit:     l.perMin,
			remaining: int(math.Floor(b.tokens)),
		}
	}
	deficit := 1 - b.tokens
	secs := int(math.Ceil(deficit / l.rate))
	if secs < 1 {
		secs = 1
	}
	return limitDecision{allowed: false, retryAfter: secs, limit: l.perMin, remaining: 0}
}

func (l *rateLimiter) cleanupLocked(now time.Time) {
	for k, b := range l.buckets {
		if now.Sub(b.touched) > l.idleTTL {
			delete(l.buckets, k)
		}
	}
}

func (l *rateLimiter) evictLocked(now time.Time) {
	l.cleanupLocked(now)
	if len(l.buckets) < l.maxSize {
		return
	}
	// Hard cap under memory pressure: evict the least-recently-used buckets
	// (oldest touched; key as deterministic tie-break), ~10% per call amortized.
	remove := len(l.buckets) / 10
	if remove < 1 {
		remove = 1
	}
	type entry struct {
		key     string
		touched time.Time
	}
	entries := make([]entry, 0, len(l.buckets))
	for k, b := range l.buckets {
		entries = append(entries, entry{key: k, touched: b.touched})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].touched.Equal(entries[j].touched) {
			return entries[i].key < entries[j].key
		}
		return entries[i].touched.Before(entries[j].touched)
	})
	if remove > len(entries) {
		remove = len(entries)
	}
	for i := 0; i < remove; i++ {
		delete(l.buckets, entries[i].key)
	}
}

func (s *Server) writeRateLimited(w http.ResponseWriter, info *reqInfo, scope string, d limitDecision) {
	s.logger.Warn("rate_limited",
		"scope", scope,
		"client_ip", info.clientIP,
		"device_id", info.deviceID,
		"retry_after_s", d.retryAfter,
	)
	w.Header().Set("Retry-After", strconv.Itoa(d.retryAfter))
	if d.limit > 0 {
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(d.limit))
	}
	w.Header().Set("X-RateLimit-Remaining", "0")
	writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, retry later")
}

func (s *Server) allowIP(w http.ResponseWriter, info *reqInfo) bool {
	if s.ipLimiter == nil {
		return true
	}
	d := s.ipLimiter.allow(info.clientIP, s.currentTime())
	if d.allowed {
		return true
	}
	s.writeRateLimited(w, info, "ip", d)
	return false
}

func (s *Server) allowDevice(w http.ResponseWriter, info *reqInfo, deviceID string) bool {
	if s.deviceLimiter == nil {
		return true
	}
	d := s.deviceLimiter.allow(deviceID, s.currentTime())
	if d.allowed {
		return true
	}
	s.writeRateLimited(w, info, "device", d)
	return false
}

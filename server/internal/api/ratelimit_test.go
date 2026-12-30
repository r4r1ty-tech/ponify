package api

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/r4r1ty-tech/ponify/server/internal/protocol"
	"github.com/r4r1ty-tech/ponify/server/internal/store"
)

func newRateEnv(t *testing.T, opts Options) *testEnv {
	t.Helper()
	fixedNow := time.Date(2026, 12, 29, 12, 0, 30, 0, time.UTC)
	return newRateEnvWithClock(t, opts, func() time.Time { return fixedNow })
}

// newRateEnvWithClock sets the clock before httptest.Server starts, so tests
// never mutate api.now concurrently with serving goroutines.
func newRateEnvWithClock(t *testing.T, opts Options, clock func() time.Time) *testEnv {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "manifest.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	buf := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	token := "test-token-laptop-0123456789"
	if err := st.UpsertDeviceToken("laptop", protocol.HashToken(token), "2026-12-29T12:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertDeviceToken("phone", protocol.HashToken("test-token-phone-0123456789"), "2026-12-29T12:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	api := New(st, logger, "test-version", opts)
	api.now = clock
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return &testEnv{t: t, st: st, api: api, srv: srv, logBuf: buf, token: token}
}

func doDirect(e *testEnv, method, path, remote, xff, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remote
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	e.api.ServeHTTP(rr, req)
	return rr
}

func TestRateLimitUnauthIP429(t *testing.T) {
	e := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 2, DevicePerMin: 300, DeviceBurst: 5})
	for i := 0; i < 2; i++ {
		resp, _ := e.request("GET", "/v1/snapshot", "", nil)
		if resp.StatusCode != 401 {
			t.Fatalf("request %d: expected 401, got %d", i, resp.StatusCode)
		}
	}
	resp, body := e.request("GET", "/v1/snapshot", "", nil)
	if resp.StatusCode != 429 || errorCode(t, body) != "rate_limited" {
		t.Fatalf("expected 429 rate_limited, got %d %s", resp.StatusCode, body)
	}
	ra, err := strconv.Atoi(resp.Header.Get("Retry-After"))
	if err != nil || ra < 1 {
		t.Fatalf("bad Retry-After %q: %v", resp.Header.Get("Retry-After"), err)
	}
	if resp.Header.Get("X-RateLimit-Remaining") != "0" {
		t.Fatalf("X-RateLimit-Remaining = %q", resp.Header.Get("X-RateLimit-Remaining"))
	}
	logs := e.logBuf.String()
	if !strings.Contains(logs, `"msg":"rate_limited"`) || !strings.Contains(logs, `"scope":"ip"`) {
		t.Fatalf("missing rate_limited log: %s", logs)
	}
	if strings.Contains(logs, "test-token") || strings.Contains(logs, "Bearer") {
		t.Fatalf("token leaked to logs: %s", logs)
	}
}

func TestRateLimitHealthPerIP(t *testing.T) {
	e := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 1, DevicePerMin: 0})
	resp, _ := e.request("GET", "/healthz", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("first healthz = %d", resp.StatusCode)
	}
	resp, body := e.request("GET", "/healthz", "", nil)
	if resp.StatusCode != 429 || errorCode(t, body) != "rate_limited" {
		t.Fatalf("expected healthz 429, got %d %s", resp.StatusCode, body)
	}
	if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err != nil || ra < 1 {
		t.Fatalf("bad Retry-After %q", resp.Header.Get("Retry-After"))
	}
}

func TestRateLimitPerDeviceAndRecovery(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 29, 12, 0, 30, 0, time.UTC).UnixMilli())
	clockFn := func() time.Time { return time.UnixMilli(clock.Load()).UTC() }
	e := newRateEnvWithClock(t, Options{UnauthPerMin: 60, UnauthBurst: 5, DevicePerMin: 60, DeviceBurst: 2}, clockFn)

	for i := 0; i < 2; i++ {
		resp, _ := e.request("GET", "/v1/snapshot", e.token, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("laptop request %d = %d", i, resp.StatusCode)
		}
	}
	resp, body := e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 429 || errorCode(t, body) != "rate_limited" {
		t.Fatalf("expected device 429, got %d %s", resp.StatusCode, body)
	}
	// Another device has its own bucket.
	resp, _ = e.request("GET", "/v1/snapshot", "test-token-phone-0123456789", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("phone should not be limited by laptop bucket: %d", resp.StatusCode)
	}
	// After one second at 60/min one token is refilled.
	clock.Add(1000)
	resp, _ = e.request("GET", "/v1/snapshot", e.token, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("laptop should recover after window: %d", resp.StatusCode)
	}
}

func TestRateLimitMethodNotAllowedUsesIPBucket(t *testing.T) {
	cases := []struct{ method, path string }{
		{http.MethodPost, "/v1/snapshot"},
		{http.MethodPut, "/v1/snapshot"},
		{http.MethodPost, "/v1/tracks"},
		{http.MethodPut, "/v1/ops"},
		{http.MethodPost, "/healthz"},
		{http.MethodPost, "/v1/time"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			e := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 1, DevicePerMin: 300, DeviceBurst: 5})
			rr := doDirect(e, tc.method, tc.path, "203.0.113.20:4000", "", "")
			if rr.Code != http.StatusMethodNotAllowed {
				t.Fatalf("first request = %d, want 405 (%s)", rr.Code, rr.Body.String())
			}
			rr = doDirect(e, tc.method, tc.path, "203.0.113.20:4000", "", "")
			if rr.Code != http.StatusTooManyRequests || errorCode(t, rr.Body.Bytes()) != "rate_limited" {
				t.Fatalf("second request = %d, want 429 rate_limited (%s)", rr.Code, rr.Body.String())
			}
			// GET /v1/snapshot with a valid token uses the device bucket, not the exhausted IP bucket.
			rr = doDirect(e, http.MethodGet, "/v1/snapshot", "203.0.113.20:4000", "", e.token)
			if rr.Code != http.StatusOK {
				t.Fatalf("GET snapshot after IP burst = %d, want 200 (%s)", rr.Code, rr.Body.String())
			}
		})
	}
}

func TestRateLimitPriorityOverAuthErrors(t *testing.T) {
	// 429 beats 403 token_revoked.
	e := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 1, DevicePerMin: 300, DeviceBurst: 5})
	if _, err := e.st.RevokeDevice("laptop"); err != nil {
		t.Fatal(err)
	}
	if rr := doDirect(e, http.MethodGet, "/v1/snapshot", "203.0.113.30:4000", "", e.token); rr.Code != http.StatusForbidden {
		t.Fatalf("first revoked request = %d, want 403", rr.Code)
	}
	rr := doDirect(e, http.MethodGet, "/v1/snapshot", "203.0.113.30:4000", "", e.token)
	if rr.Code != http.StatusTooManyRequests || errorCode(t, rr.Body.Bytes()) != "rate_limited" {
		t.Fatalf("second revoked request = %d, want 429 (%s)", rr.Code, rr.Body.String())
	}

	// Wrong token: 401 then 429.
	e2 := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 1, DevicePerMin: 300, DeviceBurst: 5})
	if rr := doDirect(e2, http.MethodGet, "/v1/snapshot", "203.0.113.31:4000", "", "wrong-token"); rr.Code != http.StatusUnauthorized {
		t.Fatalf("first wrong token = %d, want 401", rr.Code)
	}
	rr = doDirect(e2, http.MethodGet, "/v1/snapshot", "203.0.113.31:4000", "", "wrong-token")
	if rr.Code != http.StatusTooManyRequests || errorCode(t, rr.Body.Bytes()) != "rate_limited" {
		t.Fatalf("second wrong token = %d, want 429 (%s)", rr.Code, rr.Body.String())
	}
}

func TestRateLimitLookupErrorUsesIPBucket(t *testing.T) {
	e := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 1, DevicePerMin: 300, DeviceBurst: 5})
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	if rr := doDirect(e, http.MethodGet, "/v1/snapshot", "203.0.113.32:4000", "", e.token); rr.Code != http.StatusInternalServerError {
		t.Fatalf("first lookup error = %d, want 500 (%s)", rr.Code, rr.Body.String())
	}
	rr := doDirect(e, http.MethodGet, "/v1/snapshot", "203.0.113.32:4000", "", e.token)
	if rr.Code != http.StatusTooManyRequests || errorCode(t, rr.Body.Bytes()) != "rate_limited" {
		t.Fatalf("second lookup error = %d, want 429 (%s)", rr.Code, rr.Body.String())
	}
}

func TestRateLimitDisabled(t *testing.T) {
	e := newRateEnv(t, Options{UnauthPerMin: 0, DevicePerMin: 0})
	for i := 0; i < 10; i++ {
		resp, body := e.request("GET", "/v1/snapshot", "", nil)
		if resp.StatusCode != 401 {
			t.Fatalf("disabled unauth: got %d %s", resp.StatusCode, body)
		}
	}
	for i := 0; i < 10; i++ {
		resp, body := e.request("GET", "/v1/snapshot", e.token, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("disabled device: got %d %s", resp.StatusCode, body)
		}
	}
}

func TestRateLimitXFFTrustedAndUntrusted(t *testing.T) {
	// Untrusted peer: X-Forwarded-For must be ignored completely.
	e := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 1})
	if rr := doDirect(e, "GET", "/v1/time", "203.0.113.10:5555", "198.51.100.1", ""); rr.Code != 200 {
		t.Fatalf("untrusted first = %d", rr.Code)
	}
	if rr := doDirect(e, "GET", "/v1/time", "203.0.113.10:5555", "198.51.100.2", ""); rr.Code != 429 {
		t.Fatalf("spoofed XFF from untrusted peer must not bypass limit: got %d", rr.Code)
	}

	trusted, err := ParseTrustedProxies("127.0.0.1/32,::1/128")
	if err != nil {
		t.Fatal(err)
	}
	// Trusted loopback proxy: XFF is honored, distinct clients have distinct buckets.
	e2 := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 1, TrustedProxies: trusted})
	if rr := doDirect(e2, "GET", "/v1/time", "127.0.0.1:4000", "198.51.100.7", ""); rr.Code != 200 {
		t.Fatalf("trusted first = %d", rr.Code)
	}
	if rr := doDirect(e2, "GET", "/v1/time", "127.0.0.1:4000", "198.51.100.7", ""); rr.Code != 429 {
		t.Fatalf("trusted same client must be limited: got %d", rr.Code)
	}
	if rr := doDirect(e2, "GET", "/v1/time", "127.0.0.1:4000", "198.51.100.8", ""); rr.Code != 200 {
		t.Fatalf("trusted other client should pass: got %d", rr.Code)
	}
	// Spoofed left hops cannot override the real rightmost hop appended by the proxy.
	e3 := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 1, TrustedProxies: trusted})
	if rr := doDirect(e3, "GET", "/v1/time", "127.0.0.1:4000", "1.2.3.4, 198.51.100.9", ""); rr.Code != 200 {
		t.Fatalf("chain first = %d", rr.Code)
	}
	if rr := doDirect(e3, "GET", "/v1/time", "127.0.0.1:4000", "5.6.7.8, 198.51.100.9", ""); rr.Code != 429 {
		t.Fatalf("spoofed left XFF must not create a new bucket: got %d", rr.Code)
	}
}

func TestClientIP(t *testing.T) {
	trusted, err := ParseTrustedProxies("127.0.0.1/32,::1/128,10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{trustedProxies: trusted}
	cases := []struct {
		name, remote, xff string
		want              string
	}{
		{"trusted single", "127.0.0.1:1234", "198.51.100.7", "198.51.100.7"},
		{"trusted spoof prefix", "127.0.0.1:1234", "1.2.3.4, 198.51.100.7", "198.51.100.7"},
		{"trusted multi-hop", "127.0.0.1:1234", "9.9.9.9, 198.51.100.7, 10.0.0.5", "198.51.100.7"},
		{"trusted ipv6", "[::1]:1234", "2001:db8::1", "2001:db8::1"},
		{"untrusted ignores xff", "203.0.113.10:1111", "198.51.100.7", "203.0.113.10"},
		{"trusted no xff", "127.0.0.1:1234", "", "127.0.0.1"},
		{"trusted garbage xff", "127.0.0.1:1234", "garbage", "127.0.0.1"},
		{"trusted empty hop", "127.0.0.1:1234", "1.2.3.4, , 198.51.100.7", "198.51.100.7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tc.remote
			if tc.xff != "" {
				r.Header.Set("X-Forwarded-For", tc.xff)
			}
			if got := s.clientIP(r); got != tc.want {
				t.Fatalf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}
	// Multiple X-Forwarded-For headers are combined in order.
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Add("X-Forwarded-For", "1.2.3.4")
	r.Header.Add("X-Forwarded-For", "198.51.100.7")
	if got := s.clientIP(r); got != "198.51.100.7" {
		t.Fatalf("multi-header clientIP = %q", got)
	}
	if _, err := ParseTrustedProxies("not-an-ip"); err == nil {
		t.Fatal("expected ParseTrustedProxies error")
	}
	// IPv4-mapped IPv6 CIDR must normalize to the equivalent IPv4 prefix.
	prefixes, err := ParseTrustedProxies("::ffff:10.0.0.0/104")
	if err != nil {
		t.Fatal(err)
	}
	if len(prefixes) != 1 || prefixes[0].String() != "10.0.0.0/8" || !prefixes[0].Contains(netip.MustParseAddr("10.1.2.3")) {
		t.Fatalf("mapped CIDR not unmapped: %+v", prefixes)
	}
	prefixes, err = ParseTrustedProxies("::ffff:10.0.0.0/104,192.0.2.1")
	if err != nil || len(prefixes) != 2 || prefixes[1].String() != "192.0.2.1/32" {
		t.Fatalf("unexpected prefixes: %+v err=%v", prefixes, err)
	}
}

func TestRateLimiterEvictionCleanupAndConcurrency(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	l := newRateLimiter(6000, 50)
	l.maxSize = 5
	// Distinct touch times: oldest keys must be evicted deterministically (LRU).
	for i := 0; i < 30; i++ {
		l.allow(fmt.Sprintf("k%02d", i), now.Add(time.Duration(i)*time.Second))
	}
	l.mu.Lock()
	n := len(l.buckets)
	_, oldExists := l.buckets["k29"]
	l.mu.Unlock()
	if n > 5 {
		t.Fatalf("buckets not evicted: %d > 5", n)
	}
	if !oldExists {
		t.Fatal("newest bucket must be kept by LRU eviction")
	}
	l.mu.Lock()
	_, oldestExists := l.buckets["k00"]
	l.mu.Unlock()
	if oldestExists {
		t.Fatal("oldest bucket must be evicted first")
	}

	l2 := newRateLimiter(60, 1)
	l2.allow("a", now)
	later := now.Add(rateLimitIdleTTL + 2*time.Minute)
	l2.allow("b", later)
	l2.mu.Lock()
	_, stillThere := l2.buckets["a"]
	l2.mu.Unlock()
	if stillThere {
		t.Fatal("idle bucket was not cleaned up")
	}

	l3 := newRateLimiter(6000, 50)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l3.allow("same", now).allowed {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if allowed.Load() != 50 {
		t.Fatalf("concurrent allows = %d, want 50", allowed.Load())
	}
}

func TestRateLimitHTTPConcurrent(t *testing.T) {
	e := newRateEnv(t, Options{UnauthPerMin: 60, UnauthBurst: 5, DevicePerMin: 60, DeviceBurst: 5})
	var okCount, limitedCount atomic.Int32
	var wg sync.WaitGroup
	errCh := make(chan error, 25)
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequest("GET", e.srv.URL+"/v1/snapshot", nil)
			if err != nil {
				errCh <- err
				return
			}
			req.Header.Set("Authorization", "Bearer "+e.token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				errCh <- err
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			switch resp.StatusCode {
			case 200:
				okCount.Add(1)
			case 429:
				limitedCount.Add(1)
			default:
				errCh <- fmt.Errorf("unexpected status %d", resp.StatusCode)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
	if okCount.Load() != 5 || limitedCount.Load() != 20 {
		t.Fatalf("concurrent HTTP: ok=%d limited=%d, want 5/20", okCount.Load(), limitedCount.Load())
	}
}

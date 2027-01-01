package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	proxyResolveCacheMaxEntries = 512
	proxyResolveCacheDefaultTTL = 10 * time.Minute
)

type resolvedProxyStream struct {
	streamURL     string
	sourceHeader  string
	candidateKey  string
	candidateIdx  int
	syntheticETag string
	expiresAt     time.Time
}

type proxyResolveCache struct {
	mu         sync.Mutex
	maxEntries int
	ttl        time.Duration
	entries    map[string]resolvedProxyStream
}

func newProxyResolveCache(maxEntries int, ttl time.Duration) *proxyResolveCache {
	if maxEntries <= 0 {
		maxEntries = proxyResolveCacheMaxEntries
	}
	if ttl <= 0 {
		ttl = proxyResolveCacheDefaultTTL
	}
	return &proxyResolveCache{
		maxEntries: maxEntries,
		ttl:        ttl,
		entries:    make(map[string]resolvedProxyStream),
	}
}

func (c *proxyResolveCache) get(key string, now time.Time) (resolvedProxyStream, bool) {
	if c == nil {
		return resolvedProxyStream{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	val, ok := c.entries[key]
	if !ok {
		return resolvedProxyStream{}, false
	}
	if !val.expiresAt.IsZero() && !now.Before(val.expiresAt) {
		delete(c.entries, key)
		return resolvedProxyStream{}, false
	}
	return val, true
}

func (c *proxyResolveCache) put(key string, val resolvedProxyStream, now time.Time) {
	if c == nil {
		return
	}
	if val.expiresAt.IsZero() {
		val.expiresAt = now.Add(c.ttl)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.maxEntries {
		c.evictLocked(now)
	}
	c.entries[key] = val
}

func (c *proxyResolveCache) delete(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (c *proxyResolveCache) evictLocked(now time.Time) {
	for k, v := range c.entries {
		if !v.expiresAt.IsZero() && !now.Before(v.expiresAt) {
			delete(c.entries, k)
		}
	}
	if len(c.entries) < c.maxEntries {
		return
	}
	var oldestKey string
	var oldestExp time.Time
	first := true
	for k, v := range c.entries {
		if first || v.expiresAt.Before(oldestExp) || (v.expiresAt.Equal(oldestExp) && k < oldestKey) {
			oldestKey = k
			oldestExp = v.expiresAt
			first = false
		}
	}
	if !first {
		delete(c.entries, oldestKey)
	}
}

func makeSyntheticETag(trackID, sourceHeader, candidateKey string, totalBytes int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d", trackID, sourceHeader, candidateKey, totalBytes)))
	return fmt.Sprintf(`"ponify-%s"`, hex.EncodeToString(sum[:8]))
}

func isSyntheticETag(val string) bool {
	v := strings.TrimSpace(val)
	if v == "" {
		return false
	}
	v = strings.TrimPrefix(v, "W/")
	v = strings.TrimPrefix(v, `"`)
	return strings.HasPrefix(v, "ponify-")
}

func normalizeETagForCompare(val string) string {
	v := strings.TrimSpace(val)
	v = strings.TrimPrefix(v, "W/")
	v = strings.Trim(v, `"`)
	return v
}

func parseTotalBytesFromHeaders(status int, h http.Header) int64 {
	if status == http.StatusPartialContent {
		cr := strings.TrimSpace(h.Get("Content-Range"))
		if slash := strings.LastIndexByte(cr, '/'); slash >= 0 && slash+1 < len(cr) {
			totalStr := strings.TrimSpace(cr[slash+1:])
			if totalStr != "" && totalStr != "*" {
				if n, err := strconv.ParseInt(totalStr, 10, 64); err == nil && n > 0 {
					return n
				}
			}
		}
		return 0
	}
	if status == http.StatusOK {
		cl := strings.TrimSpace(h.Get("Content-Length"))
		if cl != "" {
			if n, err := strconv.ParseInt(cl, 10, 64); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

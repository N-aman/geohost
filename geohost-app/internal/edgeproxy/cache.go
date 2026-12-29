package edgeproxy

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

const (
	maxEdgeCacheBytes      = 32 * 1024 * 1024 // 32 MB total
	maxEdgeCacheEntryBytes = 512 * 1024       // 512 KB per asset
	edgeCacheTTL           = 30 * time.Minute
	edgeCacheStaleGrace    = 24 * time.Hour // retained for stale-if-error fallback
)

type cachedAsset struct {
	body         []byte
	contentType  string
	cacheControl string
	etag         string
	expiresAt    time.Time
}

// AssetCache caches immutable GET 200 responses (e.g. /_next/static/*) served
// from dynamic containers so repeat hits bypass gVisor/container syscalls entirely.
type AssetCache struct {
	mu      sync.RWMutex
	entries map[string]cachedAsset
	total   int64
}

func NewAssetCache() *AssetCache {
	return &AssetCache{entries: make(map[string]cachedAsset)}
}

func IsCacheableAsset(path, cacheControl string) bool {
	if strings.HasPrefix(path, "/_next/static/") || strings.HasPrefix(path, "/assets/") {
		return true
	}
	return strings.Contains(strings.ToLower(cacheControl), "immutable")
}

func (c *AssetCache) Get(key string) (cachedAsset, bool) {
	if c == nil {
		return cachedAsset{}, false
	}
	c.mu.RLock()
	item, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return cachedAsset{}, false
	}
	if time.Now().After(item.expiresAt) {
		if time.Now().After(item.expiresAt.Add(edgeCacheStaleGrace)) {
			c.mu.Lock()
			if cur, exists := c.entries[key]; exists && time.Now().After(cur.expiresAt.Add(edgeCacheStaleGrace)) {
				c.total -= int64(len(cur.body))
				delete(c.entries, key)
			}
			c.mu.Unlock()
		}
		return cachedAsset{}, false
	}
	return item, true
}

// GetStale returns an asset even after its fresh TTL expired (up to edgeCacheStaleGrace)
// so edgeproxy can serve stale-if-error responses when an upstream container is degraded.
func (c *AssetCache) GetStale(key string) (cachedAsset, bool) {
	if c == nil {
		return cachedAsset{}, false
	}
	c.mu.RLock()
	item, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok || time.Now().After(item.expiresAt.Add(edgeCacheStaleGrace)) {
		return cachedAsset{}, false
	}
	return item, true
}

func (c *AssetCache) Set(key string, body []byte, contentType, cacheControl, etag string) {
	if c == nil || len(body) == 0 || len(body) > maxEdgeCacheEntryBytes {
		return
	}
	// Avoid caching poisoned HTML fallback responses for JS/CSS assets
	if (strings.HasSuffix(key, ".js") || strings.HasSuffix(key, ".css")) &&
		strings.Contains(strings.ToLower(contentType), "text/html") {
		return
	}
	copied := make([]byte, len(body))
	copy(copied, body)

	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, ok := c.entries[key]; ok {
		c.total -= int64(len(prev.body))
		delete(c.entries, key)
	}
	if c.total+int64(len(copied)) > maxEdgeCacheBytes {
		// Simple full reset on ceiling keeps memory strictly bounded with O(1) cost
		c.entries = make(map[string]cachedAsset)
		c.total = 0
	}
	if etag == "" {
		sum := sha256.Sum256(copied)
		etag = `"` + hex.EncodeToString(sum[:8]) + `"`
	}
	c.entries[key] = cachedAsset{
		body:         copied,
		contentType:  contentType,
		cacheControl: cacheControl,
		etag:         etag,
		expiresAt:    time.Now().Add(edgeCacheTTL),
	}
	c.total += int64(len(copied))
}

// MatchesIfNoneMatch implements RFC 9110 weak ETag comparison for conditional GET 304 responses.
func MatchesIfNoneMatch(ifNoneMatch, etag string) bool {
	ifNoneMatch = strings.TrimSpace(ifNoneMatch)
	etag = strings.TrimSpace(etag)
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	if ifNoneMatch == "*" {
		return true
	}
	norm := func(v string) string {
		v = strings.TrimSpace(v)
		v = strings.TrimPrefix(v, "W/")
		return v
	}
	target := norm(etag)
	for _, part := range strings.Split(ifNoneMatch, ",") {
		if norm(part) == target || strings.TrimSpace(part) == "*" {
			return true
		}
	}
	return false
}

// InvalidateProject drops all cached assets belonging to projectID immediately.
func (c *AssetCache) InvalidateProject(prefix string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.entries {
		if strings.HasPrefix(k, prefix) {
			c.total -= int64(len(v.body))
			delete(c.entries, k)
		}
	}
}

// InvalidateForRollingDeploy drops non-immutable routes for projectID while
// retaining content-addressed /_next/static/* and /assets/* chunks for their TTL
// grace window (Zero-Drop Skew Protection during rolling deploys).
func (c *AssetCache) InvalidateForRollingDeploy(prefix string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.entries {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		pathPart := strings.TrimPrefix(k, prefix)
		if strings.HasPrefix(pathPart, "/_next/static/") || strings.HasPrefix(pathPart, "/assets/") {
			continue // keep hashed build chunks warm across deploy cutovers
		}
		c.total -= int64(len(v.body))
		delete(c.entries, k)
	}
}

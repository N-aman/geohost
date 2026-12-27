package edgeproxy

import (
	"net/http"
	"strings"
	"sync"
)

const defaultMaxInflightPerProject = 64

// Bulkhead enforces bounded per-project in-flight request concurrency so one slow
// or wedged dynamic container cannot exhaust sockets/goroutines for healthy neighbors.
type Bulkhead struct {
	mu       sync.Mutex
	maxPerID int
	inflight map[int64]int
}

func NewBulkhead(maxPerProject int) *Bulkhead {
	if maxPerProject <= 0 {
		maxPerProject = defaultMaxInflightPerProject
	}
	return &Bulkhead{
		maxPerID: maxPerProject,
		inflight: make(map[int64]int),
	}
}

// Acquire reserves a concurrency slot for projectID. The caller must invoke release()
// exactly once when allowed == true.
func (b *Bulkhead) Acquire(projectID int64) (allowed bool, release func()) {
	if b == nil || projectID <= 0 {
		return true, func() {}
	}
	b.mu.Lock()
	cur := b.inflight[projectID]
	if cur >= b.maxPerID {
		b.mu.Unlock()
		return false, nil
	}
	b.inflight[projectID] = cur + 1
	b.mu.Unlock()

	var once sync.Once
	return true, func() {
		once.Do(func() {
			b.mu.Lock()
			if b.inflight[projectID] <= 1 {
				delete(b.inflight, projectID)
			} else {
				b.inflight[projectID]--
			}
			b.mu.Unlock()
		})
	}
}

// Inflight returns current active request count for projectID.
func (b *Bulkhead) Inflight(projectID int64) int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.inflight[projectID]
}

// ApplyEdgeCacheHints adds CDN-Cache-Control directives for immutable hashed assets
// so Anycast CDNs (Cloudflare PoPs) offload origin bandwidth & CPU globally.
func ApplyEdgeCacheHints(path string, respHdr http.Header) {
	if respHdr == nil || respHdr.Get("CDN-Cache-Control") != "" {
		return
	}
	if strings.Contains(strings.ToLower(respHdr.Get("Cache-Control")), "no-store") ||
		strings.Contains(strings.ToLower(respHdr.Get("Cache-Control")), "private") {
		return
	}
	if strings.HasPrefix(path, "/_next/static/") || strings.HasPrefix(path, "/assets/") {
		respHdr.Set("CDN-Cache-Control", "public, max-age=31536000, immutable")
	}
}

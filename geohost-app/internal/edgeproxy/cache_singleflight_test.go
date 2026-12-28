package edgeproxy

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"geohost/internal/breaker"
	"geohost/internal/db"
)

func TestProxySingleflightCoalescingAndStaleIfError(t *testing.T) {
	var hits int32
	var failUpstream int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.LoadInt32(&failUpstream) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		atomic.AddInt32(&hits, 1)
		time.Sleep(40 * time.Millisecond)
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "public, max-age=60, immutable")
		_, _ = w.Write([]byte("window.APP=1;"))
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	port, _ := strconv.Atoi(u.Port())

	d, err := db.Open(filepath.Join(t.TempDir(), "sf.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pid, _ := d.CreatePendingProject("sf-edge-app", nil, 100, "")
	_, _ = d.Conn().Exec(`UPDATE projects SET status='approved', project_type='dynamic', runtime_status='running', runtime_port=? WHERE id=?`, port, pid)

	p := New(d, nil, breaker.NewManager(), nil, "geohost.site")
	defer p.CloseIdleConnections()

	var wg sync.WaitGroup
	codes := make([]int, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "http://sf-edge-app.geohost.site/_next/static/chunk.js", nil)
			req.Host = "sf-edge-app.geohost.site"
			req.Header.Set("X-Project-Id", fmt.Sprintf("%d", pid))
			rr := httptest.NewRecorder()
			p.ServeHTTP(rr, req)
			codes[idx] = rr.Code
		}(i)
	}
	wg.Wait()
	for i, c := range codes {
		if c != http.StatusOK {
			t.Fatalf("req %d expected 200, got %d", i, c)
		}
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("expected singleflight to coalesce 5 concurrent misses into 1 upstream call, got %d", got)
	}

	// Expire cache entry and fail upstream -> must serve STALE-IF-ERROR!
	key := fmt.Sprintf("%d:/_next/static/chunk.js", pid)
	p.Assets.mu.Lock()
	item := p.Assets.entries[key]
	item.expiresAt = time.Now().Add(-time.Minute)
	p.Assets.entries[key] = item
	p.Assets.mu.Unlock()
	atomic.StoreInt32(&failUpstream, 1)

	rrStale := httptest.NewRecorder()
	reqStale := httptest.NewRequest(http.MethodGet, "http://sf-edge-app.geohost.site/_next/static/chunk.js", nil)
	reqStale.Host = "sf-edge-app.geohost.site"
	reqStale.Header.Set("X-Project-Id", fmt.Sprintf("%d", pid))
	p.ServeHTTP(rrStale, reqStale)
	if rrStale.Code != http.StatusOK || rrStale.Header().Get("X-GeoHost-Edge-Cache") != "STALE-IF-ERROR" {
		t.Fatalf("expected STALE-IF-ERROR 200, got %d hdr=%q", rrStale.Code, rrStale.Header().Get("X-GeoHost-Edge-Cache"))
	}
}

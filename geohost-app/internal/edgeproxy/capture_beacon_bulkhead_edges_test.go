package edgeproxy

import (
	"net/http"
	"testing"
	"time"
)

func TestCaptureBeaconBulkheadAndCacheEdges(t *testing.T) {
	// bufferedRespWriter Header()
	bw := &bufferedRespWriter{hdr: make(http.Header)}
	bw.Header().Set("X-Ok", "1")
	if bw.Header().Get("X-Ok") != "1" {
		t.Fatal("expected header preserved")
	}

	// InjectBeaconHTML empty, already-injected, </head>, </body>, raw fallback
	if out, ok := InjectBeaconHTML(nil, "app"); ok || out != nil {
		t.Fatal("expected false on empty html")
	}
	already := []byte(`<script src="https://geohost.site/beacon.js"></script>`)
	if _, ok := InjectBeaconHTML(already, "app"); ok {
		t.Fatal("expected false when already injected")
	}
	if out, ok := InjectBeaconHTML([]byte(`<html><head></head><body>hi</body></html>`), "app"); !ok || len(out) == 0 {
		t.Fatal("expected head injection")
	}
	if out, ok := InjectBeaconHTML([]byte(`<html><body>hi</body></html>`), "app"); !ok || len(out) == 0 {
		t.Fatal("expected body injection")
	}
	if _, ok := InjectBeaconHTML([]byte(`<div>fragment</div>`), "app"); ok {
		t.Fatal("expected false for html fragment without head/body")
	}

	// NewBulkhead(0) uses default cap
	bh := NewBulkhead(0)
	ok, rel := bh.Acquire(1)
	if !ok {
		t.Fatal("expected bulkhead acquire")
	}
	rel()

	// RoutingStore Set(nil) clears entry
	rs := NewRoutingStore()
	rs.Set(1, nil)

	// AssetCache.Get evicts entry strictly past stale grace
	ac := NewAssetCache()
	ac.Set("1:/old.js", []byte("x"), "application/javascript", "", "")
	ac.mu.Lock()
	it := ac.entries["1:/old.js"]
	it.expiresAt = time.Now().Add(-edgeCacheStaleGrace - time.Hour)
	ac.entries["1:/old.js"] = it
	ac.mu.Unlock()
	if _, ok := ac.Get("1:/old.js"); ok {
		t.Fatal("expected evicted past stale grace")
	}

	// redactJSONWalk nested arrays + scalar
	v := []any{map[string]any{"password": "secret", "ok": "val"}, "plain"}
	redactJSONWalk(v)
	if v[0].(map[string]any)["password"] == "secret" {
		t.Fatal("expected password redacted")
	}
}

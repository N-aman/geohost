package edgeproxy

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"geohost/internal/breaker"
	"geohost/internal/db"
	"geohost/internal/deploy"
)

func TestServeCachedAssetHit304AndCustomHeaders(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "hit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pid, _ := d.CreatePendingProject("cache-hit-app", nil, 100, "")
	_, _ = d.Conn().Exec(`UPDATE projects SET status='approved', project_type='dynamic', runtime_status='running', runtime_port=19999 WHERE id=?`, pid)

	p := New(d, nil, breaker.NewManager(), nil, "geohost.site")
	defer p.CloseIdleConnections()
	p.Routing.Set(pid, &deploy.GeoHostConfig{
		Headers: []deploy.HeaderRule{{Path: "/*", Headers: map[string]string{"X-Custom-Edge": "yes"}}},
	})
	p.Assets.Set(fmt.Sprintf("%d:/_next/static/style.css", pid), []byte("body{}"), "text/css", "public, immutable", `"etag1"`)

	// Fresh HIT
	req := httptest.NewRequest(http.MethodGet, "http://cache-hit-app.geohost.site/_next/static/style.css", nil)
	req.Host = "cache-hit-app.geohost.site"
	rr := httptest.NewRecorder()
	p.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || rr.Header().Get("X-GeoHost-Edge-Cache") != "HIT" || rr.Header().Get("X-Custom-Edge") != "yes" {
		t.Fatalf("expected HIT 200 with custom header, got %d %v", rr.Code, rr.Header())
	}

	// Conditional HIT-304
	req304 := httptest.NewRequest(http.MethodGet, "http://cache-hit-app.geohost.site/_next/static/style.css", nil)
	req304.Host = "cache-hit-app.geohost.site"
	req304.Header.Set("If-None-Match", `"etag1"`)
	rr304 := httptest.NewRecorder()
	p.ServeHTTP(rr304, req304)
	if rr304.Code != http.StatusNotModified || rr304.Header().Get("X-GeoHost-Edge-Cache") != "HIT-304" {
		t.Fatalf("expected HIT-304, got %d %v", rr304.Code, rr304.Header())
	}
}

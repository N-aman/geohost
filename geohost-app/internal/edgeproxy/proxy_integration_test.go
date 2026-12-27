package edgeproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"geohost/internal/breaker"
	"geohost/internal/db"
	"geohost/internal/deploy"
	"geohost/internal/runtime"
)

func TestProxyServeHTTPEndToEnd(t *testing.T) {
	// Mock dynamic upstream app
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_next/static/css/main.css" {
			w.Header().Set("Content-Type", "text/css")
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			_, _ = w.Write([]byte("body{color:black}"))
			return
		}
		if r.URL.Path == "/private" {
			w.Header().Set("Content-Type", "text/css")
			w.Header().Set("Cache-Control", "private, no-store")
			_, _ = w.Write([]byte("secret"))
			return
		}
		w.Header().Set("X-Powered-By", "Express")
		w.Header().Set("Server", "upstream-secret")
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<h1>live</h1>"))
	}))
	defer upstream.Close()
	upURL, _ := url.Parse(upstream.URL)
	upPort, _ := strconv.Atoi(upURL.Port())

	dataDir := t.TempDir()
	d, err := db.Open(filepath.Join(dataDir, "edge.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer d.Close()

	uRes, _ := d.Conn().Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('e@example.com', 'x', 0)`)
	uid, _ := uRes.LastInsertId()
	pRes, _ := d.Conn().Exec(
		`INSERT INTO projects (owner_id, subdomain, status, project_type, runtime_port, runtime_status, is_public) VALUES (?, 'dynapp', 'approved', 'dynamic', ?, 'running', 1)`,
		uid, upPort,
	)
	pid, _ := pRes.LastInsertId()

	brk := breaker.NewManager()
	tunnels := runtime.NewTunnelHub()
	p := New(d, nil, brk, tunnels, "geohost.site")
	p.DataDir = dataDir
	defer p.CloseIdleConnections()

	// Configure geohost.toml redirect + custom header
	cfg, _ := deploy.ParseGeoHostTOML("[[redirects]]\nfrom = \"/go\"\nto = \"https://example.com\"\nstatus = 301\n\n[[headers]]\npath = \"/*\"\nX-Edge-Custom = \"yes\"\n")
	p.Routing.Set(pid, cfg)

	// 1. Dynamic HTML request strips X-Powered-By/Server & applies custom header + security headers
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "dynapp.geohost.site"
	req.Header.Set("X-Project-Id", strconv.FormatInt(pid, 10))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<h1>live</h1>") {
		t.Fatalf("unexpected dynamic response: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Powered-By") != "" || rec.Header().Get("Server") != "" {
		t.Fatalf("expected leaking headers stripped")
	}
	if rec.Header().Get("X-Edge-Custom") != "yes" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("expected custom + security headers applied: %+v", rec.Header())
	}

	// 2. Redirect rule short-circuits at edge
	rReq := httptest.NewRequest(http.MethodGet, "/go", nil)
	rReq.Host = "dynapp.geohost.site"
	rReq.Header.Set("X-Project-Id", strconv.FormatInt(pid, 10))
	rRec := httptest.NewRecorder()
	p.ServeHTTP(rRec, rReq)
	if rRec.Code != http.StatusMovedPermanently || rRec.Header().Get("Location") != "https://example.com" {
		t.Fatalf("expected 301 redirect, got %d loc=%q", rRec.Code, rRec.Header().Get("Location"))
	}

	// 3. AssetCache MISS -> HIT -> 304 Not Modified
	a1 := httptest.NewRecorder()
	aReq1 := httptest.NewRequest(http.MethodGet, "/_next/static/css/main.css", nil)
	aReq1.Host = "dynapp.geohost.site"
	aReq1.Header.Set("X-Project-Id", strconv.FormatInt(pid, 10))
	p.ServeHTTP(a1, aReq1)
	if a1.Header().Get("X-GeoHost-Edge-Cache") != "MISS" || a1.Header().Get("CDN-Cache-Control") == "" {
		t.Fatalf("expected cache MISS + CDN hint, got %+v", a1.Header())
	}
	a2 := httptest.NewRecorder()
	aReq2 := httptest.NewRequest(http.MethodGet, "/_next/static/css/main.css", nil)
	aReq2.Host = "dynapp.geohost.site"
	aReq2.Header.Set("X-Project-Id", strconv.FormatInt(pid, 10))
	p.ServeHTTP(a2, aReq2)
	if a2.Header().Get("X-GeoHost-Edge-Cache") != "HIT" {
		t.Fatalf("expected cache HIT, got %q", a2.Header().Get("X-GeoHost-Edge-Cache"))
	}
	etag := a2.Header().Get("ETag")
	a3 := httptest.NewRecorder()
	aReq3 := httptest.NewRequest(http.MethodGet, "/_next/static/css/main.css", nil)
	aReq3.Host = "dynapp.geohost.site"
	aReq3.Header.Set("X-Project-Id", strconv.FormatInt(pid, 10))
	aReq3.Header.Set("If-None-Match", etag)
	p.ServeHTTP(a3, aReq3)
	if a3.Code != http.StatusNotModified || a3.Header().Get("X-GeoHost-Edge-Cache") != "HIT-304" {
		t.Fatalf("expected 304 HIT-304, got %d %q", a3.Code, a3.Header().Get("X-GeoHost-Edge-Cache"))
	}

	// 4. Bulkhead saturation returns 503
	p.Bulkhead = NewBulkhead(1)
	ok, rel := p.Bulkhead.Acquire(pid)
	if !ok {
		t.Fatalf("expected slot acquired")
	}
	bRec := httptest.NewRecorder()
	bReq := httptest.NewRequest(http.MethodGet, "/", nil)
	bReq.Header.Set("X-Project-Id", strconv.FormatInt(pid, 10))
	p.ServeHTTP(bRec, bReq)
	rel()
	if bRec.Code != http.StatusServiceUnavailable || bRec.Header().Get("X-GeoHost-Edge-Error") != "concurrency_limit" {
		t.Fatalf("expected bulkhead 503, got %d %q", bRec.Code, bRec.Header().Get("X-GeoHost-Edge-Error"))
	}

	// 5. Static project with X-Accel-Redirect
	relDir := "99/releases/1"
	sDir := filepath.Join(dataDir, "approved", filepath.FromSlash(relDir))
	_ = os.MkdirAll(sDir, 0o755)
	_ = os.WriteFile(filepath.Join(sDir, "index.html"), []byte("ok"), 0o644)
	sRes, _ := d.Conn().Exec(
		`INSERT INTO projects (owner_id, subdomain, status, project_type, storage_path, is_public) VALUES (?, 'statapp', 'approved', 'static', ?, 1)`,
		uid, relDir,
	)
	spid, _ := sRes.LastInsertId()
	sRec := httptest.NewRecorder()
	sReq := httptest.NewRequest(http.MethodGet, "/", nil)
	sReq.Header.Set("X-Project-Id", strconv.FormatInt(spid, 10))
	p.ServeHTTP(sRec, sReq)
	if sRec.Header().Get("X-Accel-Redirect") != "/__internal_static/99/releases/1/index.html" {
		t.Fatalf("unexpected static X-Accel-Redirect: %q", sRec.Header().Get("X-Accel-Redirect"))
	}

	// 6. Circuit breaker trip blocks further traffic
	brk.Seed(pid, 0, true, "RPM cap hit")
	cbRec := httptest.NewRecorder()
	cbReq := httptest.NewRequest(http.MethodGet, "/", nil)
	cbReq.Header.Set("X-Project-Id", strconv.FormatInt(pid, 10))
	p.ServeHTTP(cbRec, cbReq)
	if cbRec.Header().Get("X-GeoHost-Circuit-Breaker") != "active" {
		t.Fatalf("expected circuit breaker active header")
	}

	// 7. HTTP readiness probe (waitPortReady)
	if !waitPortReady(context.Background(), upPort, time.Second) {
		t.Fatalf("expected live HTTP upstream to pass waitPortReady")
	}
	if waitPortReady(context.Background(), 0, 100*time.Millisecond) {
		t.Fatalf("expected port 0 to fail waitPortReady")
	}
}

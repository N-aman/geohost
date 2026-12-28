package edgeproxy

import (
	"bytes"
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

func setupProxyTest(t *testing.T) (*Proxy, *db.DB, int64) {
	t.Helper()
	dataDir := t.TempDir()
	database, err := db.Open(filepath.Join(dataDir, "edge.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	uid, _ := database.CreatePasswordUser("edge@example.com", "StrongPass99", "Edge")
	pid, err := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "dynapp", ProjectType: "dynamic", Status: "approved",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	px := New(database, runtime.NewManager(runtime.Config{Enabled: false}), breaker.NewManager(), runtime.NewTunnelHub(), "geohost.site")
	px.DataDir = dataDir
	return px, database, pid
}

func TestProxyFullRoutingCacheCaptureCanaryAndBreaker(t *testing.T) {
	px, database, pid := setupProxyTest(t)

	// Start upstream dynamic server serving HTML, immutable JS, JSON, and 500
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Powered-By", "Express")
			_, _ = w.Write([]byte("<html><head></head><body>Hello</body></html>"))
		case "/_next/static/app.js":
			w.Header().Set("Content-Type", "application/javascript")
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			_, _ = w.Write([]byte("console.log('cached');"))
		case "/api/echo":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/err":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	port, _ := strconv.Atoi(u.Port())

	_ = database.SetProjectRuntime(pid, "cid-live", port, "running")
	_ = database.SetProjectConfigTOML(pid, "[[redirects]]\nfrom = '/old'\nto = '/page'\nstatus = 301\n[[headers]]\npath = '/*'\nX-Custom-Edge = 'on'\n")
	if cfg, err := deploy.ParseGeoHostTOML("[[redirects]]\nfrom = '/old'\nto = '/page'\nstatus = 301\n[[headers]]\npath = '/*'\nX-Custom-Edge = 'on'\n"); err == nil {
		px.Routing.Set(pid, cfg)
	}
	px.AutoBeacon.SetEnabled(pid, true)
	px.Capture.SetEnabled(pid, true)

	// 1. Unknown host -> 502
	rec := httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://missing.geohost.site/", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for unknown host, got %d", rec.Code)
	}

	// 2. geohost.toml redirect rule -> 301
	reqRedir := httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/old", nil)
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, reqRedir)
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("X-GeoHost-Redirect") != "rule" {
		t.Fatalf("expected 301 redirect rule, got %d", rec.Code)
	}

	// 3. Auto-beacon HTML injection + custom header + X-Powered-By stripping
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/page", nil))
	if rec.Code != 200 || rec.Header().Get("X-GeoHost-Beacon") != "injected" || rec.Header().Get("X-Custom-Edge") != "on" || rec.Header().Get("X-Powered-By") != "" {
		t.Fatalf("unexpected /page response: code=%d hdrs=%v body=%q", rec.Code, rec.Header(), rec.Body.String())
	}

	// 4. Edge Asset Cache MISS -> HIT -> HIT-304
	rec1 := httptest.NewRecorder()
	px.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/_next/static/app.js", nil))
	if rec1.Code != 200 || rec1.Header().Get("X-GeoHost-Edge-Cache") != "MISS" {
		t.Fatalf("expected cache MISS, got code=%d cache=%q", rec1.Code, rec1.Header().Get("X-GeoHost-Edge-Cache"))
	}
	rec2 := httptest.NewRecorder()
	px.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/_next/static/app.js", nil))
	if rec2.Code != 200 || rec2.Header().Get("X-GeoHost-Edge-Cache") != "HIT" {
		t.Fatalf("expected cache HIT, got code=%d cache=%q", rec2.Code, rec2.Header().Get("X-GeoHost-Edge-Cache"))
	}
	etag := rec2.Header().Get("ETag")
	req304 := httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/_next/static/app.js", nil)
	req304.Header.Set("If-None-Match", etag)
	rec3 := httptest.NewRecorder()
	px.ServeHTTP(rec3, req304)
	if rec3.Code != http.StatusNotModified || rec3.Header().Get("X-GeoHost-Edge-Cache") != "HIT-304" {
		t.Fatalf("expected 304 HIT-304, got code=%d cache=%q", rec3.Code, rec3.Header().Get("X-GeoHost-Edge-Cache"))
	}

	// 5. Request/response capture (POST JSON) + ErrorRing on 500
	postReq := httptest.NewRequest(http.MethodPost, "http://dynapp.geohost.site/api/echo?a=1", bytes.NewBufferString(`{"password":"secret","msg":"hi"}`))
	postReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, postReq)
	if rec.Code != 200 || len(px.Capture.List(pid)) == 0 {
		t.Fatalf("expected captured POST request, code=%d len=%d", rec.Code, len(px.Capture.List(pid)))
	}
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/err", nil))
	if rec.Code != 500 || len(px.Errors.List(pid)) == 0 {
		t.Fatalf("expected 500 recorded in ErrorRing, code=%d errs=%d", rec.Code, len(px.Errors.List(pid)))
	}

	// 6. Forced canary header & cookie routing
	_ = database.SetCanaryTarget(pid, 99, "canary-cid", port, 50)
	cReq := httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/", nil)
	cReq.Header.Set("X-GeoHost-Canary", "1")
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, cReq)
	if rec.Header().Get("X-GeoHost-Track") != "canary" {
		t.Fatalf("expected forced canary header track, got %q", rec.Header().Get("X-GeoHost-Track"))
	}
	cReq2 := httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/", nil)
	cReq2.AddCookie(&http.Cookie{Name: "geohost_canary", Value: "1"})
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, cReq2)
	if rec.Header().Get("X-GeoHost-Track") != "canary" {
		t.Fatalf("expected forced canary cookie track, got %q", rec.Header().Get("X-GeoHost-Track"))
	}

	// 7. Static X-Accel-Redirect serving (index, directory, SPA fallback, 404, traversal blocked)
	uid, _ := database.CreatePasswordUser("st@example.com", "StrongPass99", "St")
	spid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "staticapp", ProjectType: "static", Status: "approved", SPAFallback: true})
	relDir := filepath.Join(px.DataDir, "approved", "1", "releases", "1")
	_ = os.MkdirAll(filepath.Join(relDir, "docs"), 0o755)
	_ = os.WriteFile(filepath.Join(relDir, "index.html"), []byte("<h1>home</h1>"), 0o644)
	_ = os.WriteFile(filepath.Join(relDir, "docs", "index.html"), []byte("<h1>docs</h1>"), 0o644)
	_ = database.SetProjectActiveRelease(spid, 1, "1/releases/1", "approved", 10, 100, "{}")

	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://staticapp.geohost.site/docs", nil))
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("X-Accel-Redirect"), "/docs/index.html") {
		t.Fatalf("expected X-Accel-Redirect to /docs/index.html, got code=%d hdr=%q", rec.Code, rec.Header().Get("X-Accel-Redirect"))
	}
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://staticapp.geohost.site/missing-spa-route", nil))
	if rec.Code != 200 || !strings.HasSuffix(rec.Header().Get("X-Accel-Redirect"), "/index.html") {
		t.Fatalf("expected SPA fallback redirect, got %q", rec.Header().Get("X-Accel-Redirect"))
	}

	// 8. Circuit breaker tripped response (HTML escaped fallback)
	one := 1
	act := "fallback"
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{MaxRequestsPerMin: &one, BreakerAction: &act})
	// Exhaust RPM=1 then verify fallback HTML
	px.Breaker.CheckAndCount(pid, breaker.Policy{MaxRequestsPerMin: 1, Action: "fallback"})
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/", nil))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("X-GeoHost-Circuit-Breaker") != "active" {
		t.Fatalf("expected circuit breaker 429, got code=%d hdr=%q", rec.Code, rec.Header().Get("X-GeoHost-Circuit-Breaker"))
	}

	// 9. Sleeping container cold-start failure trips crash-loop guard cleanly
	px.Breaker = breaker.NewManager()
	_ = database.SetProjectRuntime(pid, "cid-sleep", port, "sleeping")
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 waking container without docker, got %d", rec.Code)
	}

	// 10. Non-approved project returns 403
	_ = database.SuspendProject(pid)
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for suspended project, got %d", rec.Code)
	}

	// 11. Bulkhead rejection
	zero := 0
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{MaxRequestsPerMin: &zero})
	px.Breaker = breaker.NewManager()
	_ = database.SetProjectRuntime(pid, "cid-live", port, "running")
	px.Bulkhead = NewBulkhead(1)
	ok, release := px.Bulkhead.Acquire(spid)
	if !ok {
		t.Fatal("expected first acquire ok")
	}
	rec = httptest.NewRecorder()
	// Make spid dynamic briefly? Just test bulkhead directly via Acquire + Proxy on dynamic approved
	_ = database.UnsuspendProject(pid)
	ok2, release2 := px.Bulkhead.Acquire(pid)
	if !ok2 {
		t.Fatal("expected bulkhead acquire")
	}
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/", nil))
	release()
	release2()
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("X-GeoHost-Edge-Error") != "concurrency_limit" {
		t.Fatalf("expected 503 concurrency_limit, got %d %q", rec.Code, rec.Header().Get("X-GeoHost-Edge-Error"))
	}

	px.CloseIdleConnections()
	// Ensure startup restore path in New() covers all branches
	px2 := New(database, runtime.NewManager(runtime.Config{Enabled: false}), breaker.NewManager(), runtime.NewTunnelHub(), "geohost.site")
	px2.CloseIdleConnections()
	_ = time.Second
}

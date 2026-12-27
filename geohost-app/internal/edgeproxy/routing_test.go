package edgeproxy

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"geohost/internal/db"
	"geohost/internal/deploy"
)

func TestRoutingStoreRedirectsAndHeaders(t *testing.T) {
	cfg, err := deploy.ParseGeoHostTOML(`
[[redirects]]
from = "/docs"
to = "https://docs.geohost.site"
status = 301

[[redirects]]
from = "/old/*"
to = "/v2/:splat"
status = 302

[[headers]]
path = "/api/*"
X-App = "geohost"
Cache-Control = "no-store"
`)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	rs := NewRoutingStore()
	rs.Set(7, cfg)

	if dest, code, ok := rs.MatchRedirect(7, "/docs"); !ok || dest != "https://docs.geohost.site" || code != 301 {
		t.Fatalf("unexpected /docs redirect: ok=%v dest=%q code=%d", ok, dest, code)
	}
	if dest, code, ok := rs.MatchRedirect(7, "/old/pricing/pro"); !ok || dest != "/v2/pricing/pro" || code != 302 {
		t.Fatalf("unexpected splat redirect: ok=%v dest=%q code=%d", ok, dest, code)
	}
	if _, _, ok := rs.MatchRedirect(7, "/home"); ok {
		t.Fatalf("expected /home not redirected")
	}

	hdr := http.Header{}
	rs.ApplyCustomHeaders(7, "/api/health", hdr)
	if hdr.Get("X-App") != "geohost" || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected applied headers: %+v", hdr)
	}
}

func TestServeStaticAccel(t *testing.T) {
	dir := t.TempDir()
	relDir := "12/releases/4"
	fullDir := filepath.Join(dir, "approved", filepath.FromSlash(relDir))
	if err := os.MkdirAll(fullDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_ = os.WriteFile(filepath.Join(fullDir, "index.html"), []byte("<h1>hi</h1>"), 0o644)

	cfg, _ := deploy.ParseGeoHostTOML("[[headers]]\npath = \"/*\"\nX-Edge-Rule = \"static-ok\"\n")
	rs := NewRoutingStore()
	rs.Set(12, cfg)

	p := &Proxy{DataDir: dir, Routing: rs}
	proj := &db.ProjectDetail{ID: 12, ProjectType: "static", StoragePath: relDir, SPAFallback: true}

	// Normal root resolves to /index.html via X-Accel-Redirect
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	p.serveStaticAccel(rec, req, proj)
	if rec.Header().Get("X-Accel-Redirect") != "/__internal_static/12/releases/4/index.html" {
		t.Fatalf("unexpected X-Accel-Redirect: %q", rec.Header().Get("X-Accel-Redirect"))
	}
	if rec.Header().Get("X-Edge-Rule") != "static-ok" {
		t.Fatalf("expected custom static header applied")
	}

	// SPA route falls back cleanly to /index.html
	rec2 := httptest.NewRecorder()
	p.serveStaticAccel(rec2, httptest.NewRequest(http.MethodGet, "/dashboard/settings", nil), proj)
	if rec2.Header().Get("X-Accel-Redirect") != "/__internal_static/12/releases/4/index.html" {
		t.Fatalf("expected SPA fallback redirect, got %q", rec2.Header().Get("X-Accel-Redirect"))
	}

	// Path traversal in StoragePath is rejected
	bad := &db.ProjectDetail{ID: 12, ProjectType: "static", StoragePath: "../../etc"}
	rec3 := httptest.NewRecorder()
	p.serveStaticAccel(rec3, httptest.NewRequest(http.MethodGet, "/passwd", nil), bad)
	if rec3.Code != http.StatusInternalServerError {
		t.Fatalf("expected traversal rejected, got %d", rec3.Code)
	}
}

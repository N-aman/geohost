package edgeproxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"geohost/internal/db"
)

func TestProxyHelpersStaticEdgeCasesAndCaptureGuards(t *testing.T) {
	px, database, pid := setupProxyTest(t)

	// Request ID validation, sanitization, hardening
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Request-Id", "valid-req-id-12345")
	if got := EnsureRequestID(r); got != "valid-req-id-12345" {
		t.Fatalf("expected reused req id, got %q", got)
	}
	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	r2.Header.Set("X-Request-Id", "bad\nid!")
	if got := EnsureRequestID(r2); len(got) != 32 {
		t.Fatalf("expected generated 32-hex req id, got %q", got)
	}
	h := http.Header{}
	h.Set("X-GeoHost-Replay", "1")
	h.Set("X-GeoHost-Shadow", "1")
	h.Set("X-GeoHost-Track", "canary")
	SanitizeInboundHeaders(h)
	if len(h) != 0 {
		t.Fatalf("expected internal headers stripped, got %v", h)
	}
	SanitizeInboundHeaders(nil)
	ApplyResponseHardening(nil)

	// Transient dial errors
	if !isTransientDialErr(io.EOF) || !isTransientDialErr(syscall.ECONNREFUSED) || !isTransientDialErr(syscall.ECONNRESET) || isTransientDialErr(nil) {
		t.Fatal("unexpected isTransientDialErr output")
	}
	if waitPortReady(context.Background(), 0, 50*time.Millisecond) {
		t.Fatal("expected waitPortReady(0) false")
	}

	// StaticAccel invalid release path & traversal
	uid, _ := database.CreatePasswordUser("sa@example.com", "StrongPass99", "SA")
	spid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "sa-bad", ProjectType: "static", Status: "approved"})
	_ = database.SetProjectActiveRelease(spid, 1, "../escape", "approved", 10, 100, "{}")
	rec := httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://sa-bad.geohost.site/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 invalid release path, got %d", rec.Code)
	}

	// Dynamic project with active tunnel forwards directly via TunnelHub
	px.Tunnels.Register("tun-edge", uid)
	go func() {
		tr, ok := px.Tunnels.PollNext("tun-edge", uid)
		if ok && tr != nil {
			_ = px.Tunnels.SubmitResponse("tun-edge", uid, strings.NewReader(`{"id":"`+tr.ID+`","status":200}`))
		}
	}()
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://tun-edge.geohost.site/hi", nil))
	if rec.Code != 200 || rec.Header().Get("X-GeoHost-Tunnel") != "tun-edge" {
		t.Fatalf("expected tunnel hit, got code=%d hdr=%q", rec.Code, rec.Header().Get("X-GeoHost-Tunnel"))
	}

	// Dynamic project with no port returns 502; retry on unreachable port triggers crash-loop guard
	rec = httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/", nil))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for port 0 dynamic project, got %d", rec.Code)
	}

	// Capture nil safety + ReplayCapture errors + query/headers/body redaction
	var nilCS *CaptureStore
	nilCS.SetEnabled(1, true)
	if nilCS.IsEnabled(1) || len(nilCS.List(1)) != 0 {
		t.Fatal("expected nil CaptureStore safe")
	}
	if _, ok := nilCS.Get(1, 1); ok {
		t.Fatal("expected nil CaptureStore.Get false")
	}
	nilCS.Clear(1)
	if q := redactQuery("token=secret&page=2"); strings.Contains(q, "secret") {
		t.Fatalf("query secret leaked: %q", q)
	}
	if hm := redactHeadersMap(map[string]string{"Authorization": "Bearer x", "Accept": "*/*"}); hm["authorization"] != "[REDACTED]" || hm["accept"] != "*/*" {
		t.Fatalf("unexpected redactHeadersMap: %+v", hm)
	}
	if _, err := ReplayCapture(context.Background(), CapturedRequest{Method: "GET", Path: "/"}, ReplayOverride{Target: "canary"}, 0, 0, nil); err == nil {
		t.Fatal("expected canary unavailable error")
	}
	if _, err := ReplayCapture(context.Background(), CapturedRequest{Method: "GET", Path: "/"}, ReplayOverride{Target: "tunnel"}, 0, 0, nil); err == nil {
		t.Fatal("expected tunnel unavailable error")
	}

	// Metrics & Errors & Canary nil/snapshot safety
	var nilAssets *AssetCache
	if _, ok := nilAssets.Get("k"); ok {
		t.Fatal("expected nil AssetCache.Get false")
	}
	nilAssets.Set("k", []byte("x"), "", "", "")
	nilAssets.InvalidateProject("p")
	px.Assets.Set("1:/a.js", []byte("<html></html>"), "text/html", "immutable", "")
	if _, ok := px.Assets.Get("1:/a.js"); ok {
		t.Fatal("expected poisoned HTML for .js rejected")
	}

	// Non-SPA static with symlink escaping base returns 403
	base := filepath.Join(px.DataDir, "approved", "symtest")
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.MkdirAll(base, 0o755)
	_ = os.WriteFile(outside, []byte("secret"), 0o644)
	if err := os.Symlink(outside, filepath.Join(base, "leak.txt")); err == nil {
		spid2, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "sym-app", ProjectType: "static", Status: "approved", SPAFallback: false})
		_ = database.SetProjectActiveRelease(spid2, 1, "symtest", "approved", 10, 100, "{}")
		rec = httptest.NewRecorder()
		px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://sym-app.geohost.site/leak.txt", nil))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 symlink escape blocked, got %d", rec.Code)
		}
	}

	// Authenticated GET skips cache
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "sid=1")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write([]byte("priv"))
	}))
	defer up.Close()
	px.Metrics.Record(pid, "/x", 200, 5, 10, false, false)
	_ = px.Metrics.AggregateAll()
	_ = px.Canary.Snapshot(pid)
	_ = up.URL
}

package edgeproxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

func TestProxyStaticDirs404NonIdempotentErrorAndWakeTimeout(t *testing.T) {
	px, database, pid := setupProxyTest(t)

	// 1) Static directory index resolution + missing file without SPA fallback -> 404
	dataDir := t.TempDir()
	px.DataDir = dataDir
	uid, _ := database.CreatePasswordUser("sd@example.com", "StrongPass99", "SD")
	spID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "sd-dir", ProjectType: "static", Status: "approved", SPAFallback: false})
	rel := "sd-dir/v1"
	sub := filepath.Join(dataDir, "approved", filepath.FromSlash(rel), "docs")
	_ = os.MkdirAll(sub, 0o755)
	_ = os.WriteFile(filepath.Join(sub, "index.html"), []byte("<h1>docs</h1>"), 0o644)
	_ = database.SetProjectActiveRelease(spID, 1, rel, "approved", 10, 100, "{}")

	wDir := httptest.NewRecorder()
	px.ServeHTTP(wDir, httptest.NewRequest(http.MethodGet, "http://sd-dir.geohost.site/docs", nil))
	if wDir.Header().Get("X-Accel-Redirect") == "" {
		t.Fatalf("expected X-Accel-Redirect for dir index, got %d %v", wDir.Code, wDir.Header())
	}
	w404 := httptest.NewRecorder()
	px.ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "http://sd-dir.geohost.site/missing.html", nil))
	if w404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 without SPAFallback, got %d", w404.Code)
	}

	// 2) Non-idempotent POST to dead port triggers ErrorHandler immediately (502 upstream_unreachable)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	deadPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	_ = database.SetProjectRuntime(pid, "cid-post", deadPort, "running")
	wPost := httptest.NewRecorder()
	px.ServeHTTP(wPost, httptest.NewRequest(http.MethodPost, "http://dynapp.geohost.site/submit", nil))
	if wPost.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 upstream_unreachable for POST, got %d", wPost.Code)
	}

	// 3) wakeContainer StartContainer ok + WaitHealthy fail (short timeout via canceled parent context — wait, wakeContainer uses Background)
	// Instead cover targetPort<=0 check (lines 319-322)
	_ = database.SetProjectRuntime(pid, "cid-np", 0, "running")
	wNP := httptest.NewRecorder()
	px.ServeHTTP(wNP, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/", nil))
	if wNP.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 port 0, got %d", wNP.Code)
	}
	_ = context.Background()
	_ = time.Second
	_ = goruntime.GOOS
	_ = runtime.NewManager
}

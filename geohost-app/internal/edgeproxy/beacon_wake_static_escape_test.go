package edgeproxy

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

func TestProxyOversizedBeaconWakeErrorsAndStaticEscape(t *testing.T) {
	px, database, pid := setupProxyTest(t)

	// 1) Oversized HTML (> 4MB) skips beacon injection cleanly (lines 441-447)
	bigHTML := "<html><body>" + strings.Repeat("Z", 4*1024*1024+128) + "</body></html>"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(bigHTML))
	}))
	defer up.Close()
	upPort := up.Listener.Addr().(*net.TCPAddr).Port

	px.AutoBeacon.SetEnabled(pid, true)
	_ = database.SetProjectRuntime(pid, "cid-bh", upPort, "running")
	rec := httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("X-GeoHost-Beacon") == "injected" {
		t.Fatalf("expected oversized HTML served without injection, code=%d", rec.Code)
	}

	// 2) wakeContainer unpause error & WaitHealthy fail after StartContainer
	if goruntime.GOOS != "windows" {
		binDir := t.TempDir()
		failUnpause := "#!/bin/sh\nif [ \"$1\" = \"info\" ]; then echo '{\"runsc\":{}}'; exit 0; fi\nif [ \"$1\" = \"unpause\" ]; then exit 1; fi\nexit 0\n"
		_ = os.WriteFile(filepath.Join(binDir, "docker"), []byte(failUnpause), 0o755)
		t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
		px.Runtime = runtime.NewManager(runtime.Config{Enabled: true})
		_ = database.SetProjectRuntime(pid, "cid-uf", upPort, "paused")
		p, _ := database.GetProjectDetail(pid)
		if _, err := px.wakeContainer(httptest.NewRequest(http.MethodGet, "/", nil).Context(), p); err == nil {
			t.Fatal("expected unpause error")
		}
	}

	// 3) Static X-Accel-Redirect symlink escape -> 403
	dataDir := t.TempDir()
	px.DataDir = dataDir
	uid, _ := database.CreatePasswordUser("se@example.com", "StrongPass99", "SE")
	spID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "sa-sym", ProjectType: "static", Status: "approved"})
	rel := "sa-sym/v1"
	appDir := filepath.Join(dataDir, "approved", filepath.FromSlash(rel))
	_ = os.MkdirAll(appDir, 0o755)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("nope"), 0o600)
	_ = os.Symlink(outside, filepath.Join(appDir, "leak.txt"))
	_ = database.SetProjectActiveRelease(spID, 1, rel, "approved", 10, 100, "{}")
	wSym := httptest.NewRecorder()
	px.ServeHTTP(wSym, httptest.NewRequest(http.MethodGet, "http://sa-sym.geohost.site/leak.txt", nil))
	if wSym.Code != http.StatusForbidden {
		t.Fatalf("expected 403 symlink escape, got %d", wSym.Code)
	}
}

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
	"time"

	"geohost/internal/breaker"
	"geohost/internal/db"
	"geohost/internal/runtime"
)

func TestProxyEgressSuspendTripOversizedCaptureAndWakeSuccess(t *testing.T) {
	px, database, pid := setupProxyTest(t)

	// 1) Real NewlyTripped=true suspend path (lines 224-234) via pre-filled egress
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>" + strings.Repeat("A", 128) + "</body></html>"))
	}))
	defer up.Close()
	upPort := up.Listener.Addr().(*net.TCPAddr).Port

	oneMB := int64(1)
	susp := "suspend"
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{MaxEgressMB: &oneMB, BreakerAction: &susp})
	_ = database.SetProjectRuntime(pid, "cid-eg", upPort, "running")
	px.Breaker = breaker.NewManager()
	// Pre-seed just over 1 MB egress WITHOUT tripping yet? RecordEgress trips immediately when > limit,
	// so seed 1 MB exact and let the 128B response trip OR seed with pol MaxEgressMB=0 then check!
	// CheckAndCount trips NewlyTripped when TotalBytes >= MaxEgressMB*1024*1024.
	px.Breaker.RecordEgress(pid, 1024*1024, breaker.Policy{MaxEgressMB: 2})
	wSusp := httptest.NewRecorder()
	px.ServeHTTP(wSusp, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/over", nil))
	if wSusp.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 NewlyTripped suspend, got %d", wSusp.Code)
	}
	time.Sleep(30 * time.Millisecond)

	// 2) Oversized capture request body branch (lines 383-390) + wakeContainer success (unpause + start!)
	zeroMB := int64(0)
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{MaxEgressMB: &zeroMB})
	px.Breaker = breaker.NewManager()
	px.Capture.SetEnabled(pid, true)
	bigReq := strings.Repeat("x", maxCaptureReqBody+512)
	px.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "http://dynapp.geohost.site/upload", strings.NewReader(bigReq)))

	// 3) wakeContainer unpause & start success with fake docker shim
	if goruntime.GOOS != "windows" {
		binDir := t.TempDir()
		dockerScript := "#!/bin/sh\nif [ \"$1\" = \"info\" ]; then echo '{\"runsc\":{}}'; exit 0; fi\nexit 0\n"
		_ = os.WriteFile(filepath.Join(binDir, "docker"), []byte(dockerScript), 0o755)
		t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
		px.Runtime = runtime.NewManager(runtime.Config{Enabled: true})
		_ = database.SetProjectRuntime(pid, "cid-pau", upPort, "paused")
		wPau := httptest.NewRecorder()
		px.ServeHTTP(wPau, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/unp", nil))
		if wPau.Code != http.StatusOK {
			t.Fatalf("expected 200 after unpause wake, got %d", wPau.Code)
		}
		_ = database.SetProjectRuntime(pid, "cid-slp", upPort, "sleeping")
		wSlp := httptest.NewRecorder()
		px.ServeHTTP(wSlp, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/str", nil))
		if wSlp.Code != http.StatusOK {
			t.Fatalf("expected 200 after start wake, got %d", wSlp.Code)
		}
	}
}

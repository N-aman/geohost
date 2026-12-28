package edgeproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"geohost/internal/db"
)

func TestWave14EdgeProxyRemainingBranches(t *testing.T) {
	px, database, pid := setupProxyTest(t)

	// 1) WakeContainer singleflight second caller hits wc.done via canceled ctx
	p, _ := database.GetProjectDetail(pid)
	wc := &wakeCall{done: make(chan struct{})}
	px.wakeMu.Lock()
	px.waking[pid] = wc
	px.wakeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := px.wakeContainer(ctx, p); err == nil {
		t.Fatal("expected context timeout waiting on singleflight")
	}
	close(wc.done)
	px.wakeMu.Lock()
	delete(px.waking, pid)
	px.wakeMu.Unlock()

	// 2) ServeStaticAccel with nonexistent approved dir (baseErr != nil)
	px.DataDir = filepath.Join(t.TempDir(), "does-not-exist")
	uid, _ := database.CreatePasswordUser("nd@example.com", "StrongPass99", "ND")
	spID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "sa-nd", ProjectType: "static", Status: "approved", SPAFallback: true})
	_ = database.SetProjectActiveRelease(spID, 1, "sa-nd/v1", "approved", 10, 100, "{}")
	px.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://sa-nd.geohost.site/anything", nil))

	// 3) ServeStaticAccel with existing file inside approved dir
	goodDir := t.TempDir()
	px.DataDir = goodDir
	rel := "sa-nd/v1"
	_ = os.MkdirAll(filepath.Join(goodDir, "approved", "sa-nd", "v1"), 0o755)
	_ = os.WriteFile(filepath.Join(goodDir, "approved", "sa-nd", "v1", "index.html"), []byte("<h1>ok</h1>"), 0o644)
	w := httptest.NewRecorder()
	px.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://sa-nd.geohost.site/", nil))
	if w.Header().Get("X-Accel-Redirect") == "" {
		t.Fatalf("expected X-Accel-Redirect, got %d %v", w.Code, w.Header())
	}
	_ = rel
}

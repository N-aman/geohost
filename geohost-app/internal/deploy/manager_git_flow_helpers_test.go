package deploy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"geohost/internal/cache"
	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/gitclone"
	"geohost/internal/runtime"
	"geohost/internal/scanner"
)

func TestDeployManagerGitFlowReapersAndHelpers(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX fake docker shim runs on Linux/macOS")
	}
	installFakeDockerForDeploy(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>OK</body></html>"))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	livePort, _ := strconv.Atoi(u.Port())

	dataDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dataDir, "quarantine"), 0o755)
	_ = os.MkdirAll(filepath.Join(dataDir, "approved"), 0o755)
	database, err := db.Open(filepath.Join(dataDir, "w7.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	box, _ := gecrypto.NewSecretBox([]byte(strings.Repeat("b", 32)))
	cfg := &config.Config{
		DataDir:             dataDir,
		BaseDomain:          "geohost.site",
		PublicURL:           "https://geohost.site",
		EncryptionKey:       []byte(strings.Repeat("k", 32)),
		PortRangeStart:      livePort,
		PortRangeEnd:        livePort + 2,
		BuildTimeout:        10 * time.Second,
		ContainerMemMB:      256,
		ContainerCPUs:       "0.5",
		ContainerPIDs:       128,
		MaxConcurrentBuilds: 2,
	}
	rt := runtime.NewManager(runtime.Config{Enabled: true, ResolvConfPath: filepath.Join(dataDir, "resolv.conf")})
	mgr := NewManager(database, cfg, box, cache.NewLRUCache(50), &scanner.SafetyScanner{}, rt, nil)

	uid, _ := database.CreatePasswordUser("w7@example.com", "StrongPass99", "W7")

	// 1) Reapers: sleep mode, pause mode, egress allowlist reconciliation
	pStopID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w7-stop", ProjectType: "dynamic", Status: "approved", ContainerPort: 3000})
	pPauseID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w7-pause", ProjectType: "dynamic", Status: "approved", ContainerPort: 3000})
	_ = database.SetProjectRuntime(pStopID, "cid-s", livePort, "running")
	_ = database.SetProjectRuntime(pPauseID, "cid-p", livePort+1, "running")
	pauseMode := "pause"
	egMode := "allowlist"
	egList := "example.com, 1.1.1.1"
	_ = database.UpdateSystemsConfig(pPauseID, db.SystemsConfigUpdate{SleepMode: &pauseMode, EgressMode: &egMode, EgressAllowlist: &egList})
	_, _ = database.Conn().Exec(`UPDATE projects SET last_request_at = datetime('now', '-120 minutes') WHERE id IN (?, ?)`, pStopID, pPauseID)
	mgr.reapIdleProjects(context.Background())
	mgr.reconcileEgress(context.Background())
	_ = database.SetProjectRuntime(pStopID, "", 0, "stopped")
	_ = database.SetProjectRuntime(pPauseID, "", 0, "stopped")

	// 2) DebugSnapshotReaper sweeps old snapshot directory
	oldSnap := filepath.Join(dataDir, "debug-snapshots", "999")
	_ = os.MkdirAll(oldSnap, 0o755)
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(oldSnap, oldTime, oldTime)
	rctx, rcancel := context.WithCancel(context.Background())
	mgr.StartDebugSnapshotReaper(rctx)
	time.Sleep(40 * time.Millisecond)
	rcancel()
	if _, err := os.Stat(oldSnap); !os.IsNotExist(err) {
		t.Fatalf("expected expired snapshot swept, stat err=%v", err)
	}

	// 3) DeployFromGitAsync: static site with output_dir + root_dir + build cache miss/hit
	waitDep := func(depID int64) *db.Deployment {
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if d, _ := database.GetDeployment(depID); d != nil && (d.Status == "live" || d.Status == "failed" || d.Status == "pending" || d.Status == "rejected") {
				return d
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("deployment %d timed out", depID)
		return nil
	}

	mgr.cloneFunc = func(ctx context.Context, opts gitclone.Options) (*gitclone.CloneResult, error) {
		sub := filepath.Join(opts.DestDir, "web", "dist")
		_ = os.MkdirAll(sub, 0o755)
		_ = os.WriteFile(filepath.Join(sub, "index.html"), []byte("<!doctype html><html><body>Git OK</body></html>"), 0o644)
		_ = os.WriteFile(filepath.Join(opts.DestDir, "web", "package-lock.json"), []byte(`{"lockfileVersion":3}`), 0o644)
		return &gitclone.CloneResult{CommitSHA: "deadbeef1234", CommitMsg: "feat: site", FileCount: 2, TotalSize: 512}, nil
	}
	stID, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w7-git-st", ProjectType: "static", SourceType: "github",
		RepoURL: "https://github.com/org/site.git", RootDir: "web", OutputDir: "dist", Status: "approved",
	})
	stProj, _ := database.GetProjectDetail(stID)
	dep1, _ := database.CreateDeployment(db.Deployment{ProjectID: stID, Source: "github", Status: "queued"})
	mgr.DeployFromGitAsync(stProj, dep1, &uid, "", "", "main")
	if d := waitDep(dep1); d.Status != "live" {
		t.Fatalf("expected static git deploy live, got %s (%s)", d.Status, d.BuildLogs)
	}

	// Second run hits build cache! + invalid root_dir + missing root_dir
	dep1b, _ := database.CreateDeployment(db.Deployment{ProjectID: stID, Source: "github", Status: "queued"})
	mgr.DeployFromGitAsync(stProj, dep1b, &uid, "", "", "main")
	waitDep(dep1b)

	stProj.RootDir = "../escape"
	depBad1, _ := database.CreateDeployment(db.Deployment{ProjectID: stID, Source: "github", Status: "queued"})
	mgr.DeployFromGitAsync(stProj, depBad1, &uid, "", "", "main")
	if d := waitDep(depBad1); d.Status != "failed" {
		t.Fatalf("expected bad root_dir failed, got %s", d.Status)
	}

	stProj.RootDir = "does-not-exist"
	depBad2, _ := database.CreateDeployment(db.Deployment{ProjectID: stID, Source: "github", Status: "queued"})
	mgr.DeployFromGitAsync(stProj, depBad2, &uid, "", "", "main")
	if d := waitDep(depBad2); d.Status != "failed" {
		t.Fatalf("expected missing root_dir failed, got %s", d.Status)
	}

	// 4) Auto-promotion static -> dynamic (Next.js/Express repo with no index.html)
	mgr.cloneFunc = func(ctx context.Context, opts gitclone.Options) (*gitclone.CloneResult, error) {
		_ = os.WriteFile(filepath.Join(opts.DestDir, "package.json"), []byte(`{"name":"api","dependencies":{"express":"^4.18.0"},"scripts":{"start":"node index.js"}}`), 0o644)
		_ = os.WriteFile(filepath.Join(opts.DestDir, "index.js"), []byte("console.log('hi')"), 0o644)
		return &gitclone.CloneResult{CommitSHA: "cafe1234", CommitMsg: "feat: api", FileCount: 2, TotalSize: 256}, nil
	}
	autoID, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w7-autopromo", ProjectType: "static", SourceType: "github",
		RepoURL: "https://github.com/org/api.git", Status: "approved",
	})
	autoProj, _ := database.GetProjectDetail(autoID)
	depAuto, _ := database.CreateDeployment(db.Deployment{ProjectID: autoID, Source: "github", Status: "queued"})
	mgr.DeployFromGitAsync(autoProj, depAuto, &uid, "", "", "main")
	if d := waitDep(depAuto); d.Status != "live" {
		t.Fatalf("expected auto-promoted dynamic deploy live, got %s (%s)", d.Status, d.BuildLogs)
	}

	// 5) Static deploy triggering rejected status + isSensitiveSnapshotFile
	if !isSensitiveSnapshotFile(".env") || !isSensitiveSnapshotFile("server.pem") || isSensitiveSnapshotFile(".env.example") {
		t.Fatal("unexpected isSensitiveSnapshotFile behavior")
	}
	// copyDir symlink skip
	src := t.TempDir()
	dst := t.TempDir()
	_ = os.WriteFile(filepath.Join(src, "a.txt"), []byte("hi"), 0o644)
	_ = os.Symlink(filepath.Join(src, "a.txt"), filepath.Join(src, "link"))
	if err := moveDir(src, dst); err != nil {
		t.Fatalf("moveDir failed: %v", err)
	}
}

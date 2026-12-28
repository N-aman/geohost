package deploy

import (
	"context"
	"os"
	"path/filepath"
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

func TestWave16DeployRejectedAndPendingGitAndSnapshotEdges(t *testing.T) {
	dataDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dataDir, "quarantine"), 0o755)
	_ = os.MkdirAll(filepath.Join(dataDir, "approved"), 0o755)
	database, err := db.Open(filepath.Join(dataDir, "w16.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	box, _ := gecrypto.NewSecretBox([]byte(strings.Repeat("b", 32)))
	cfg := &config.Config{
		DataDir: dataDir, BaseDomain: "geohost.site", PublicURL: "https://geohost.site",
		EncryptionKey: []byte(strings.Repeat("k", 32)), PortRangeStart: 19850, PortRangeEnd: 19860,
		BuildTimeout: 10 * time.Second, MaxConcurrentBuilds: 2,
	}
	mgr := NewManager(database, cfg, box, cache.NewLRUCache(16), &scanner.SafetyScanner{}, runtime.NewManager(runtime.Config{}), nil)
	uid, _ := database.CreatePasswordUser("w16@example.com", "StrongPass99", "W16")

	waitDone := func(id int64) string {
		dl := time.Now().Add(8 * time.Second)
		for time.Now().Before(dl) {
			if d, _ := database.GetDeployment(id); d != nil && (d.Status == "live" || d.Status == "failed" || d.Status == "pending" || d.Status == "rejected") {
				return d.Status
			}
			time.Sleep(25 * time.Millisecond)
		}
		return "timeout"
	}

	// 1) Hard-blocked cryptominer JS -> rejected branch (hits manager.go:699-703!)
	pRejID, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w16-rej", ProjectType: "static", SourceType: "github",
		RepoURL: "https://github.com/org/rej.git", Status: "pending",
	})
	pRej, _ := database.GetProjectDetail(pRejID)
	mgr.cloneFunc = func(ctx context.Context, opts gitclone.Options) (*gitclone.CloneResult, error) {
		_ = os.WriteFile(filepath.Join(opts.DestDir, "index.html"), []byte(`<html><script src="m.js"></script></html>`), 0o644)
		_ = os.WriteFile(filepath.Join(opts.DestDir, "m.js"), []byte(`new CoinHive.Anonymous("x"); const s="stratum+tcp://pool:3333";`), 0o644)
		return &gitclone.CloneResult{CommitSHA: "r16", CommitMsg: "miner", FileCount: 2, TotalSize: 100}, nil
	}
	depR, _ := database.CreateDeployment(db.Deployment{ProjectID: pRejID, Source: "github", Status: "queued"})
	mgr.DeployFromGitAsync(pRej, depR, &uid, "", "", "main")
	if st := waitDone(depR); st != "rejected" {
		t.Fatalf("expected rejected, got %s", st)
	}

	// 2) Manual-review eval JS -> pending branch (hits manager.go:697-699!)
	pRevID, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w16-rev", ProjectType: "static", SourceType: "github",
		RepoURL: "https://github.com/org/rev.git", Status: "pending",
	})
	pRev, _ := database.GetProjectDetail(pRevID)
	mgr.cloneFunc = func(ctx context.Context, opts gitclone.Options) (*gitclone.CloneResult, error) {
		_ = os.WriteFile(filepath.Join(opts.DestDir, "index.html"), []byte(`<html><script src="r.js"></script></html>`), 0o644)
		_ = os.WriteFile(filepath.Join(opts.DestDir, "r.js"), []byte(`eval("alert(1)");`), 0o644)
		return &gitclone.CloneResult{CommitSHA: "v16", CommitMsg: "eval", FileCount: 2, TotalSize: 80}, nil
	}
	depV, _ := database.CreateDeployment(db.Deployment{ProjectID: pRevID, Source: "github", Status: "queued"})
	mgr.DeployFromGitAsync(pRev, depV, &uid, "", "", "main")
	if st := waitDone(depV); st != "pending" {
		t.Fatalf("expected pending, got %s", st)
	}

	// 3) saveDebugSnapshot with non-existent srcDir (no-op) + sensitive file skip + oversized file skip
	mgr.saveDebugSnapshot(888, filepath.Join(t.TempDir(), "nope"))
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, ".env"), []byte("SECRET=1"), 0o600)
	_ = os.WriteFile(filepath.Join(ws, "ok.txt"), []byte("ok"), 0o644)
	mgr.saveDebugSnapshot(889, ws)
}

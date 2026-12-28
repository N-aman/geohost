package deploy

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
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

func TestDeployStaticBuildStackAutoProvisionAndFailurePaths(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX fake docker shim runs on Linux/macOS")
	}
	installFakeDockerForDeploy(t)

	dataDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dataDir, "quarantine"), 0o755)
	_ = os.MkdirAll(filepath.Join(dataDir, "approved"), 0o755)
	database, err := db.Open(filepath.Join(dataDir, "w10.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	box, _ := gecrypto.NewSecretBox([]byte(strings.Repeat("b", 32)))
	cfg := &config.Config{
		DataDir: dataDir, BaseDomain: "geohost.site", PublicURL: "https://geohost.site",
		EncryptionKey: []byte(strings.Repeat("k", 32)), PortRangeStart: 19600, PortRangeEnd: 19610,
		BuildTimeout: 10 * time.Second, MaxConcurrentBuilds: 2,
	}
	rt := runtime.NewManager(runtime.Config{Enabled: true, ResolvConfPath: filepath.Join(dataDir, "resolv.conf")})
	mgr := NewManager(database, cfg, box, cache.NewLRUCache(16), &scanner.SafetyScanner{}, rt, nil)

	uid, _ := database.CreatePasswordUser("w10@example.com", "StrongPass99", "W10")
	pid, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w10-bld", ProjectType: "static", SourceType: "github",
		RepoURL: "https://github.com/org/app.git", BuildCommand: "npm run build", OutputDir: "dist", Status: "approved",
	})
	proj, _ := database.GetProjectDetail(pid)

	// 1) Static build command via DeployFromGitAsync (fails cleanly without real dist output -> exercises saveDebugSnapshot + failDeploy!)
	mgr.cloneFunc = func(ctx context.Context, opts gitclone.Options) (*gitclone.CloneResult, error) {
		_ = os.WriteFile(filepath.Join(opts.DestDir, "package.json"), []byte(`{"name":"web","scripts":{"build":"echo ok"}}`), 0o644)
		_ = os.WriteFile(filepath.Join(opts.DestDir, "geohost-stack.yaml"), []byte("services:\n  - postgres\n  - redis\n"), 0o644)
		return &gitclone.CloneResult{CommitSHA: "1234abcd", CommitMsg: "build", FileCount: 2, TotalSize: 128}, nil
	}
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "queued"})
	mgr.DeployFromGitAsync(proj, depID, &uid, "", "", "main")
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if d, _ := database.GetDeployment(depID); d != nil && (d.Status == "live" || d.Status == "failed" || d.Status == "rejected" || d.Status == "pending") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// 2) Sensitive snapshot exclusion coverage (all branches)
	for _, name := range []string{".env", ".env.local", ".npmrc", ".netrc", ".pypirc", "credentials.json", "id_rsa", "id_ed25519", "a.pem", "b.key", "c.p12", "d.pfx", "e.jks"} {
		if !isSensitiveSnapshotFile(name) {
			t.Fatalf("expected %s sensitive", name)
		}
	}
}

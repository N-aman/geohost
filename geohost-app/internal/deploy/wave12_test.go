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
	"geohost/internal/runtime"
	"geohost/internal/scanner"
)

func TestDeployDynamicFailurePostgresSnapshotAndEgressReconcile(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX fake docker shim runs on Linux/macOS")
	}
	binDir := t.TempDir()
	// Docker succeeds for build/run/inspect/pg_dump, fails for nothing so WaitHealthy times out cleanly!
	script := `#!/bin/sh
if [ "$1" = "info" ]; then echo '{"runsc":{}}'; exit 0; fi
if [ "$1" = "buildx" ]; then echo 'buildx v0.18'; exit 0; fi
if [ "$1" = "network" ]; then exit 0; fi
if [ "$1" = "build" ]; then echo 'built ok'; exit 0; fi
if [ "$1" = "run" ]; then echo 'dynfail123'; exit 0; fi
if [ "$1" = "logs" ]; then echo 'crash: missing PORT'; exit 0; fi
if [ "$1" = "inspect" ]; then echo '172.18.0.7'; exit 0; fi
if [ "$1" = "exec" ]; then echo '-- sql'; exit 0; fi
exit 0
`
	_ = os.WriteFile(filepath.Join(binDir, "docker"), []byte(script), 0o755)
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	dataDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dataDir, "quarantine"), 0o755)
	_ = os.MkdirAll(filepath.Join(dataDir, "approved"), 0o755)
	database, err := db.Open(filepath.Join(dataDir, "w12.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	box, _ := gecrypto.NewSecretBox([]byte(strings.Repeat("b", 32)))
	cfg := &config.Config{
		DataDir: dataDir, BaseDomain: "geohost.site", PublicURL: "https://geohost.site",
		EncryptionKey: []byte(strings.Repeat("k", 32)), PortRangeStart: 19700, PortRangeEnd: 19710,
		BuildTimeout: 10 * time.Second, MaxConcurrentBuilds: 2,
	}
	rt := runtime.NewManager(runtime.Config{Enabled: true, ResolvConfPath: filepath.Join(dataDir, "resolv.conf")})
	mgr := NewManager(database, cfg, box, cache.NewLRUCache(16), &scanner.SafetyScanner{}, rt, nil)

	uid, _ := database.CreatePasswordUser("w12@example.com", "StrongPass99", "W12")
	pid, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w12-dyn", ProjectType: "dynamic", Status: "approved", ContainerPort: 3000,
	})
	_ = database.UpsertProjectService(db.ProjectService{ProjectID: pid, ServiceType: "postgres", ContainerID: "pg-12", DBName: "app", Status: "running"}, "enc")
	egMode := "allowlist"
	egList := "1.1.1.1 example.com"
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{EgressMode: &egMode, EgressAllowlist: &egList})
	_ = database.SetProjectRuntime(pid, "cid-eg12", 19701, "running")
	mgr.reconcileEgress(context.Background())

	// deployDynamicWorkspace with short context triggers WaitHealthy fail + ContainerLogs + StopAndRemove!
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "package.json"), []byte(`{"name":"a","scripts":{"start":"node index.js"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "index.js"), []byte("console.log('hi')"), 0o644)
	proj, _ := database.GetProjectDetail(pid)
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "zip", Status: "building"})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := mgr.deployDynamicWorkspace(ctx, proj, depID, ws, runtime.DetectProject(ws), &uid, 128); err == nil {
		t.Fatal("expected WaitHealthy timeout error")
	}

	// ParseGeoHostTOML invalid edge cases (configfile.go)
	for _, bad := range []string{"[[redirects]]\nfrom = \"/a\"\nto = \"javascript:alert(1)\"\nstatus = 301\n", strings.Repeat("#", MaxConfigBytes+10)} {
		if _, err := ParseGeoHostTOML(bad); err == nil {
			t.Fatalf("expected ParseGeoHostTOML error for %q", bad[:20])
		}
	}
}

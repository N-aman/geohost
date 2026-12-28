package deploy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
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

func newTestManager(t *testing.T) (*Manager, *db.DB, int64, *db.ProjectDetail) {
	t.Helper()
	dataDir := t.TempDir()
	database, err := db.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	box, err := gecrypto.NewSecretBox([]byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	cfg := &config.Config{
		DataDir:             dataDir,
		BaseDomain:          "geohost.site",
		PublicURL:           "https://geohost.site",
		EncryptionKey:       []byte(strings.Repeat("k", 32)),
		PortRangeStart:      15000,
		PortRangeEnd:        15020,
		BuildTimeout:        10 * time.Second,
		MaxConcurrentBuilds: 0, // tests default to 2
	}
	mgr := NewManager(database, cfg, box, cache.NewLRUCache(100), &scanner.SafetyScanner{}, runtime.NewManager(runtime.Config{Enabled: false}), nil)

	uid, err := database.CreatePasswordUser("dev@example.com", "StrongPass99", "Dev")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	pid, err := database.CreateProject(db.CreateProjectParams{
		OwnerID:     &uid,
		Subdomain:   "demo-site",
		ProjectType: "static",
		Status:      "pending",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	proj, err := database.GetProjectDetail(pid)
	if err != nil {
		t.Fatalf("GetProjectDetail: %v", err)
	}
	return mgr, database, uid, proj
}

func TestAutoHealRemainingPatterns(t *testing.T) {
	// Missing npm module (ignores relative imports)
	r1 := DiagnoseBuildFailure(1, "Error: Cannot find module 'lodash'", "")
	if len(r1.Patches) == 0 || r1.Patches[0].ID != "install-node-module" {
		t.Fatalf("expected install-node-module, got %+v", r1)
	}
	rRel := DiagnoseBuildFailure(1, "Error: Cannot find module './local'", "")
	if len(rRel.Patches) != 0 {
		t.Fatalf("expected relative module ignored, got %+v", rRel)
	}
	// Next.js standalone
	r2 := DiagnoseBuildFailure(2, "Cannot find module '/app/server.js' in standalone/server.js", "")
	if len(r2.Patches) == 0 || r2.Patches[0].ID != "nextjs-standalone" {
		t.Fatalf("expected nextjs-standalone, got %+v", r2)
	}
	// go.sum mismatch
	r3 := DiagnoseBuildFailure(3, "missing go.sum entry for module providing package x", "")
	if len(r3.Patches) == 0 || r3.Patches[0].ID != "go-mod-tidy" || !r3.CanAutoRetry {
		t.Fatalf("expected go-mod-tidy retryable, got %+v", r3)
	}
	// Missing env var clue
	r4 := DiagnoseBuildFailure(4, "Missing required env var STRIPE_SECRET_KEY", "")
	if len(r4.Patches) == 0 || r4.Patches[0].MissingEnvKey != "STRIPE_SECRET_KEY" {
		t.Fatalf("expected STRIPE_SECRET_KEY clue, got %+v", r4)
	}
	// Unmatched log
	r5 := DiagnoseBuildFailure(5, "mystery crash", "exit 42")
	if r5.CanAutoRetry || len(r5.Patches) != 0 {
		t.Fatalf("expected no match, got %+v", r5)
	}
}

func TestConfigFileErrorAndEdgeBranches(t *testing.T) {
	badConfigs := []string{
		strings.Repeat("#", MaxConfigBytes+1),
		"key = 'val'",
		"[unknown]\na = 'b'",
		"[[unknown]]\na = 'b'",
		"[build]\noutput_dir = '../escape'",
		"[runtime]\nport = 99999",
		"[[redirects]]\nfrom = 'no-slash'\nto = '/ok'",
		"[[redirects]]\nfrom = '/a'\nto = 'javascript:alert(1)'",
		"[[redirects]]\nfrom = '/a'\nto = '/b'\nstatus = 200",
		"[[redirects]]\nfrom = '/a'",
		"[[headers]]\npath = 'no-slash'",
		"[[headers]]\npath = '/'\nHost = 'evil.com'",
		"[[headers]]\npath = '/'\nX-GeoHost-Track = 'fake'",
		"[[headers]]\nX-Foo = 'bar'",
		"[[crons]]\nschedule = '* * * * *'\npath = 'no-slash'",
		"[[crons]]\nschedule = '* * * * *'\npath = '/p'\nmethod = 'DELETE'",
		"[[crons]]\nschedule = '* * * * *'",
		"[build]\nnot_a_kv_pair",
		"[build]\ninstall = unquoted",
	}
	for _, raw := range badConfigs {
		if _, err := ParseGeoHostTOML(raw); err == nil {
			t.Errorf("expected ParseGeoHostTOML error for %q", raw[:min(len(raw), 40)])
		}
	}

	valid := `
[build]
'install' = 'npm ci' # comment after single-quoted value
command = "npm run build # not comment"
output_dir = "dist"

[runtime]
start = "npm start"
port = 4000

[[redirects]]
from = "/old"
to = "https://example.com/new"
status = 301

[[headers]]
path = "/*"
X-Frame-Options = "DENY"

[[crons]]
schedule = "0 * * * *"
path = "/api/tick"
method = "POST"
`
	cfg, err := ParseGeoHostTOML(valid)
	if err != nil {
		t.Fatalf("expected valid TOML parsed, got %v", err)
	}
	if cfg.Runtime.Port != 4000 || cfg.Build.Install != "npm ci" || len(cfg.Redirects) != 1 || cfg.Crons[0].Method != "POST" {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
}

func TestCronAndNotifyHelpers(t *testing.T) {
	mgr, database, _, proj := newTestManager(t)

	// Start/cancel background loops cleanly
	ctx, cancel := context.WithCancel(context.Background())
	mgr.StartCronScheduler(ctx)
	mgr.StartAutoSleepReaper(ctx)
	mgr.StartEgressReconciler(ctx)
	mgr.StartDebugSnapshotReaper(ctx)
	cancel()

	// Cron HTTP execution
	gotHeader := ""
	gotMethod := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-GeoHost-Cron")
		gotMethod = r.Method
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	cron, err := database.CreateProjectCron(db.ProjectCron{ProjectID: proj.ID, Name: "sync", Schedule: "* * * * *", Path: "api/sync", Method: "POST"})
	if err != nil {
		t.Fatalf("CreateProjectCron: %v", err)
	}
	cron.RuntimePort = 0
	if status, _ := mgr.RunCronNow(context.Background(), *cron); status != 0 {
		t.Fatalf("expected 0 status for port 0, got %d", status)
	}
	cron.RuntimePort = port
	status, _ := mgr.RunCronNow(context.Background(), *cron)
	if status != http.StatusAccepted || gotHeader != "1" || gotMethod != "POST" {
		t.Fatalf("unexpected cron call: status=%d hdr=%q method=%q", status, gotHeader, gotMethod)
	}

	// Notify validation & SSRF rejection
	if err := ValidateNotifyWebhookURL(""); err != nil {
		t.Fatalf("empty webhook should be allowed: %v", err)
	}
	if err := SendNotifyWebhook(context.Background(), "http://127.0.0.1/hook", "e", "s", "", ""); err == nil {
		t.Fatal("expected SSRF webhook rejected")
	}
	mgr.SendProjectNotification(proj.ID, "deploy.live", proj.Subdomain, "https://x.geohost.site", "ok")
}

func TestManagerLogsConfigStaticPipelineRollbackAndSnapshots(t *testing.T) {
	mgr, database, uid, proj := newTestManager(t)

	// Log subscription, secret redaction, flush, and cancel
	depID, err := database.CreateDeployment(db.Deployment{ProjectID: proj.ID, Source: "zip", Status: "queued"})
	if err != nil {
		t.Fatalf("CreateDeployment: %v", err)
	}
	ch, unsub := mgr.SubscribeLogs(depID)
	mgr.setRedactor(depID, map[string]string{"SECRET": "TOP_SECRET_VAL"})
	mgr.emitLog(depID, "token=TOP_SECRET_VAL")
	select {
	case line := <-ch:
		if strings.Contains(line, "TOP_SECRET_VAL") {
			t.Fatalf("secret leaked in SSE log: %q", line)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSE log line")
	}
	unsub()
	mgr.flushLogs(depID)

	// Cache invalidation with custom domain
	cd, _ := database.AddCustomDomain(proj.ID, "app.example.com")
	_ = database.MarkCustomDomainVerified(cd.ID)
	mgr.Cache.Set("subdomain:"+proj.Subdomain, "v1", time.Minute)
	mgr.Cache.Set("domain:app.example.com", "v1", time.Minute)
	mgr.InvalidateProject(proj.ID, proj.Subdomain)
	if _, ok := mgr.Cache.Get("subdomain:" + proj.Subdomain); ok {
		t.Fatal("expected subdomain cache invalidated")
	}
	if _, ok := mgr.Cache.Get("domain:app.example.com"); ok {
		t.Fatal("expected custom domain cache invalidated")
	}

	// geohost.toml auto-detect & hook callback
	hookCalled := false
	mgr.OnConfigApplied = func(projectID int64, cfg *GeoHostConfig) { hookCalled = true }
	cfgDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(cfgDir, "geohost.toml"), []byte("[runtime]\nport = 3001\n"), 0o644)
	if parsed := mgr.maybeApplyGeoHostConfig(proj, depID, cfgDir); parsed == nil || !hookCalled {
		t.Fatalf("expected geohost.toml applied, parsed=%+v hook=%v", parsed, hookCalled)
	}
	_ = os.WriteFile(filepath.Join(cfgDir, "geohost.toml"), []byte("bad syntax"), 0o644)
	if parsed := mgr.maybeApplyGeoHostConfig(proj, depID, cfgDir); parsed != nil {
		t.Fatal("expected invalid geohost.toml ignored")
	}

	// Detected env vars + build manifest
	envDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(envDir, ".env.example"), []byte("API_TOKEN=\n"), 0o644)
	mgr.recordDetectedEnvVars(proj, depID, envDir)
	mgr.saveBuildManifest(depID, proj, "static", "abc123", "k1", true, map[string]string{"Z": "1", "A": "2"})
	if m, err := database.GetDeploymentManifest(depID); err != nil || !strings.Contains(m, `"commit_sha": "abc123"`) {
		t.Fatalf("unexpected manifest: %q err=%v", m, err)
	}

	// ProcessStaticWorkspace: missing index.html fails
	if _, err := mgr.ProcessStaticWorkspace(proj, depID, t.TempDir(), 10, &uid, "zip"); err == nil {
		t.Fatal("expected missing index.html error")
	}

	// ProcessStaticWorkspace: clean site auto-approves
	dep1, _ := database.CreateDeployment(db.Deployment{ProjectID: proj.ID, Source: "zip", Status: "queued"})
	w1 := t.TempDir()
	_ = os.WriteFile(filepath.Join(w1, "index.html"), []byte("<h1>v1</h1>"), 0o644)
	res1, err := mgr.ProcessStaticWorkspace(proj, dep1, w1, 11, &uid, "zip")
	if err != nil || res1.Status != "approved" {
		t.Fatalf("expected v1 approved, got res=%+v err=%v", res1, err)
	}

	// ProcessStaticWorkspace: manual review (eval)
	dep2, _ := database.CreateDeployment(db.Deployment{ProjectID: proj.ID, Source: "zip", Status: "queued"})
	w2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(w2, "index.html"), []byte(`<script src="a.js"></script>`), 0o644)
	_ = os.WriteFile(filepath.Join(w2, "a.js"), []byte(`eval("1+1")`), 0o644)
	res2, err := mgr.ProcessStaticWorkspace(proj, dep2, w2, 20, &uid, "zip")
	if err != nil || res2.Status != "pending" {
		t.Fatalf("expected eval() queued pending, got res=%+v err=%v", res2, err)
	}

	// ProcessStaticWorkspace: cryptominer auto-reject
	dep3, _ := database.CreateDeployment(db.Deployment{ProjectID: proj.ID, Source: "zip", Status: "queued"})
	w3 := t.TempDir()
	miner := "Coin" + "Hive"
	_ = os.WriteFile(filepath.Join(w3, "index.html"), []byte(`<script src="m.js"></script>`), 0o644)
	_ = os.WriteFile(filepath.Join(w3, "m.js"), []byte("new "+miner+".Anonymous('x')"), 0o644)
	res3, err := mgr.ProcessStaticWorkspace(proj, dep3, w3, 20, &uid, "zip")
	if err != nil || res3.Status != "rejected" {
		t.Fatalf("expected cryptominer rejected, got res=%+v err=%v", res3, err)
	}

	// Static rollback to dep1 (and error cases)
	if err := mgr.Rollback(proj, 99999, &uid); err == nil {
		t.Fatal("expected error rolling back missing deployment")
	}
	if err := mgr.Rollback(proj, dep3, &uid); err == nil {
		t.Fatal("expected error rolling back rejected deployment without release path")
	}
	if err := mgr.Rollback(proj, dep1, &uid); err != nil {
		t.Fatalf("static rollback to dep1 failed: %v", err)
	}

	// Debug snapshot excludes secrets & .git/node_modules
	snapSrc := t.TempDir()
	_ = os.MkdirAll(filepath.Join(snapSrc, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(snapSrc, ".git", "config"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(snapSrc, ".env"), []byte("SECRET=1"), 0o644)
	_ = os.WriteFile(filepath.Join(snapSrc, "index.html"), []byte("<h1>snap</h1>"), 0o644)
	mgr.saveDebugSnapshot(dep1, snapSrc)
	snapDir := mgr.DebugSnapshotDir(dep1)
	if _, err := os.Stat(filepath.Join(snapDir, "index.html")); err != nil {
		t.Fatalf("expected index.html copied to snapshot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(snapDir, ".env")); err == nil {
		t.Fatal("expected .env excluded from snapshot")
	}

	// failDeploy updates DB status cleanly
	depFail, _ := database.CreateDeployment(db.Deployment{ProjectID: proj.ID, Source: "git", Status: "building"})
	ghCalled := false
	mgr.failDeploy(proj.ID, depFail, "boom", func(state, msg string) { ghCalled = state == "failure" })
	if !ghCalled {
		t.Fatal("expected GitHub failure callback invoked")
	}
	if d, _ := database.GetDeployment(depFail); d == nil || d.Status != "failed" {
		t.Fatalf("expected failed status, got %+v", d)
	}

	// Dynamic deploy fails cleanly when Docker unavailable
	dynProj := *proj
	dynProj.ProjectType = "dynamic"
	if !mgr.Runtime.Capabilities().DockerAvailable {
		if err := mgr.deployDynamicWorkspace(context.Background(), &dynProj, depFail, t.TempDir(), runtime.DetectedProject{}, &uid, 10); err == nil {
			t.Fatal("expected error when docker unavailable")
		}
		if err := mgr.Rollback(&dynProj, dep1, &uid); err == nil {
			t.Fatal("expected dynamic rollback error when docker unavailable")
		}
	}

	// copyDir & moveDir helpers
	src := t.TempDir()
	_ = os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644)
	dst := filepath.Join(t.TempDir(), "moved")
	if err := moveDir(src, dst); err != nil {
		t.Fatalf("moveDir: %v", err)
	}
	copied := filepath.Join(t.TempDir(), "copied")
	if err := copyDir(dst, copied); err != nil {
		t.Fatalf("copyDir: %v", err)
	}
}

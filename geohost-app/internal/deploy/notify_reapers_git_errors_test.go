package deploy

import (
	"context"
	"path/filepath"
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

func TestNotifyAndReapersAndGitAsyncErrors(t *testing.T) {
	dataDir := t.TempDir()
	database, err := db.Open(filepath.Join(dataDir, "w4.db"))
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
		PortRangeStart:      19500,
		PortRangeEnd:        19520,
		BuildTimeout:        10 * time.Second,
		MaxConcurrentBuilds: 2,
	}
	rt := runtime.NewManager(runtime.Config{Enabled: true, ResolvConfPath: filepath.Join(dataDir, "resolv.conf")})
	mgr := NewManager(database, cfg, box, cache.NewLRUCache(50), &scanner.SafetyScanner{}, rt, nil)

	// ValidateNotifyWebhookURL & BuildNotifyPayload
	if err := ValidateNotifyWebhookURL(""); err != nil {
		t.Fatalf("empty URL should be allowed: %v", err)
	}
	if err := ValidateNotifyWebhookURL("http://127.0.0.1:8080/hook"); err == nil {
		t.Fatal("expected loopback webhook rejected")
	}
	if err := SendNotifyWebhook(context.Background(), "http://127.0.0.1/hook", "deploy.ok", "app", "https://app.geohost.site", "ok"); err == nil {
		t.Fatal("expected SSRF rejection")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := SendNotifyWebhook(ctx, "https://localhost.localdomain/hook", "deploy.ok", "app", "https://app.geohost.site", "ok"); err == nil {
		t.Fatal("expected DNS/blocked IP failure")
	}

	// SendProjectNotification async path (encrypted webhook)
	uid, _ := database.CreatePasswordUser("ntf@example.com", "StrongPass99", "NTF")
	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "ntf-app", ProjectType: "static", Status: "approved"})
	enc, _ := mgr.Box.Encrypt("https://localhost.localdomain/hook")
	_ = database.SetProjectNotifyWebhook(pid, enc)
	mgr.SendProjectNotification(pid, "deploy.live", "ntf-app", "https://ntf-app.geohost.site", "deployed")
	time.Sleep(50 * time.Millisecond)

	// Start/cancel background reapers cleanly
	rctx, rcancel := context.WithCancel(context.Background())
	mgr.StartAutoSleepReaper(rctx)
	mgr.StartEgressReconciler(rctx)
	time.Sleep(15 * time.Millisecond)
	rcancel()

	// DeployFromGitAsync fails fast on blocked URL and marks deployment failed
	p, _ := database.GetProjectDetail(pid)
	p.RepoURL = "http://127.0.0.1/evil.git"
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "queued"})
	mgr.DeployFromGitAsync(p, depID, &uid, "", "abc123", "main")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if d, _ := database.GetDeployment(depID); d != nil && d.Status == "failed" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("expected DeployFromGitAsync with blocked URL to fail deployment")
}

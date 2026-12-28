package deploy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"geohost/internal/cache"
	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/runtime"
	"geohost/internal/scanner"
)

func TestCronTickExecutionAndHelpers(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-GeoHost-Cron") == "1" {
			hits.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	dataDir := t.TempDir()
	database, err := db.Open(filepath.Join(dataDir, "cron.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	box, _ := gecrypto.NewSecretBox([]byte(strings.Repeat("c", 32)))
	cfg := &config.Config{DataDir: dataDir, BaseDomain: "geohost.site", PublicURL: "https://geohost.site", EncryptionKey: []byte(strings.Repeat("k", 32))}
	mgr := NewManager(database, cfg, box, cache.NewLRUCache(8), &scanner.SafetyScanner{}, runtime.NewManager(runtime.Config{}), nil)

	uid, _ := database.CreatePasswordUser("cr@example.com", "StrongPass99", "CR")
	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "cr-app", ProjectType: "dynamic", Status: "approved"})
	_ = database.SetProjectRuntime(pid, "cid-cr", port, "running")
	if _, err := database.CreateProjectCron(db.ProjectCron{ProjectID: pid, Name: "tick", Schedule: "* * * * *", Path: "/api/cron", Method: "GET", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	mgr.tickCrons(context.Background(), time.Now().UTC())
	time.Sleep(150 * time.Millisecond)
	if hits.Load() == 0 {
		t.Fatal("expected tickCrons to invoke cron endpoint")
	}
}

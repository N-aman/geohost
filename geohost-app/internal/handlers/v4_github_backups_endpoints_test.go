package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"

	"geohost/internal/backup"
	"geohost/internal/breaker"
	"geohost/internal/db"
	ghclient "geohost/internal/github"
)

func TestV4HandlersAndGitHubEndpointsAndBackups(t *testing.T) {
	apiDeps, _, uid, _, uTok, _ := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB
	v4 := V4Deps{
		API:     apiDeps,
		Breaker: breaker.NewManager(),
		Tunnels: apiDeps.Tunnels,
	}

	dynID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "v4w5-dyn", ProjectType: "dynamic", Status: "approved", ContainerPort: 3000})
	_ = database.SetProjectRuntime(dynID, "cid-v4", 16030, "running")
	_ = database.SetProjectActiveRelease(dynID, 1, "geohost/app-"+strconv.FormatInt(dynID, 10)+":1", "approved", 100, 100, "{}")
	statID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "v4w5-stat", ProjectType: "static", Status: "approved"})
	pDyn, _ := database.GetProjectDetail(dynID)
	pStat, _ := database.GetProjectDetail(statID)

	req := func(method, target, body string) *http.Request {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		return r
	}

	// SystemsHandler GET/PATCH (with live egress allowlist!)/method/bad JSON
	rec := httptest.NewRecorder()
	SystemsHandler(v4, rec, req(http.MethodGet, "/", ""), uid, pDyn)
	rec = httptest.NewRecorder()
	SystemsHandler(v4, rec, req(http.MethodPatch, "/", "{bad"), uid, pDyn)
	rec = httptest.NewRecorder()
	SystemsHandler(v4, rec, req(http.MethodPatch, "/", `{"egress_mode":"allowlist","egress_allowlist":"api.example.com, 1.1.1.1"}`), uid, pDyn)
	rec = httptest.NewRecorder()
	SystemsHandler(v4, rec, req(http.MethodDelete, "/", ""), uid, pDyn)

	// BreakerResetHandler method + OK
	rec = httptest.NewRecorder()
	BreakerResetHandler(v4, rec, req(http.MethodGet, "/", ""), uid, pDyn)
	rec = httptest.NewRecorder()
	BreakerResetHandler(v4, rec, req(http.MethodPost, "/", ""), uid, pDyn)

	// CanaryHandler method, static reject, bad JSON, missing dep, disable
	rec = httptest.NewRecorder()
	CanaryHandler(v4, rec, req(http.MethodGet, "/", ""), uid, pDyn)
	rec = httptest.NewRecorder()
	CanaryHandler(v4, rec, req(http.MethodPost, "/", `{"deployment_id":1,"weight":10}`), uid, pStat)
	rec = httptest.NewRecorder()
	CanaryHandler(v4, rec, req(http.MethodPost, "/", "{bad"), uid, pDyn)
	rec = httptest.NewRecorder()
	CanaryHandler(v4, rec, req(http.MethodPost, "/", `{"deployment_id":99999,"weight":10}`), uid, pDyn)
	_ = database.SetCanaryTarget(dynID, 2, "cid-can-old", 16031, 10)
	rec = httptest.NewRecorder()
	CanaryHandler(v4, rec, req(http.MethodPost, "/", `{"deployment_id":0,"weight":0}`), uid, pDyn)

	// PreviewsHandler + ServicesHandler backup/GET/DELETE/error
	rec = httptest.NewRecorder()
	PreviewsHandler(v4, rec, req(http.MethodGet, "/", ""), pDyn)
	rec = httptest.NewRecorder()
	ServicesHandler(v4, rec, req(http.MethodPost, "/backup", ""), uid, pDyn, []string{"backup"})
	_ = database.UpsertProjectService(db.ProjectService{ProjectID: dynID, ServiceType: "postgres", ContainerID: "pg-v4", DBName: "app", Status: "running"}, "enc")
	rec = httptest.NewRecorder()
	ServicesHandler(v4, rec, req(http.MethodPost, "/backup", ""), uid, pDyn, []string{"backup"})
	rec = httptest.NewRecorder()
	ServicesHandler(v4, rec, req(http.MethodGet, "/", ""), uid, pDyn, nil)

	// VerifyCustomDomainAskHandler (non-loopback, invalid domain, platform domain, missing, verified, negCache)
	verifyH := VerifyCustomDomainAskHandler(database, "geohost.site")
	rExt := httptest.NewRequest(http.MethodGet, "/?domain=app.example.com", nil)
	rExt.RemoteAddr = "8.8.8.8:1234"
	rec = httptest.NewRecorder()
	verifyH.ServeHTTP(rec, rExt)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 non-loopback, got %d", rec.Code)
	}
	for _, tc := range []struct {
		dom  string
		want int
	}{
		{"bad!", http.StatusBadRequest},
		{"foo.geohost.site", http.StatusForbidden},
		{"missing.example.org", http.StatusForbidden},
		{"missing.example.org", http.StatusForbidden}, // hits negCache!
	} {
		rL := httptest.NewRequest(http.MethodGet, "/?domain="+tc.dom, nil)
		rL.RemoteAddr = "127.0.0.1:9999"
		rec = httptest.NewRecorder()
		verifyH.ServeHTTP(rec, rL)
		if rec.Code != tc.want {
			t.Fatalf("domain %s: got %d want %d", tc.dom, rec.Code, tc.want)
		}
	}
	cd, _ := database.AddCustomDomain(dynID, "custom-ok.example.org")
	rec = httptest.NewRecorder()
	ProvisionDomainSSLHandler(v4, rec, req(http.MethodPost, "/", ""), uid, pDyn, 99999)
	rec = httptest.NewRecorder()
	ProvisionDomainSSLHandler(v4, rec, req(http.MethodPost, "/", ""), uid, pDyn, cd.ID)
	_ = database.MarkCustomDomainVerified(cd.ID)
	rec = httptest.NewRecorder()
	ProvisionDomainSSLHandler(v4, rec, req(http.MethodPost, "/", ""), uid, pDyn, cd.ID)
	rOK := httptest.NewRequest(http.MethodGet, "/?domain=custom-ok.example.org", nil)
	rOK.RemoteAddr = "127.0.0.1:9999"
	rec = httptest.NewRecorder()
	verifyH.ServeHTTP(rec, rOK)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 verified custom domain, got %d", rec.Code)
	}

	// Tunnel handlers: invalid sub, claimed sub, respond method/err, close, list
	tpH := RequireAPIAuth(database, "", TunnelPollHandler(v4))
	rec = httptest.NewRecorder()
	tpH.ServeHTTP(rec, req(http.MethodGet, "/?subdomain=bad!", ""))
	rec = httptest.NewRecorder()
	tpH.ServeHTTP(rec, req(http.MethodGet, "/?subdomain=v4w5-dyn", ""))
	trH := RequireAPIAuth(database, "", TunnelRespondHandler(v4))
	rec = httptest.NewRecorder()
	trH.ServeHTTP(rec, req(http.MethodGet, "/?subdomain=my-tun", ""))
	rec = httptest.NewRecorder()
	trH.ServeHTTP(rec, req(http.MethodPost, "/?subdomain=my-tun", "{}"))
	tcH := RequireAPIAuth(database, "", TunnelCloseHandler(v4))
	rec = httptest.NewRecorder()
	tcH.ServeHTTP(rec, req(http.MethodPost, "/?subdomain=my-tun", ""))
	tlH := RequireAPIAuth(database, "", TunnelListHandler(v4))
	rec = httptest.NewRecorder()
	tlH.ServeHTTP(rec, req(http.MethodGet, "/", ""))

	// splitAllowlist
	if got := splitAllowlist("a.com, b.com;c.com\nd.com"); len(got) != 4 {
		t.Fatalf("expected 4 allowlist entries, got %v", got)
	}

	// GitHub Status/Disconnect/Repos/Branches/Webhook error branches
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/user/repos"):
			_ = json.NewEncoder(w).Encode([]map[string]any{{"full_name": "org/r1", "default_branch": "main"}})
		case strings.Contains(r.URL.Path, "/branches"):
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "main"}})
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer ghSrv.Close()
	gh := ghclient.NewClient("cid", "csec", "https://geohost.site/cb")
	gh.APIBaseURL = ghSrv.URL
	gh.OAuthTokenURL = ghSrv.URL + "/tok"
	ghDeps := GitHubDeps{DB: database, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: gh, Deployer: apiDeps.Deployer}

	// Unlinked repos/branches -> 401/400
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubStatusHandler(ghDeps)).ServeHTTP(rec, req(http.MethodPost, "/", ""))
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubReposHandler(ghDeps)).ServeHTTP(rec, req(http.MethodGet, "/", ""))
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubBranchesHandler(ghDeps)).ServeHTTP(rec, req(http.MethodGet, "/?repo=org/r1", ""))

	// Link token and call status/repos/branches/disconnect
	tokEnc, _ := apiDeps.Box.Encrypt("gh-tok-123")
	_ = database.LinkGitHubAccount(uid, "gh-777", "octo", tokEnc)
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubStatusHandler(ghDeps)).ServeHTTP(rec, req(http.MethodGet, "/", ""))
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubReposHandler(ghDeps)).ServeHTTP(rec, req(http.MethodGet, "/", ""))
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubReposHandler(ghDeps)).ServeHTTP(rec, req(http.MethodPost, "/", ""))
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubBranchesHandler(ghDeps)).ServeHTTP(rec, req(http.MethodGet, "/?repo=bad", ""))
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubBranchesHandler(ghDeps)).ServeHTTP(rec, req(http.MethodGet, "/?repo=org/r1", ""))
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubDisconnectHandler(ghDeps)).ServeHTTP(rec, req(http.MethodGet, "/", ""))
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", GitHubDisconnectHandler(ghDeps)).ServeHTTP(rec, req(http.MethodPost, "/", ""))

	// Per-project webhook errors (no secret, bad sig, bad json, auto_deploy off, branch ignored)
	whH := GitHubWebhookHandler(ghDeps)
	rec = httptest.NewRecorder()
	whH.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/webhooks/github/"+strconv.FormatInt(dynID, 10), strings.NewReader(`{}`)))
	wsEnc, _ := apiDeps.Box.Encrypt("proj-wh-sec")
	_ = database.SetProjectWebhook(dynID, wsEnc, 123)
	sendW := func(body, sig string) {
		r := httptest.NewRequest(http.MethodPost, "/webhooks/github/"+strconv.FormatInt(dynID, 10), strings.NewReader(body))
		r.Header.Set("X-GitHub-Event", "push")
		r.Header.Set("X-Hub-Signature-256", sig)
		w := httptest.NewRecorder()
		whH.ServeHTTP(w, r)
	}
	sendW(`{}`, "sha256=bad")
	sendW(`{bad`, signGH("proj-wh-sec", `{bad`))
	sendW(`{"ref":"refs/heads/main"}`, signGH("proj-wh-sec", `{"ref":"refs/heads/main"}`))
	_, _ = database.Conn().Exec(`UPDATE projects SET auto_deploy = 1 WHERE id = ?`, dynID)
	sendW(`{"ref":"refs/heads/other"}`, signGH("proj-wh-sec", `{"ref":"refs/heads/other"}`))

	// Global webhook secret missing & bad JSON
	ghNoSec := ghDeps
	cfgCopy := *apiDeps.Cfg
	cfgCopy.GitHubWebhookSecret = ""
	ghNoSec.Cfg = &cfgCopy
	rec = httptest.NewRecorder()
	GitHubWebhookHandler(ghNoSec).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(`{}`)))
	rec = httptest.NewRecorder()
	rBadG := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(`{bad`))
	rBadG.Header.Set("X-GitHub-Event", "push")
	rBadG.Header.Set("X-Hub-Signature-256", signGH(apiDeps.Cfg.GitHubWebhookSecret, `{bad`))
	whH.ServeHTTP(rec, rBadG)

	// AdminBackup handlers (list, download, replicate)
	bdir := filepath.Join(apiDeps.Cfg.DataDir, "backups")
	_ = os.MkdirAll(bdir, 0o700)
	_ = os.WriteFile(filepath.Join(bdir, "geohost-20261227T000000Z.db.gz"), []byte("gz"), 0o600)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer s3Srv.Close()
	bDeps := BackupDeps{
		BackupDir:    bdir,
		BackupSecret: "sec",
		S3:           backup.S3Config{Endpoint: s3Srv.URL, Bucket: "b", Region: "auto", AccessKey: "a", SecretKey: "s"},
	}
	rec = httptest.NewRecorder()
	AdminBackupsListHandler(bDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	rec = httptest.NewRecorder()
	AdminBackupsListHandler(bDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	rec = httptest.NewRecorder()
	AdminBackupDownloadHandler(bDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	rec = httptest.NewRecorder()
	AdminBackupDownloadHandler(bDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?name=../evil", nil))
	rec = httptest.NewRecorder()
	AdminBackupDownloadHandler(bDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?name=geohost-2099-01-01-000000.db.gz", nil))
	rec = httptest.NewRecorder()
	AdminBackupDownloadHandler(bDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?name=latest", nil))
	rec = httptest.NewRecorder()
	AdminBackupReplicateHandler(bDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	rec = httptest.NewRecorder()
	AdminBackupReplicateHandler(BackupDeps{BackupDir: bdir}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	rec = httptest.NewRecorder()
	AdminBackupReplicateHandler(bDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
}

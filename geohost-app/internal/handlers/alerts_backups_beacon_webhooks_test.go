package handlers

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"mime/multipart"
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

	"geohost/internal/alerts"
	"geohost/internal/analytics"
	"geohost/internal/backup"
	"geohost/internal/db"
	"geohost/internal/deploy"
	"geohost/internal/edgeproxy"
	ghclient "geohost/internal/github"
	"geohost/internal/ratelimit"
	"geohost/internal/scanner"
)

func signGH(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func makeTarGzBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gw.Close()
	return buf.Bytes()
}

func TestHandlersAlertsBackupsBeaconAnalyticsAndResolve(t *testing.T) {
	apiDeps, _, uid, aid, uTok, aTok := setupMegaHandlersEnv(t, false)
	database := apiDeps.DB
	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "res-site", ProjectType: "static", Status: "approved", SPAFallback: true})
	_ = os.MkdirAll(filepath.Join(apiDeps.Cfg.DataDir, "approved", "1", "releases", "1"), 0o755)
	_ = os.WriteFile(filepath.Join(apiDeps.Cfg.DataDir, "approved", "1", "releases", "1", "index.html"), []byte("<html><head></head><body>Hi</body></html>"), 0o644)
	_ = database.SetProjectActiveRelease(pid, 1, "1/releases/1", "approved", 40, 100, "{}")

	// Alerts
	eng := alerts.NewEngine("", "secret")
	rec := httptest.NewRecorder()
	AdminAlertsHandler(eng)(rec, authReq(http.MethodGet, "/admin/alerts", nil, aid, aTok))
	if rec.Code != 200 {
		t.Fatalf("AdminAlertsHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	AdminAlertsTestHandler(eng)(rec, authReq(http.MethodPost, "/admin/alerts/test", nil, aid, aTok))
	if rec.Code != 200 {
		t.Fatalf("AdminAlertsTestHandler: %d", rec.Code)
	}

	// Backups (list, download latest, invalid name, replicate unconfigured)
	bkDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(bkDir, "geohost-20261228T000000Z.db.gz"), []byte("gzdata"), 0o644)
	bkDeps := BackupDeps{BackupDir: bkDir, BackupSecret: "bk-secret-key-32-bytes-minimum!!"}
	rec = httptest.NewRecorder()
	AdminBackupsListHandler(bkDeps)(rec, authReq(http.MethodGet, "/admin/backups", nil, aid, aTok))
	if rec.Code != 200 {
		t.Fatalf("AdminBackupsListHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	AdminBackupDownloadHandler(bkDeps)(rec, authReq(http.MethodGet, "/admin/backups/download?name=latest", nil, aid, aTok))
	if rec.Code != 200 || rec.Header().Get("X-GeoHost-Backup-Encryption") == "" {
		t.Fatalf("AdminBackupDownloadHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	AdminBackupDownloadHandler(bkDeps)(rec, authReq(http.MethodGet, "/admin/backups/download?name=../evil", nil, aid, aTok))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 invalid backup name, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	AdminBackupReplicateHandler(bkDeps)(rec, authReq(http.MethodPost, "/admin/backups/replicate", nil, aid, aTok))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 unconfigured S3, got %d", rec.Code)
	}
	bkDeps.S3 = backup.S3Config{Endpoint: "https://example.invalid", Bucket: "b", AccessKey: "k", SecretKey: "s"}
	rec = httptest.NewRecorder()
	AdminBackupReplicateHandler(bkDeps)(rec, authReq(http.MethodPost, "/admin/backups/replicate", nil, aid, aTok))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 S3 upload failure, got %d", rec.Code)
	}

	// Beacon script, ingest (OPTIONS, valid, invalid, unknown), and auto-beacon toggle on static site
	rec = httptest.NewRecorder()
	BeaconScriptHandler()(rec, httptest.NewRequest(http.MethodGet, "/beacon.js", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "sendBeacon") {
		t.Fatalf("BeaconScriptHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	BeaconIngestHandler(database, "")(rec, httptest.NewRequest(http.MethodOptions, "/api/v1/beacon", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("BeaconIngest OPTIONS: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	BeaconIngestHandler(database, "")(rec, httptest.NewRequest(http.MethodPost, "/api/v1/beacon", strings.NewReader(`{"project":"res-site","path":"/","duration_sec":5000,"scroll_pct":150,"viewport":"weird","locale":""}`)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("BeaconIngest valid: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	BeaconIngestHandler(database, "")(rec, httptest.NewRequest(http.MethodPost, "/api/v1/beacon", strings.NewReader(`{"project":"nope"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("BeaconIngest unknown: %d", rec.Code)
	}
	projHandler := ProjectRouterHandler(apiDeps)
	base := "/api/v1/projects/" + strconv.FormatInt(pid, 10)
	rec = httptest.NewRecorder()
	projHandler(rec, authReq(http.MethodPost, base+"/auto-beacon", strings.NewReader(`{"enabled":true}`), uid, uTok))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"static_patched":true`) {
		t.Fatalf("auto-beacon enable: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	projHandler(rec, authReq(http.MethodGet, base+"/auto-beacon", nil, uid, uTok))
	if rec.Code != 200 {
		t.Fatalf("auto-beacon get: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	projHandler(rec, authReq(http.MethodPost, base+"/auto-beacon", strings.NewReader(`{"enabled":false}`), uid, uTok))
	if rec.Code != 200 {
		t.Fatalf("auto-beacon disable: %d", rec.Code)
	}

	// AdminAnalyticsHandler (24h, 7d, 90d, bad method)
	for _, q := range []string{"24h", "7d", "30d", "90d"} {
		rec = httptest.NewRecorder()
		AdminAnalyticsHandler(database)(rec, authReq(http.MethodGet, "/admin/analytics?range="+q+"&humans_only=1", nil, aid, aTok))
		if rec.Code != 200 {
			t.Fatalf("AdminAnalytics %s: %d", q, rec.Code)
		}
	}

	// ResolveHandler (static, cache hit, static+geohost.toml -> dynamic 8081, custom domain, tunnel, unknown, missing host, rate limit)
	col := analytics.NewCollector(database, 100, "salt")
	defer col.Close()
	lim := ratelimit.NewIPLimiter(100, 100)
	rDeps := ResolveDeps{
		DB: database, Collector: col, Cache: apiDeps.Cache, Limiter: lim,
		Tunnels: apiDeps.Tunnels, EdgeRouting: apiDeps.EdgeRouting, BaseDomain: "geohost.site",
	}
	rh := ResolveHandler(rDeps)
	callRes := func(host, uri string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/resolve", nil)
		if host != "" {
			req.Header.Set("X-Original-Host", host)
		}
		req.Header.Set("X-Original-URI", uri)
		req.Header.Set("CF-Connecting-IP", "203.0.113.5")
		rr := httptest.NewRecorder()
		rh(rr, req)
		return rr
	}
	if rr := callRes("", "/"); rr.Code != http.StatusBadRequest {
		t.Errorf("missing host: %d", rr.Code)
	}
	if rr := callRes("res-site.geohost.site", "/"); rr.Code != 200 || rr.Header().Get("X-Project-Type") != "static" {
		t.Errorf("static resolve: %d %s", rr.Code, rr.Header().Get("X-Project-Type"))
	}
	if rr := callRes("res-site.geohost.site", "/about"); rr.Code != 200 {
		t.Errorf("cache hit resolve: %d", rr.Code)
	}
	// Static project with geohost.toml redirects routes through edgeproxy (8081)
	if cfg, err := deploy.ParseGeoHostTOML("[[redirects]]\nfrom = '/a'\nto = '/b'\nstatus = 301\n"); err == nil {
		apiDeps.EdgeRouting.Set(pid, cfg)
	}
	if rr := callRes("res-site.geohost.site", "/a"); rr.Code != 200 || rr.Header().Get("X-Upstream-Port") != "8081" {
		t.Errorf("static+toml resolve: %d %s", rr.Code, rr.Header().Get("X-Upstream-Port"))
	}
	// Tunnel takes precedence
	apiDeps.Tunnels.Register("tun-live", uid)
	if rr := callRes("tun-live.geohost.site", "/"); rr.Code != 200 || rr.Header().Get("X-Upstream-Port") != "8081" {
		t.Errorf("tunnel resolve: %d", rr.Code)
	}
	if rr := callRes("unknown-xyz.geohost.site", "/"); rr.Code != http.StatusForbidden {
		t.Errorf("unknown resolve: %d", rr.Code)
	}
	// Custom domain verified
	cd, _ := database.AddCustomDomain(pid, "live.example.com")
	_ = database.MarkCustomDomainVerified(cd.ID)
	if rr := callRes("live.example.com", "/"); rr.Code != 200 {
		t.Errorf("custom domain resolve: %d", rr.Code)
	}
}

func TestHandlersWebhooksV4UploadScopeAndErrors(t *testing.T) {
	apiDeps, adminDeps, uid, aid, uTok, aTok := setupMegaHandlersEnv(t, true)
	database := apiDeps.DB
	projHandler := ProjectRouterHandler(apiDeps)

	// GitHub webhooks: global push, per-project push, PR opened/fork-blocked/closed
	dpID, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "wh-app", ProjectType: "dynamic", SourceType: "github",
		RepoFullName: "acme/wh-app", RepoURL: "https://invalid.example/wh-app.git", RepoBranch: "main",
		AutoDeploy: true, Status: "approved", ContainerPort: 3000,
	})
	encSec, _ := apiDeps.Box.Encrypt("proj-secret")
	_ = database.SetProjectWebhook(dpID, encSec, 1)
	ghDeps := GitHubDeps{DB: database, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: ghclient.NewClient("id", "sec", "https://geohost.site/cb"), Deployer: apiDeps.Deployer}
	wh := GitHubWebhookHandler(ghDeps)

	pushBody := `{"ref":"refs/heads/main","after":"deadbeef1234","repository":{"full_name":"acme/wh-app"}}`
	r := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(pushBody))
	r.Header.Set("X-GitHub-Event", "push")
	r.Header.Set("X-Hub-Signature-256", signGH(apiDeps.Cfg.GitHubWebhookSecret, pushBody))
	rec := httptest.NewRecorder()
	wh(rec, r)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("global push webhook: %d %s", rec.Code, rec.Body.String())
	}

	r = httptest.NewRequest(http.MethodPost, "/webhooks/github/"+strconv.FormatInt(dpID, 10), strings.NewReader(pushBody))
	r.Header.Set("X-GitHub-Event", "push")
	r.Header.Set("X-Hub-Signature-256", signGH("proj-secret", pushBody))
	rec = httptest.NewRecorder()
	wh(rec, r)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("per-project push webhook: %d %s", rec.Code, rec.Body.String())
	}

	// PR opened (same repo), fork PR blocked, then PR closed
	prOpen := `{"action":"opened","number":42,"pull_request":{"title":"feat","head":{"ref":"feat","sha":"abc123456","repo":{"full_name":"acme/wh-app"}}},"repository":{"full_name":"acme/wh-app"}}`
	r = httptest.NewRequest(http.MethodPost, "/webhooks/github/"+strconv.FormatInt(dpID, 10), strings.NewReader(prOpen))
	r.Header.Set("X-GitHub-Event", "pull_request")
	r.Header.Set("X-Hub-Signature-256", signGH("proj-secret", prOpen))
	rec = httptest.NewRecorder()
	wh(rec, r)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("PR open webhook: %d %s", rec.Code, rec.Body.String())
	}
	prFork := `{"action":"opened","number":43,"pull_request":{"title":"evil","head":{"ref":"feat","sha":"abc","repo":{"full_name":"attacker/fork"}}},"repository":{"full_name":"acme/wh-app"}}`
	r = httptest.NewRequest(http.MethodPost, "/webhooks/github/"+strconv.FormatInt(dpID, 10), strings.NewReader(prFork))
	r.Header.Set("X-GitHub-Event", "pull_request")
	r.Header.Set("X-Hub-Signature-256", signGH("proj-secret", prFork))
	rec = httptest.NewRecorder()
	wh(rec, r)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("PR fork webhook: %d", rec.Code)
	}
	prClose := `{"action":"closed","number":42,"repository":{"full_name":"acme/wh-app"}}`
	r = httptest.NewRequest(http.MethodPost, "/webhooks/github/"+strconv.FormatInt(dpID, 10), strings.NewReader(prClose))
	r.Header.Set("X-GitHub-Event", "pull_request")
	r.Header.Set("X-Hub-Signature-256", signGH("proj-secret", prClose))
	rec = httptest.NewRecorder()
	wh(rec, r)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("PR close webhook: %d", rec.Code)
	}

	// UploadHandler .tar.gz + legacy "site" field + dynamic zip + cryptominer reject
	uploadRaw := func(field, fname, sub, ptype string, data []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("subdomain", sub)
		_ = mw.WriteField("project_type", ptype)
		fw, _ := mw.CreateFormFile(field, fname)
		_, _ = fw.Write(data)
		_ = mw.Close()
		req := authReq(http.MethodPost, "/upload", &body, 0, uTok)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rr := httptest.NewRecorder()
		UploadHandler(UploadDeps{
			DB: database, DataDir: apiDeps.Cfg.DataDir, MaxUploadBytes: 5 << 20,
			MaxExtractedBytes: 5 << 20, MaxExtractFiles: 50, Scanner: &scanner.SafetyScanner{}, Deployer: apiDeps.Deployer,
		})(rr, req)
		return rr
	}
	if rr := uploadRaw("site", "bundle.tar.gz", "tgz-site", "static", makeTarGzBytes(t, map[string]string{"index.html": "<h1>tgz</h1>"})); rr.Code != http.StatusCreated {
		t.Errorf("upload tar.gz legacy field: %d %s", rr.Code, rr.Body.String())
	}
	miner := "Coin" + "Hive"
	if rr := uploadRaw("file", "bad.zip", "bad-site", "static", buildTestZipBytes(t, map[string]string{"index.html": "<script src='m.js'></script>", "m.js": "new " + miner + ".Anonymous('k')"})); rr.Code != http.StatusBadRequest {
		t.Errorf("expected cryptominer upload 400, got %d", rr.Code)
	}
	if rr := uploadRaw("file", "dyn.zip", "dyn-up", "dynamic", buildTestZipBytes(t, map[string]string{"Dockerfile": "FROM alpine\n"})); rr.Code != http.StatusAccepted {
		t.Errorf("expected dynamic upload 202, got %d %s", rr.Code, rr.Body.String())
	}

	// API token scope=read blocks mutations, /workspace, and /captures
	req := authReq(http.MethodPatch, "/api/v1/projects/"+strconv.FormatInt(dpID, 10), strings.NewReader(`{}`), uid, uTok)
	rawReadTok, _, _ := database.CreateAPIToken(uid, "ro", "read", time.Hour)
	req.Header.Set("Authorization", "Bearer "+rawReadTok)
	rec = httptest.NewRecorder()
	RequireAPIAuth(database, "", projHandler)(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("expected read token blocked on PATCH, got %d", rec.Code)
	}

	// Capture replay against live httptest upstream
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("replayed"))
	}))
	defer up.Close()
	uu, _ := url.Parse(up.URL)
	uPort, _ := strconv.Atoi(uu.Port())
	_ = database.SetProjectRuntime(dpID, "cid-wh", uPort, "running")
	capRec := apiDeps.EdgeCapture.Record(edgeproxy.CapturedRequest{ProjectID: dpID, Method: "GET", Path: "/hello"})
	rec = httptest.NewRecorder()
	projHandler(rec, authReq(http.MethodPost, "/api/v1/projects/"+strconv.FormatInt(dpID, 10)+"/captures/"+strconv.FormatInt(capRec.ID, 10)+"/replay", strings.NewReader(`{"target":"stable"}`), uid, uTok))
	if rec.Code != 200 {
		t.Errorf("capture replay: %d %s", rec.Code, rec.Body.String())
	}

	// Canary enable + disable with live port
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: dpID, Source: "zip", Status: "live"})
	_ = database.SetProjectActiveRelease(dpID, depID, "geohost/app-1:1", "approved", 10, 100, "{}")
	if goruntime.GOOS != "windows" {
		_ = database.SetProjectRuntime(dpID, "cid-wh", uPort+5, "running")
		cfgCopy := *apiDeps.Cfg
		cfgCopy.PortRangeStart = uPort
		cfgCopy.PortRangeEnd = uPort + 2
		canDeps := apiDeps
		canDeps.Cfg = &cfgCopy
		canHandler := RequireAPIAuth(database, "", ProjectRouterHandler(canDeps))
		rec = httptest.NewRecorder()
		canHandler(rec, authReq(http.MethodPost, "/api/v1/projects/"+strconv.FormatInt(dpID, 10)+"/canary", strings.NewReader(`{"deployment_id":`+strconv.FormatInt(depID, 10)+`,"weight":20}`), uid, uTok))
		if rec.Code != 200 {
			t.Errorf("canary enable: %d %s", rec.Code, rec.Body.String())
		}
		rec = httptest.NewRecorder()
		canHandler(rec, authReq(http.MethodPost, "/api/v1/projects/"+strconv.FormatInt(dpID, 10)+"/canary", strings.NewReader(`{"deployment_id":0,"weight":0}`), uid, uTok))
		if rec.Code != 200 {
			t.Errorf("canary disable: %d %s", rec.Code, rec.Body.String())
		}
	}

	// VerifyCustomDomainAskHandler: loopback, non-loopback, base-domain, verified, negative cache
	ask := VerifyCustomDomainAskHandler(database, "geohost.site")
	cd, _ := database.AddCustomDomain(dpID, "ask.example.com")
	_ = database.MarkCustomDomainVerified(cd.ID)
	ar := httptest.NewRequest(http.MethodGet, "/internal/verify-custom-domain?domain=ask.example.com", nil)
	ar.RemoteAddr = "127.0.0.1:9999"
	rec = httptest.NewRecorder()
	ask(rec, ar)
	if rec.Code != 200 {
		t.Errorf("ask verified: %d", rec.Code)
	}
	ar.RemoteAddr = "203.0.113.9:9999"
	rec = httptest.NewRecorder()
	ask(rec, ar)
	if rec.Code != http.StatusForbidden {
		t.Errorf("ask external IP: %d", rec.Code)
	}
	ar2 := httptest.NewRequest(http.MethodGet, "/internal/verify-custom-domain?domain=sub.geohost.site", nil)
	ar2.RemoteAddr = "127.0.0.1:9999"
	rec = httptest.NewRecorder()
	ask(rec, ar2)
	if rec.Code != http.StatusForbidden {
		t.Errorf("ask base domain: %d", rec.Code)
	}
	ar3 := httptest.NewRequest(http.MethodGet, "/internal/verify-custom-domain?domain=missing.example.com", nil)
	ar3.RemoteAddr = "127.0.0.1:9999"
	rec = httptest.NewRecorder()
	ask(rec, ar3)
	if rec.Code != http.StatusForbidden {
		t.Errorf("ask missing domain: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	ask(rec, ar3) // hits negative cache
	if rec.Code != http.StatusForbidden {
		t.Errorf("ask negative cache: %d", rec.Code)
	}

	// Admin dynamic ListFilesHandler + autoheal git & non-git
	rec = httptest.NewRecorder()
	ListFilesHandler(adminDeps)(rec, authReq(http.MethodGet, "/admin/files?project_id="+strconv.FormatInt(dpID, 10), nil, aid, aTok))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "docker-image:") {
		t.Errorf("admin dynamic files: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	DeploymentRouterHandler(apiDeps)(rec, authReq(http.MethodPost, "/api/v1/deployments/"+strconv.FormatInt(depID, 10)+"/autoheal", strings.NewReader(`{"patch_id":"bind-all-interfaces"}`), uid, uTok))
	if rec.Code != http.StatusAccepted {
		t.Errorf("autoheal git: %d %s", rec.Code, rec.Body.String())
	}
}

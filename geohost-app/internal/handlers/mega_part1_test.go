package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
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

	"geohost/internal/breaker"
	"geohost/internal/cache"
	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/deploy"
	"geohost/internal/edgeproxy"
	ghclient "geohost/internal/github"
	"geohost/internal/runtime"
	"geohost/internal/scanner"
)

func installFakeCLIsForHandlers(t *testing.T) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		return
	}
	binDir := t.TempDir()
	dockerScript := `#!/bin/sh
if [ "$1" = "info" ]; then echo '{"runsc":{}}'; exit 0; fi
if [ "$1" = "buildx" ]; then echo 'buildx v0.18'; exit 0; fi
if [ "$1" = "network" ]; then exit 0; fi
if [ "$1" = "build" ]; then echo 'built ok'; exit 0; fi
if [ "$1" = "run" ]; then echo 'hnd1234567890'; exit 0; fi
if [ "$1" = "rm" ] || [ "$1" = "stop" ] || [ "$1" = "start" ] || [ "$1" = "restart" ] || [ "$1" = "pause" ] || [ "$1" = "unpause" ] || [ "$1" = "container" ] || [ "$1" = "image" ] || [ "$1" = "builder" ] || [ "$1" = "rmi" ]; then exit 0; fi
if [ "$1" = "logs" ]; then echo 'server started'; exit 0; fi
if [ "$1" = "ps" ] || [ "$1" = "images" ]; then printf "aaa\nbbb\n"; exit 0; fi
if [ "$1" = "inspect" ]; then echo '172.18.0.5'; exit 0; fi
if [ "$1" = "exec" ]; then
  if echo "$@" | grep -q "pg_database_size"; then printf "app|4096\npr_1|4096\n"; exit 0; fi
  if echo "$@" | grep -q "pg_dump"; then echo "-- sql"; exit 0; fi
  if echo "$@" | grep -q "psql"; then cat >/dev/null; exit 0; fi
  echo "ok"
  exit 0
fi
exit 0
`
	systemctlScript := "#!/bin/sh\necho active\nexit 0\n"
	for name, body := range map[string]string{"docker": dockerScript, "systemctl": systemctlScript} {
		_ = os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o755)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
}

func setupMegaHandlersEnv(t *testing.T, withDocker bool) (APIv1Deps, AdminDeps, int64, int64, string, string) {
	t.Helper()
	if withDocker {
		installFakeCLIsForHandlers(t)
	}
	dataDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dataDir, "quarantine"), 0o755)
	_ = os.MkdirAll(filepath.Join(dataDir, "approved"), 0o755)
	database, err := db.Open(filepath.Join(dataDir, "mega.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	t.Cleanup(func() {
		// Drain background DeployFromGitAsync / DeployDynamicAsync goroutines before DB close and TempDir cleanup.
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var active int
			if err := database.Conn().QueryRow(`SELECT COUNT(*) FROM deployments WHERE status IN ('queued','building')`).Scan(&active); err != nil || active == 0 {
				break
			}
			time.Sleep(40 * time.Millisecond)
		}
		time.Sleep(80 * time.Millisecond)
	})

	box, _ := gecrypto.NewSecretBox([]byte(strings.Repeat("x", 32)))
	cfg := &config.Config{
		DataDir:             dataDir,
		BaseDomain:          "geohost.site",
		PublicURL:           "https://geohost.site",
		EncryptionKey:       []byte(strings.Repeat("k", 32)),
		MaxUploadBytes:      10 * 1024 * 1024,
		MaxExtractedBytes:   20 * 1024 * 1024,
		MaxExtractFiles:     200,
		MaxProjectsPerUser:  20,
		MaxEnvVarsPerProj:   50,
		MaxDomainsPerProj:   5,
		PortRangeStart:      16000,
		PortRangeEnd:        16050,
		BuildTimeout:        10 * time.Second,
		GitHubWebhookSecret: "gh-secret",
	}
	rt := runtime.NewManager(runtime.Config{Enabled: withDocker && goruntime.GOOS != "windows", ResolvConfPath: filepath.Join(dataDir, "resolv.conf")})
	lru := cache.NewLRUCache(100)
	depMgr := deploy.NewManager(database, cfg, box, lru, &scanner.SafetyScanner{}, rt, nil)

	uid, _ := database.CreatePasswordUser("u@example.com", "StrongPass99", "User")
	aid, _ := database.CreatePasswordUser("a@example.com", "StrongPass99", "Admin")
	_, _ = database.Conn().Exec(`UPDATE users SET is_admin = 1 WHERE id = ?`, aid)
	uTok, _ := database.CreateSession(uid, time.Hour)
	aTok, _ := database.CreateSession(aid, time.Hour)

	apiDeps := APIv1Deps{
		DB:          database,
		Cfg:         cfg,
		Box:         box,
		Cache:       lru,
		Deployer:    depMgr,
		Runtime:     rt,
		Breaker:     breaker.NewManager(),
		Tunnels:     runtime.NewTunnelHub(),
		Debug:       runtime.NewDebugShellManager(rt),
		EdgeErrors:  edgeproxy.NewErrorRing(),
		EdgeAssets:  edgeproxy.NewAssetCache(),
		EdgeMetrics: edgeproxy.NewMetricsRing(),
		EdgeCanary:  edgeproxy.NewCanaryController(),
		EdgeCapture: edgeproxy.NewCaptureStore(),
		AutoBeacon:  edgeproxy.NewAutoBeaconStore(),
		EdgeRouting: edgeproxy.NewRoutingStore(),
		DNSPin:      runtime.NewDNSPinGuard(),
		Snapshots:   runtime.NewSnapshotManager(dataDir),
	}
	adminDeps := AdminDeps{DB: database, DataDir: dataDir, Cache: lru, Runtime: rt}
	return apiDeps, adminDeps, uid, aid, uTok, aTok
}

func authReq(method, target string, body io.Reader, uid int64, cookieVal string) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Host = "geohost.site"
	req.Header.Set("Origin", "https://geohost.site")
	if cookieVal != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieVal})
	}
	if uid > 0 {
		req = req.WithContext(context.WithValue(req.Context(), userContextKey, uid))
	}
	return req
}

func buildTestZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for k, v := range files {
		w, err := zw.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(v))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func TestHandlersAuthGoogleUserAndAdminLifecycle(t *testing.T) {
	apiDeps, adminDeps, uid, aid, uTok, aTok := setupMegaHandlersEnv(t, true)
	database := apiDeps.DB

	// Register / Login / AdminLogin / Logout / Me
	rec := httptest.NewRecorder()
	RegisterHandler(database)(rec, authReq(http.MethodPost, "/register", strings.NewReader(`{"email":"new@example.com","password":"StrongPassword1","display_name":"New"}`), 0, ""))
	if rec.Code != http.StatusCreated {
		t.Fatalf("RegisterHandler: %d %s", rec.Code, rec.Body.String())
	}
	// Duplicate email -> 409
	rec = httptest.NewRecorder()
	RegisterHandler(database)(rec, authReq(http.MethodPost, "/register", strings.NewReader(`{"email":"new@example.com","password":"StrongPassword1"}`), 0, ""))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate register, got %d", rec.Code)
	}
	// Valid & invalid Login
	rec = httptest.NewRecorder()
	LoginHandler(database)(rec, authReq(http.MethodPost, "/login", strings.NewReader(`{"email":"u@example.com","password":"StrongPass99"}`), 0, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("LoginHandler valid: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	LoginHandler(database)(rec, authReq(http.MethodPost, "/login", strings.NewReader(`{"email":"u@example.com","password":"wrong"}`), 0, ""))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("LoginHandler invalid: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	AdminLoginHandler(database)(rec, authReq(http.MethodPost, "/admin/login", strings.NewReader(`{"email":"a@example.com","password":"StrongPass99"}`), 0, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("AdminLoginHandler valid: %d", rec.Code)
	}
	// MeHandler & LogoutHandler
	rec = httptest.NewRecorder()
	MeHandler(database)(rec, authReq(http.MethodGet, "/me", nil, 0, uTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("MeHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	LogoutHandler(database)(rec, authReq(http.MethodPost, "/logout", nil, 0, uTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("LogoutHandler: %d", rec.Code)
	}
	// Re-create user session after logout
	uTok, _ = database.CreateSession(uid, time.Hour)

	// GoogleLoginHandler fail-closed + validation
	rec = httptest.NewRecorder()
	GoogleLoginHandler(database, "")(rec, authReq(http.MethodPost, "/auth/google", strings.NewReader(`{}`), 0, ""))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 unconfigured google, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	GoogleLoginHandler(database, "client-id")(rec, authReq(http.MethodPost, "/auth/google", strings.NewReader(`{"credential":""}`), 0, ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 empty credential, got %d", rec.Code)
	}

	// UploadHandler static zip + dynamic zip
	uploadZip := func(sub, ptype string, files map[string]string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("subdomain", sub)
		_ = mw.WriteField("project_type", ptype)
		fw, _ := mw.CreateFormFile("file", sub+".zip")
		_, _ = fw.Write(buildTestZipBytes(t, files))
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
	rr := uploadZip("up-static", "static", map[string]string{"index.html": "<h1>hello</h1>"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("UploadHandler static: %d %s", rr.Code, rr.Body.String())
	}
	rr = uploadZip("up-static", "static", map[string]string{"index.html": "<h1>dup</h1>"})
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate subdomain, got %d", rr.Code)
	}

	// User handlers (MyProjects, PublicProjects, Visibility, Analytics)
	proj, _ := database.GetProjectBySubdomain("up-static")
	rec = httptest.NewRecorder()
	MyProjectsHandler(database)(rec, authReq(http.MethodGet, "/my", nil, uid, uTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("MyProjectsHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	PublicProjectsHandler(database)(rec, httptest.NewRequest(http.MethodGet, "/public", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("PublicProjectsHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	SetProjectVisibilityHandler(database)(rec, authReq(http.MethodPost, "/vis", strings.NewReader(`{"project_id":`+strconv.FormatInt(proj.ID, 10)+`,"is_public":false}`), uid, uTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("SetProjectVisibilityHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	AnalyticsHandler(database)(rec, authReq(http.MethodGet, "/analytics?project_id="+strconv.FormatInt(proj.ID, 10)+"&range=24h&humans_only=1", nil, uid, uTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("AnalyticsHandler: %d", rec.Code)
	}

	// Admin handlers (List, Files, Preview, Suspend, Unsuspend, Reject, Delete, AuditLogs, DynamicInspect, SystemHealth, DockerPrune)
	rec = httptest.NewRecorder()
	ListProjectsHandler(adminDeps)(rec, authReq(http.MethodGet, "/admin/projects?status=approved", nil, aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("ListProjectsHandler: %d", rec.Code)
	}
	pidStr := strconv.FormatInt(proj.ID, 10)
	rec = httptest.NewRecorder()
	ListFilesHandler(adminDeps)(rec, authReq(http.MethodGet, "/admin/files?project_id="+pidStr, nil, aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("ListFilesHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	PreviewFileHandler(adminDeps)(rec, authReq(http.MethodGet, "/admin/preview?project_id="+pidStr+"&path=index.html", nil, aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("PreviewFileHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	PreviewFileHandler(adminDeps)(rec, authReq(http.MethodGet, "/admin/preview?project_id="+pidStr+"&path=../../etc/passwd", nil, aid, aTok))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 traversal, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	SuspendHandler(adminDeps)(rec, authReq(http.MethodPost, "/admin/suspend", strings.NewReader(`{"project_id":`+pidStr+`}`), aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("SuspendHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	UnsuspendHandler(adminDeps)(rec, authReq(http.MethodPost, "/admin/unsuspend", strings.NewReader(`{"project_id":`+pidStr+`}`), aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("UnsuspendHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	RejectHandler(adminDeps)(rec, authReq(http.MethodPost, "/admin/reject", strings.NewReader(`{"project_id":`+pidStr+`,"reason":"test"}`), aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("RejectHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	DeleteHandler(adminDeps)(rec, authReq(http.MethodPost, "/admin/delete", strings.NewReader(`{"project_id":`+pidStr+`}`), aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("DeleteHandler: %d", rec.Code)
	}
	// Approve pending project
	pendID, _ := database.CreatePendingProject("pend-adm", &uid, 80, "{}")
	_ = os.MkdirAll(filepath.Join(apiDeps.Cfg.DataDir, "quarantine", strconv.FormatInt(pendID, 10)), 0o755)
	rec = httptest.NewRecorder()
	ApproveHandler(adminDeps)(rec, authReq(http.MethodPost, "/admin/approve", strings.NewReader(`{"project_id":`+strconv.FormatInt(pendID, 10)+`}`), aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("ApproveHandler: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	ListAuditLogsHandler(adminDeps)(rec, authReq(http.MethodGet, "/admin/audit?limit=10", nil, aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("ListAuditLogsHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	SystemHealthHandler(adminDeps)(rec, authReq(http.MethodGet, "/admin/health", nil, aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("SystemHealthHandler: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	DockerPruneHandler(adminDeps)(rec, authReq(http.MethodPost, "/admin/docker/prune", nil, aid, aTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("DockerPruneHandler: %d", rec.Code)
	}
}

func TestHandlersAPIv1ProjectDeployTokensAndWorkspace(t *testing.T) {
	apiDeps, adminDeps, uid, _, uTok, _ := setupMegaHandlersEnv(t, true)
	database := apiDeps.DB
	projHandler := ProjectRouterHandler(apiDeps)
	depHandler := DeploymentRouterHandler(apiDeps)

	// Healthz & Capabilities
	rec := httptest.NewRecorder()
	HealthzHandler(database)(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("Healthz: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	CapabilitiesHandler(apiDeps)(rec, httptest.NewRequest(http.MethodGet, "/api/v1/capabilities", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("Capabilities: %d", rec.Code)
	}

	// DeployInlineHandler (static)
	rec = httptest.NewRecorder()
	DeployInlineHandler(apiDeps)(rec, authReq(http.MethodPost, "/api/v1/deploy/inline", strings.NewReader(`{
		"subdomain":"inline-site","project_type":"static",
		"files":[{"path":"index.html","content":"<h1>inline</h1>"}]
	}`), uid, uTok))
	if rec.Code != http.StatusCreated {
		t.Fatalf("DeployInlineHandler: %d %s", rec.Code, rec.Body.String())
	}

	// DeployFilesHandler (folder upload)
	var fb bytes.Buffer
	mw := multipart.NewWriter(&fb)
	_ = mw.WriteField("subdomain", "folder-site")
	_ = mw.WriteField("paths", "dist/index.html")
	fw, _ := mw.CreateFormFile("files", "index.html")
	_, _ = fw.Write([]byte("<h1>folder</h1>"))
	_ = mw.Close()
	freq := authReq(http.MethodPost, "/api/v1/deploy/files", &fb, uid, uTok)
	freq.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	DeployFilesHandler(apiDeps)(rec, freq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("DeployFilesHandler: %d %s", rec.Code, rec.Body.String())
	}

	// DeployGitHandler (validation + queued async)
	rec = httptest.NewRecorder()
	DeployGitHandler(apiDeps)(rec, authReq(http.MethodPost, "/api/v1/deploy/git", strings.NewReader(`{
		"subdomain":"git-site","project_type":"dynamic","repo_url":"https://invalid.example/repo.git","branch":"main",
		"env_vars":{"APP_KEY":"secret123"}
	}`), uid, uTok))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("DeployGitHandler: %d %s", rec.Code, rec.Body.String())
	}

	// InspectRepoHandler invalid URL
	rec = httptest.NewRecorder()
	InspectRepoHandler(apiDeps)(rec, authReq(http.MethodPost, "/api/v1/inspect", strings.NewReader(`{"repo_url":"http://127.0.0.1/bad"}`), uid, uTok))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("InspectRepoHandler SSRF: %d", rec.Code)
	}

	// ProjectsListHandler
	rec = httptest.NewRecorder()
	ProjectsListHandler(apiDeps)(rec, authReq(http.MethodGet, "/api/v1/projects", nil, uid, uTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("ProjectsListHandler: %d", rec.Code)
	}

	// Create a dynamic project with running upstream httptest server
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	su, _ := url.Parse(srv.URL)
	sPort, _ := strconv.Atoi(su.Port())

	dpID, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "dyn-api", ProjectType: "dynamic", Status: "approved", ContainerPort: 3000,
	})
	_ = database.SetProjectRuntime(dpID, "cid-dyn", sPort, "running")
	base := "/api/v1/projects/" + strconv.FormatInt(dpID, 10)

	// DynamicInspectHandler (admin)
	rec = httptest.NewRecorder()
	DynamicInspectHandler(adminDeps)(rec, authReq(http.MethodGet, "/admin/inspect?project_id="+strconv.FormatInt(dpID, 10)+"&live=1", nil, uid, uTok))
	if rec.Code != http.StatusOK {
		t.Fatalf("DynamicInspectHandler: %d", rec.Code)
	}

	// Exercise ProjectRouterHandler subroutes
	callProj := func(method, sub, body string) *httptest.ResponseRecorder {
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		rr := httptest.NewRecorder()
		projHandler(rr, authReq(method, base+sub, rdr, uid, uTok))
		return rr
	}
	for _, tc := range []struct {
		m, sub, body string
		want         int
	}{
		{http.MethodGet, "", "", 200},
		{http.MethodPatch, "", `{"repo_branch":"release"}`, 200},
		{http.MethodGet, "/deployments", "", 200},
		{http.MethodGet, "/metrics", "", 200},
		{http.MethodGet, "/canary-health", "", 200},
		{http.MethodGet, "/egress-audit", "", 200},
		{http.MethodPost, "/egress-check", `{"domain":"1.1.1.1"}`, 200},
		{http.MethodGet, "/errors", "", 200},
		{http.MethodDelete, "/errors", "", 200},
		{http.MethodGet, "/probe", "", 200},
		{http.MethodPost, "/probe", "", 200},
		{http.MethodGet, "/notifications", "", 200},
		{http.MethodPut, "/notifications", `{"webhook_url":"https://example.com/hook"}`, 200},
		{http.MethodDelete, "/notifications", "", 200},
		{http.MethodPost, "/webhook", "", 200},
		{http.MethodGet, "/env", "", 200},
		{http.MethodPost, "/env", `{"key":"MY_KEY","value":"val","scope":"build"}`, 200},
		{http.MethodPost, "/env", `{"bulk":"A=1\nB='2'\n# comment"}`, 200},
		{http.MethodPost, "/env", `{"values":{"C":"3"}}`, 200},
		{http.MethodGet, "/env/detected", "", 200},
		{http.MethodPost, "/env/rotate", `{"values":{"MY_KEY":"newval"},"redeploy":false}`, 200},
		{http.MethodDelete, "/env/MY_KEY", "", 200},
		{http.MethodGet, "/domains", "", 200},
		{http.MethodPost, "/domains", `{"domain":"my.example.com"}`, 201},
		{http.MethodPost, "/crons", `{"name":"hb","schedule":"* * * * *","path":"/ping","method":"GET"}`, 201},
		{http.MethodGet, "/crons", "", 200},
		{http.MethodGet, "/config", "", 200},
		{http.MethodPut, "/config", `{"raw":"[runtime]\nport = 3000\n"}`, 200},
		{http.MethodGet, "/systems", "", 200},
		{http.MethodPatch, "/systems", `{"idle_sleep_minutes":5,"max_requests_per_min":100}`, 200},
		{http.MethodPost, "/breaker/reset", "", 200},
		{http.MethodGet, "/previews", "", 200},
		{http.MethodGet, "/services", "", 200},
		{http.MethodGet, "/db-branches", "", 200},
		{http.MethodGet, "/snapshot", "", 200},
		{http.MethodGet, "/captures", "", 200},
		{http.MethodPost, "/captures/toggle", `{"enabled":true}`, 200},
		{http.MethodDelete, "/captures", "", 200},
		{http.MethodGet, "/workspace/files", "", 200},
		{http.MethodPut, "/workspace/file", `{"path":"note.txt","content":"hello"}`, 200},
		{http.MethodGet, "/workspace/file?path=note.txt", "", 200},
		{http.MethodPost, "/workspace/ship", "", 202},
		{http.MethodGet, "/runtime/logs?tail=10", "", 200},
		{http.MethodPost, "/runtime/restart", "", 200},
		{http.MethodPost, "/runtime/stop", "", 200},
		{http.MethodPost, "/runtime/start", "", 200},
	} {
		rr := callProj(tc.m, tc.sub, tc.body)
		if tc.sub == "/config" {
			r := httptest.NewRequest(tc.m, base+tc.sub, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			r = r.WithContext(context.WithValue(r.Context(), userContextKey, uid))
			rr = httptest.NewRecorder()
			projHandler(rr, r)
		}
		if rr.Code != tc.want {
			t.Errorf("%s %s = %d, want %d (body=%s)", tc.m, tc.sub, rr.Code, tc.want, rr.Body.String())
		}
	}

	// Custom domain verify/ssl/delete + cron run/delete + services provision/backup/delete + db-branches
	domains, _ := database.ListCustomDomains(dpID)
	if len(domains) > 0 {
		did := strconv.FormatInt(domains[0].ID, 10)
		_ = database.MarkCustomDomainVerified(domains[0].ID)
		if rr := callProj(http.MethodPost, "/domains/"+did+"/ssl", ""); rr.Code != 200 {
			t.Errorf("domain ssl: %d %s", rr.Code, rr.Body.String())
		}
		if rr := callProj(http.MethodDelete, "/domains/"+did, ""); rr.Code != 200 {
			t.Errorf("domain delete: %d", rr.Code)
		}
	}
	crons, _ := database.ListProjectCrons(dpID)
	if len(crons) > 0 {
		cid := strconv.FormatInt(crons[0].ID, 10)
		if rr := callProj(http.MethodPost, "/crons/"+cid, ""); rr.Code != 200 {
			t.Errorf("cron run: %d", rr.Code)
		}
		if rr := callProj(http.MethodDelete, "/crons/"+cid, ""); rr.Code != 200 {
			t.Errorf("cron delete: %d", rr.Code)
		}
	}
	if goruntime.GOOS != "windows" {
		if rr := callProj(http.MethodPost, "/services", `{"service_type":"postgres","db_name":"app"}`); rr.Code != 201 {
			t.Errorf("service provision: %d %s", rr.Code, rr.Body.String())
		}
		if rr := callProj(http.MethodPost, "/services/backup", ""); rr.Code != 201 {
			t.Errorf("service backup: %d %s", rr.Code, rr.Body.String())
		}
		if rr := callProj(http.MethodGet, "/db-branches", ""); rr.Code != 200 {
			t.Errorf("db-branches list: %d", rr.Code)
		}
		if rr := callProj(http.MethodPost, "/db-branches", `{"name":"feat-1"}`); rr.Code != 201 {
			t.Errorf("db-branches create: %d %s", rr.Code, rr.Body.String())
		}
		if rr := callProj(http.MethodDelete, "/db-branches/br_feat_1", ""); rr.Code != 200 {
			t.Errorf("db-branches delete: %d", rr.Code)
		}
		if rr := callProj(http.MethodDelete, "/services/postgres", ""); rr.Code != 200 {
			t.Errorf("service delete: %d", rr.Code)
		}
		if rr := callProj(http.MethodPost, "/workspace/exec", `{"command":"echo hi"}`); rr.Code != 200 {
			t.Errorf("workspace exec: %d %s", rr.Code, rr.Body.String())
		}
	}

	// DeploymentRouterHandler: detail, diagnose, manifest, logs JSON + SSE, debug shell start/exec/close
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: dpID, Source: "zip", Status: "failed"})
	_ = database.SetDeploymentLogs(depID, "sh: next: not found")
	_ = database.SetDeploymentManifest(depID, `{"ok":true}`)
	_ = os.MkdirAll(apiDeps.Deployer.DebugSnapshotDir(depID), 0o755)
	depBase := "/api/v1/deployments/" + strconv.FormatInt(depID, 10)

	for _, sub := range []string{"", "/diagnose", "/manifest", "/logs", "/logs?stream=1"} {
		rr := httptest.NewRecorder()
		depHandler(rr, authReq(http.MethodGet, depBase+sub, nil, uid, uTok))
		if rr.Code != 200 {
			t.Errorf("GET %s = %d", depBase+sub, rr.Code)
		}
	}
	if goruntime.GOOS != "windows" {
		rr := httptest.NewRecorder()
		depHandler(rr, authReq(http.MethodPost, depBase+"/debug/start", nil, uid, uTok))
		if rr.Code != http.StatusCreated {
			t.Fatalf("debug start: %d %s", rr.Code, rr.Body.String())
		}
		var sess map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &sess)
		sid, _ := sess["session_id"].(string)
		rr = httptest.NewRecorder()
		depHandler(rr, authReq(http.MethodPost, depBase+"/debug/exec", strings.NewReader(`{"session_id":"`+sid+`","command":"ls"}`), uid, uTok))
		if rr.Code != 200 {
			t.Errorf("debug exec: %d %s", rr.Code, rr.Body.String())
		}
		rr = httptest.NewRecorder()
		depHandler(rr, authReq(http.MethodPost, depBase+"/debug/close", strings.NewReader(`{"session_id":"`+sid+`"}`), uid, uTok))
		if rr.Code != 200 {
			t.Errorf("debug close: %d", rr.Code)
		}
	}

	// APITokensHandler (POST, GET, DELETE)
	rr := httptest.NewRecorder()
	APITokensHandler(apiDeps)(rr, authReq(http.MethodPost, "/api/v1/tokens", strings.NewReader(`{"name":"cli","expires_in_days":7}`), uid, uTok))
	if rr.Code != http.StatusCreated {
		t.Fatalf("APITokens POST: %d", rr.Code)
	}
	var tokResp struct {
		Meta struct {
			ID int64 `json:"id"`
		} `json:"meta"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &tokResp)
	rr = httptest.NewRecorder()
	APITokensHandler(apiDeps)(rr, authReq(http.MethodGet, "/api/v1/tokens", nil, uid, uTok))
	if rr.Code != 200 {
		t.Fatalf("APITokens GET: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	APITokensHandler(apiDeps)(rr, authReq(http.MethodDelete, "/api/v1/tokens?id="+strconv.FormatInt(tokResp.Meta.ID, 10), nil, uid, uTok))
	if rr.Code != 200 {
		t.Fatalf("APITokens DELETE: %d", rr.Code)
	}

	// GitHub handlers with mock OAuth/API server
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_, _ = w.Write([]byte(`{"access_token":"gho_mock"}`))
		case "/user":
			_, _ = w.Write([]byte(`{"id":77,"login":"octo","name":"Octo","email":"octo@example.com"}`))
		case "/user/repos":
			_, _ = w.Write([]byte(`[{"full_name":"octo/demo","private":false,"default_branch":"main"}]`))
		case "/repos/octo/demo/branches":
			_, _ = w.Write([]byte(`[{"name":"main"}]`))
		default:
			_, _ = w.Write([]byte(`{"id":1}`))
		}
	}))
	defer ghSrv.Close()
	gh := ghclient.NewClient("cid", "csec", "https://geohost.site/cb")
	gh.APIBaseURL = ghSrv.URL
	gh.OAuthTokenURL = ghSrv.URL + "/login/oauth/access_token"
	ghDeps := GitHubDeps{DB: database, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: gh, Deployer: apiDeps.Deployer}

	rr = httptest.NewRecorder()
	GitHubAuthStartHandler(ghDeps)(rr, authReq(http.MethodGet, "/auth/github?mode=login", nil, 0, ""))
	if rr.Code != http.StatusFound {
		t.Fatalf("GitHubAuthStart: %d", rr.Code)
	}
	stateCookie := rr.Result().Cookies()[0]
	cbReq := authReq(http.MethodGet, "/auth/github/callback?code=abc&state="+url.QueryEscape(stateCookie.Value), nil, 0, "")
	cbReq.AddCookie(stateCookie)
	rr = httptest.NewRecorder()
	GitHubAuthCallbackHandler(ghDeps)(rr, cbReq)
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != "/dashboard" {
		t.Fatalf("GitHubAuthCallback: %d %s", rr.Code, rr.Header().Get("Location"))
	}
	encTok, _ := apiDeps.Box.Encrypt("gho_mock")
	_ = database.LinkGitHubAccount(uid, "gh-99", "octo", encTok)
	rr = httptest.NewRecorder()
	GitHubStatusHandler(ghDeps)(rr, authReq(http.MethodGet, "/gh/status", nil, uid, uTok))
	if rr.Code != 200 {
		t.Fatalf("GitHubStatus: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	GitHubReposHandler(ghDeps)(rr, authReq(http.MethodGet, "/gh/repos", nil, uid, uTok))
	if rr.Code != 200 {
		t.Fatalf("GitHubRepos: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	GitHubBranchesHandler(ghDeps)(rr, authReq(http.MethodGet, "/gh/branches?repo=octo/demo", nil, uid, uTok))
	if rr.Code != 200 {
		t.Fatalf("GitHubBranches: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	GitHubDisconnectHandler(ghDeps)(rr, authReq(http.MethodPost, "/gh/disconnect", nil, uid, uTok))
	if rr.Code != 200 {
		t.Fatalf("GitHubDisconnect: %d", rr.Code)
	}

	// GitHub webhooks: ping, ignored, push, pull_request opened & closed
	whReq := func(event string, body string, sig string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(body))
		r.Header.Set("X-GitHub-Event", event)
		if sig != "" {
			r.Header.Set("X-Hub-Signature-256", sig)
		}
		w := httptest.NewRecorder()
		GitHubWebhookHandler(ghDeps)(w, r)
		return w
	}
	if rr := whReq("ping", `{}`, ""); rr.Code != 200 {
		t.Errorf("webhook ping: %d", rr.Code)
	}
	if rr := whReq("star", `{}`, ""); rr.Code != 200 {
		t.Errorf("webhook ignored: %d", rr.Code)
	}
	if rr := whReq("push", `{}`, "sha256=bad"); rr.Code != http.StatusUnauthorized {
		t.Errorf("webhook bad sig: %d", rr.Code)
	}

	// Tunnel handlers
	v4 := V4Deps{API: apiDeps, Breaker: apiDeps.Breaker, Tunnels: apiDeps.Tunnels}
	rr = httptest.NewRecorder()
	TunnelListHandler(v4)(rr, authReq(http.MethodGet, "/api/v1/tunnels", nil, uid, uTok))
	if rr.Code != 200 {
		t.Errorf("TunnelList: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	TunnelCloseHandler(v4)(rr, authReq(http.MethodPost, "/api/v1/tunnels/close?subdomain=mydev", nil, uid, uTok))
	if rr.Code != 200 {
		t.Errorf("TunnelClose: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	TunnelRespondHandler(v4)(rr, authReq(http.MethodPost, "/api/v1/tunnels/respond?subdomain=mydev", strings.NewReader(`{}`), uid, uTok))
	if rr.Code != http.StatusBadRequest {
		t.Errorf("TunnelRespond missing: %d", rr.Code)
	}

	// Delete project last
	if rr := callProj(http.MethodDelete, "", ""); rr.Code != 200 {
		t.Errorf("DELETE project: %d %s", rr.Code, rr.Body.String())
	}
}

package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"geohost/internal/db"
	ghclient "geohost/internal/github"
)

func TestUserAdminAndHealthHandlersFullBranches(t *testing.T) {
	apiDeps, admDeps, uid, aid, uTok, aTok := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB

	// --- user.go ---
	myP := RequireAuth(database, MyProjectsHandler(database))
	pubP := PublicProjectsHandler(database)
	vis := RequireAuth(database, SetProjectVisibilityHandler(database))
	an := RequireAuth(database, AnalyticsHandler(database))

	// Method not allowed + unauth
	for name, h := range map[string]http.Handler{
		"myP-post":   MyProjectsHandler(database),
		"pubP-post":  pubP,
		"vis-get":    SetProjectVisibilityHandler(database),
		"an-post":    AnalyticsHandler(database),
	} {
		m := http.MethodPost
		if strings.HasSuffix(name, "-get") {
			m = http.MethodGet
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(m, "/", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: expected 405, got %d", name, rec.Code)
		}
	}
	// Missing user in context -> 401
	for _, tc := range []struct {
		h http.HandlerFunc
		m string
	}{
		{MyProjectsHandler(database), http.MethodGet},
		{SetProjectVisibilityHandler(database), http.MethodPost},
		{AnalyticsHandler(database), http.MethodGet},
	} {
		rec := httptest.NewRecorder()
		tc.h.ServeHTTP(rec, httptest.NewRequest(tc.m, "/", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	}
	// Valid user flows
	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "usr-app", ProjectType: "static", Status: "approved"})
	otherPID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &aid, Subdomain: "adm-app", ProjectType: "static", Status: "approved"})
	callJSON := func(h http.Handler, method, path, tok, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if tok != "" {
			req.AddCookie(&http.Cookie{Name: "geohost_session", Value: tok})
		}
		req.Header.Set("Origin", "https://geohost.site")
		req.Host = "geohost.site"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := callJSON(myP, http.MethodGet, "/api/my-projects", uTok, ""); code != http.StatusOK {
		t.Fatalf("myP got %d", code)
	}
	if code := callJSON(pubP, http.MethodGet, "/api/public-projects", "", ""); code != http.StatusOK {
		t.Fatalf("pubP got %d", code)
	}
	if code := callJSON(vis, http.MethodPost, "/api/visibility", uTok, `bad`); code != http.StatusBadRequest {
		t.Fatalf("vis bad got %d", code)
	}
	if code := callJSON(vis, http.MethodPost, "/api/visibility", uTok, `{"project_id":`+strconv.FormatInt(otherPID, 10)+`,"is_public":false}`); code != http.StatusForbidden {
		t.Fatalf("vis forbid got %d", code)
	}
	if code := callJSON(vis, http.MethodPost, "/api/visibility", uTok, `{"project_id":`+strconv.FormatInt(pid, 10)+`,"is_public":false}`); code != http.StatusOK {
		t.Fatalf("vis ok got %d", code)
	}
	for _, rng := range []string{"1d", "7d", "30d", "90d"} {
		if code := callJSON(an, http.MethodGet, "/api/analytics?project_id="+strconv.FormatInt(pid, 10)+"&range="+rng+"&humans_only=1", uTok, ""); code != http.StatusOK {
			t.Fatalf("an range=%s got %d", rng, code)
		}
	}
	if code := callJSON(an, http.MethodGet, "/api/analytics?project_id=0", uTok, ""); code != http.StatusBadRequest {
		t.Fatalf("an bad id got %d", code)
	}
	if code := callJSON(an, http.MethodGet, "/api/analytics?project_id="+strconv.FormatInt(otherPID, 10), uTok, ""); code != http.StatusForbidden {
		t.Fatalf("an forbid got %d", code)
	}

	// --- admin.go ---
	pendID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "adm-pend", ProjectType: "dynamic", Status: "pending"})
	_ = database.SetProjectRuntime(pendID, "cid-p", 16010, "running")
	_ = os.MkdirAll(filepath.Join(admDeps.DataDir, "quarantine", strconv.FormatInt(pendID, 10)), 0o755)
	_ = database.SetProjectRuntime(pid, "cid-dyn", 16011, "running")

	appH := ApproveHandler(admDeps)
	rejH := RejectHandler(admDeps)
	susH := SuspendHandler(admDeps)
	unsH := UnsuspendHandler(admDeps)

	for _, h := range []http.HandlerFunc{appH, rejH, susH, unsH} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405, got %d", rec.Code)
		}
		rec2 := httptest.NewRecorder()
		h.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{bad")))
		if rec2.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec2.Code)
		}
	}
	// Approve pending -> move dir
	callJSON(appH, http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(pendID, 10)+`}`)
	// Approve again -> 409
	if code := callJSON(appH, http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(pendID, 10)+`}`); code != http.StatusConflict {
		t.Fatalf("expected 409 re-approve, got %d", code)
	}
	// Suspend -> Unsuspend (hits Runtime Start/Stop!)
	callJSON(susH, http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(pid, 10)+`}`)
	callJSON(susH, http.MethodPost, "/", aTok, `{"project_id":99999}`)
	callJSON(unsH, http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(pid, 10)+`}`)
	callJSON(unsH, http.MethodPost, "/", aTok, `{"project_id":99999}`)
	// Reject pending, approved, already-rejected, missing
	pend2, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "adm-p2", ProjectType: "static", Status: "pending"})
	callJSON(rejH, http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(pend2, 10)+`}`)
	callJSON(rejH, http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(pend2, 10)+`}`)
	callJSON(rejH, http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(pendID, 10)+`}`)
	callJSON(rejH, http.MethodPost, "/", aTok, `{"project_id":99999}`)

	// --- admin_health.go ---
	bdir := t.TempDir()
	if n, _, _ := inspectLatestBackup(bdir); n != "" {
		t.Fatal("expected empty backup dir")
	}
	_ = os.WriteFile(filepath.Join(bdir, "geohost-2026-12-27.db.gz"), []byte("gz"), 0o600)
	_ = os.WriteFile(filepath.Join(bdir, "geohost-2026-12-28.db.gz"), []byte("gz2"), 0o600)
	if n, sz, age := inspectLatestBackup(bdir); n != "geohost-2026-12-28.db.gz" || sz != 3 || age < 0 {
		t.Fatalf("unexpected backup inspect: %q %d %f", n, sz, age)
	}
	pruneH := DockerPruneHandler(admDeps)
	if code := callJSON(pruneH, http.MethodGet, "/", aTok, ""); code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 prune, got %d", code)
	}
	dynID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "prune-dyn", ProjectType: "dynamic", Status: "approved"})
	_ = database.SetProjectActiveRelease(dynID, 1, "geohost/app-"+strconv.FormatInt(dynID, 10)+":1", "approved", 100, 100, "{}")
	_ = database.SetCanaryTarget(dynID, 2, "cid-c", 16020, 10)
	callJSON(pruneH, http.MethodPost, "/", aTok, "")
}

func TestWorkspaceExecAndShipAndAPIv1Branches(t *testing.T) {
	apiDeps, _, uid, _, uTok, _ := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB

	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "ws4-app", ProjectType: "static", Status: "approved"})
	_ = database.SetProjectActiveRelease(pid, 1, "ws4/v1", "approved", 100, 100, "{}")
	wsH := RequireAPIAuth(database, "", ProjectRouterHandler(apiDeps))
	call := func(method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		req.Header.Set("Origin", "https://geohost.site")
		req.Host = "geohost.site"
		rec := httptest.NewRecorder()
		wsH.ServeHTTP(rec, req)
		return rec.Code
	}
	base := "/api/v1/projects/" + strconv.FormatInt(pid, 10)

	// Workspace PUT / GET / oversized / exec / ship
	call(http.MethodPut, base+"/workspace/file", `{"path":"index.html","content":"<h1>ok</h1>"}`)
	call(http.MethodGet, base+"/workspace/file?path=index.html", "")
	call(http.MethodGet, base+"/workspace/file?path=missing.html", "")
	call(http.MethodPut, base+"/workspace/file", `bad`)
	call(http.MethodPut, base+"/workspace/file", `{"path":"big.txt","content":"`+strings.Repeat("a", maxWorkspaceFileSize+10)+`"}`)
	call(http.MethodPut, base+"/workspace/file", `{"path":"../evil","content":"x"}`)
	call(http.MethodDelete, base+"/workspace/file", "")
	call(http.MethodGet, base+"/workspace/exec", "")
	call(http.MethodPost, base+"/workspace/exec", `bad`)
	call(http.MethodPost, base+"/workspace/exec", `{"command":""}`)
	call(http.MethodPost, base+"/workspace/exec", `{"command":"echo hi"}`)
	call(http.MethodGet, base+"/workspace/ship", "")
	call(http.MethodPost, base+"/workspace/ship", "")
	call(http.MethodGet, base+"/workspace/unknown", "")

	// API v1: inspect-repo errors
	insH := RequireAPIAuth(database, "", InspectRepoHandler(apiDeps))
	for _, tc := range []struct{ m, b string }{
		{http.MethodGet, ""},
		{http.MethodPost, "{bad"},
		{http.MethodPost, `{"repo_url":"http://127.0.0.1/x.git"}`},
		{http.MethodPost, `{"repo_url":"https://github.com/a/b.git","branch":"-bad"}`},
		{http.MethodPost, `{"repo_full_name":"a/b","branch":"main"}`},
	} {
		req := httptest.NewRequest(tc.m, "/api/v1/inspect-repo", strings.NewReader(tc.b))
		req.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		req.Header.Set("Origin", "https://geohost.site")
		req.Host = "geohost.site"
		rec := httptest.NewRecorder()
		insH.ServeHTTP(rec, req)
	}

	// Redeploy / Rollback / Notifications / Crons / Domains / Metrics / Canary / Egress-audit
	call(http.MethodGet, base+"/redeploy", "")
	call(http.MethodPost, base+"/redeploy", "")
	call(http.MethodGet, base+"/rollback", "")
	call(http.MethodPost, base+"/rollback", `{"deployment_id":0}`)
	call(http.MethodPost, base+"/rollback", `{"deployment_id":99999}`)
	call(http.MethodPut, base+"/notifications", `bad`)
	call(http.MethodPut, base+"/notifications", `{"webhook_url":"http://127.0.0.1/x"}`)
	call(http.MethodPut, base+"/notifications", `{"webhook_url":"https://discord.com/api/webhooks/123/abc"}`)
	call(http.MethodPost, base+"/notifications", "")
	call(http.MethodPut, base+"/notifications", `{"webhook_url":""}`)
	call(http.MethodPost, base+"/notifications", "")
	call(http.MethodDelete, base+"/notifications", "")
	call(http.MethodPatch, base+"/notifications", "")
	call(http.MethodDelete, base+"/crons/bad", "")
	call(http.MethodDelete, base+"/crons/1", "")
	call(http.MethodPost, base+"/domains", `bad`)
	call(http.MethodPost, base+"/domains", `{"domain":"evil.geohost.site"}`)
	call(http.MethodPost, base+"/domains", `{"domain":"example-verify.invalid"}`)
	call(http.MethodGet, base+"/domains", "")
	if doms, _ := database.ListCustomDomains(pid); len(doms) > 0 {
		call(http.MethodPost, base+"/domains/"+strconv.FormatInt(doms[0].ID, 10)+"/verify", "")
		call(http.MethodDelete, base+"/domains/"+strconv.FormatInt(doms[0].ID, 10), "")
	}
	call(http.MethodPost, base+"/metrics", "")
	call(http.MethodGet, base+"/metrics", "")
	call(http.MethodPost, base+"/canary-health", "")
	call(http.MethodGet, base+"/canary-health", "")
	call(http.MethodPost, base+"/egress-audit", "")
	call(http.MethodGet, base+"/egress-audit", "")
	// ProjectsListHandler method not allowed
	recPL := httptest.NewRecorder()
	ProjectsListHandler(apiDeps).ServeHTTP(recPL, httptest.NewRequest(http.MethodPost, "/", nil))
	if recPL.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", recPL.Code)
	}
	// UploadHandler method/auth/subdomain error paths
	upH := UploadHandler(UploadDeps{DB: database, DataDir: apiDeps.Cfg.DataDir, MaxUploadBytes: 1024})
	recUp := httptest.NewRecorder()
	upH.ServeHTTP(recUp, httptest.NewRequest(http.MethodGet, "/", nil))
	if recUp.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", recUp.Code)
	}
	recUp2 := httptest.NewRecorder()
	upH.ServeHTTP(recUp2, httptest.NewRequest(http.MethodPost, "/", nil))
	if recUp2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", recUp2.Code)
	}
	reqUp3 := httptest.NewRequest(http.MethodPost, "/", nil)
	reqUp3.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
	reqUp3.Header.Set("Origin", "https://evil.example")
	recUp3 := httptest.NewRecorder()
	upH.ServeHTTP(recUp3, reqUp3)
	if recUp3.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", recUp3.Code)
	}
}

func TestGitHubOAuthAndPRWebhookFullBranches(t *testing.T) {
	apiDeps, _, uid, _, uTok, _ := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB

	// Fake GitHub OAuth & API server
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login/oauth/access_token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-test-123", "token_type": "bearer"})
		case r.URL.Path == "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 98765, "login": "octocat", "name": "Octo Cat", "email": "octo@example.com"})
		case strings.Contains(r.URL.Path, "/comments"):
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer ghSrv.Close()

	gh := ghclient.NewClient("cid", "csec", "https://geohost.site/auth/github/callback")
	gh.APIBaseURL = ghSrv.URL
	gh.OAuthTokenURL = ghSrv.URL + "/login/oauth/access_token"
	ghDeps := GitHubDeps{DB: database, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: gh, Deployer: apiDeps.Deployer}

	// Start handler: method not allowed, connect mode, unconfigured
	startH := GitHubAuthStartHandler(ghDeps)
	recM := httptest.NewRecorder()
	startH.ServeHTTP(recM, httptest.NewRequest(http.MethodPost, "/", nil))
	recUn := httptest.NewRecorder()
	GitHubAuthStartHandler(GitHubDeps{Cfg: apiDeps.Cfg}).ServeHTTP(recUn, httptest.NewRequest(http.MethodGet, "/", nil))
	recSt := httptest.NewRecorder()
	startH.ServeHTTP(recSt, httptest.NewRequest(http.MethodGet, "/auth/github/start?mode=connect", nil))
	stateVal := ""
	for _, c := range recSt.Result().Cookies() {
		if c.Name == githubStateCookie {
			stateVal = c.Value
		}
	}

	// Callback: unconfigured, bad state, connect mode, login mode
	cbH := GitHubAuthCallbackHandler(ghDeps)
	recCU := httptest.NewRecorder()
	GitHubAuthCallbackHandler(GitHubDeps{Cfg: apiDeps.Cfg}).ServeHTTP(recCU, httptest.NewRequest(http.MethodGet, "/", nil))
	recCB := httptest.NewRecorder()
	cbH.ServeHTTP(recCB, httptest.NewRequest(http.MethodGet, "/?state=bad&code=x", nil))

	reqConn := httptest.NewRequest(http.MethodGet, "/?state="+stateVal+"&code=good", nil)
	reqConn.AddCookie(&http.Cookie{Name: githubStateCookie, Value: stateVal})
	reqConn.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
	recConn := httptest.NewRecorder()
	cbH.ServeHTTP(recConn, reqConn)
	if recConn.Code != http.StatusFound || !strings.Contains(recConn.Header().Get("Location"), "github=connected") {
		t.Fatalf("expected connect redirect, got %d %q", recConn.Code, recConn.Header().Get("Location"))
	}

	reqLog := httptest.NewRequest(http.MethodGet, "/?state=login:abc&code=good", nil)
	reqLog.AddCookie(&http.Cookie{Name: githubStateCookie, Value: "login:abc"})
	recLog := httptest.NewRecorder()
	cbH.ServeHTTP(recLog, reqLog)
	if recLog.Code != http.StatusFound || recLog.Header().Get("Location") != "/dashboard" {
		t.Fatalf("expected login redirect, got %d %q", recLog.Code, recLog.Header().Get("Location"))
	}

	// PR webhook: opened (same repo + fork blocked) + closed (with Postgres service branch drop!)
	pid, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "ghpr-app", ProjectType: "dynamic", SourceType: "github",
		RepoFullName: "org/app", RepoURL: "https://github.com/org/app.git", RepoBranch: "main", Status: "approved",
	})
	_ = database.UpsertProjectService(db.ProjectService{ProjectID: pid, ServiceType: "postgres", ContainerID: "pg-1", DBName: "appdb", Status: "running"}, "enc-pass")
	encDB, _ := apiDeps.Box.Encrypt("postgres://u:p@127.0.0.1:5432/appdb")
	_ = database.UpsertEnvVar(pid, "DATABASE_URL", encDB, true)

	whH := GitHubWebhookHandler(ghDeps)
	sendPR := func(path, sig, payload string) int {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(payload))
		req.Header.Set("X-GitHub-Event", "pull_request")
		req.Header.Set("X-Hub-Signature-256", sig)
		rec := httptest.NewRecorder()
		whH.ServeHTTP(rec, req)
		return rec.Code
	}
	badSigBody := `{"action":"opened","number":5}`
	sendPR("/webhooks/github", "sha256=dead", badSigBody)
	sendPR("/webhooks/github/badid", "sha256=dead", badSigBody)

	forkBody := `{"action":"opened","number":6,"repository":{"full_name":"org/app"},"pull_request":{"title":"fork","head":{"ref":"f","sha":"1111111","repo":{"full_name":"evil/fork"}}}}`
	sendPR("/webhooks/github", signGH(apiDeps.Cfg.GitHubWebhookSecret, forkBody), forkBody)

	openBody := `{"action":"opened","number":7,"repository":{"full_name":"org/app"},"pull_request":{"title":"feat","head":{"ref":"feat","sha":"abcdef1234","repo":{"full_name":"org/app"}}}}`
	if code := sendPR("/webhooks/github", signGH(apiDeps.Cfg.GitHubWebhookSecret, openBody), openBody); code >= 400 {
		t.Fatalf("PR open failed: %d", code)
	}
	noNum := `{"action":"opened","number":0,"repository":{"full_name":"org/app"}}`
	sendPR("/webhooks/github", signGH(apiDeps.Cfg.GitHubWebhookSecret, noNum), noNum)

	closeBody := `{"action":"closed","number":7,"repository":{"full_name":"org/app"}}`
	if code := sendPR("/webhooks/github", signGH(apiDeps.Cfg.GitHubWebhookSecret, closeBody), closeBody); code >= 400 {
		t.Fatalf("PR close failed: %d", code)
	}
	time.Sleep(80 * time.Millisecond)
}

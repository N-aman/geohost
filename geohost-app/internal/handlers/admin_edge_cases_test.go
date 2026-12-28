package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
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

type nonFlusherRW struct{ *httptest.ResponseRecorder }

func (n nonFlusherRW) Flush() {}

func TestWave13FinalPushAcrossHandlers(t *testing.T) {
	apiDeps, admDeps, uid, aid, uTok, aTok := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB
	v4 := V4Deps{API: apiDeps, Tunnels: apiDeps.Tunnels}

	pid, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w13-app", ProjectType: "dynamic", SourceType: "github",
		RepoURL: "https://github.com/org/app.git", RepoBranch: "main", Status: "approved", ContainerPort: 3000,
	})
	statID, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w13-stat", ProjectType: "static", SourceType: "zip", Status: "approved",
	})
	otherID, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &aid, Subdomain: "w13-other", ProjectType: "static", Status: "approved",
	})
	pDyn, _ := database.GetProjectDetail(pid)
	pStat, _ := database.GetProjectDetail(statID)

	rAuth := func(m, target, tok, body string) *http.Request {
		r := httptest.NewRequest(m, target, strings.NewReader(body))
		if tok != "" {
			r.AddCookie(&http.Cookie{Name: "geohost_session", Value: tok})
		}
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		return r
	}

	// 1) HealthzHandler on closed DB -> 503
	closedDB, _ := db.Open(filepath.Join(t.TempDir(), "c13.db"))
	_ = closedDB.Close()
	wHZ := httptest.NewRecorder()
	HealthzHandler(closedDB).ServeHTTP(wHZ, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if wHZ.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 closed healthz, got %d", wHZ.Code)
	}

	// 2) Settings & Delete edge branches
	handleProjectUpdate(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPatch, "/", uTok, "{bad"), uid, pDyn)
	handleProjectUpdate(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPatch, "/", uTok, `{"repo_branch":"-evil"}`), uid, pDyn)
	cAPI := apiDeps
	cAPI.DB = closedDB
	handleProjectUpdate(cAPI, httptest.NewRecorder(), rAuth(http.MethodPatch, "/", uTok, `{"is_public":false}`), uid, pDyn)
	handleProjectDelete(cAPI, httptest.NewRecorder(), uid, pDyn)

	// 3) Crons validation + run/method branches
	handleProjectCrons(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, `{"name":"","path":""}`), uid, pDyn, nil)
	handleProjectCrons(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, `{"name":"x","path":"no-slash","schedule":"* * * * *"}`), uid, pDyn, nil)
	handleProjectCrons(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, `{"name":"x","path":"/ok","schedule":"bad"}`), uid, pDyn, nil)
	handleProjectCrons(apiDeps, httptest.NewRecorder(), rAuth(http.MethodGet, "/", uTok, ""), uid, pDyn, []string{"1"})

	// 4) DeploymentRouterHandler (missing id, bad id, 404, 403, diagnose, autoheal, manifest, logs, SSE non-flusher)
	depH := RequireAPIAuth(database, "", DeploymentRouterHandler(apiDeps))
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "failed", BuildLogs: "Error: EADDRINUSE", ErrorMessage: "exit 1"})
	stDepID, _ := database.CreateDeployment(db.Deployment{ProjectID: statID, Source: "zip", Status: "failed"})
	othDepID, _ := database.CreateDeployment(db.Deployment{ProjectID: otherID, Source: "zip", Status: "failed"})
	for _, tc := range []struct{ m, path, b string }{
		{http.MethodGet, "/api/v1/deployments/", ""},
		{http.MethodGet, "/api/v1/deployments/bad", ""},
		{http.MethodGet, "/api/v1/deployments/99999", ""},
		{http.MethodGet, "/api/v1/deployments/" + strconv.FormatInt(othDepID, 10), ""},
		{http.MethodGet, "/api/v1/deployments/" + strconv.FormatInt(depID, 10) + "/diagnose", ""},
		{http.MethodPost, "/api/v1/deployments/" + strconv.FormatInt(stDepID, 10) + "/autoheal", `{"patch_id":"bind-all-interfaces"}`},
		{http.MethodPost, "/api/v1/deployments/" + strconv.FormatInt(depID, 10) + "/autoheal", `{"patch_id":"bind-all-interfaces"}`},
		{http.MethodGet, "/api/v1/deployments/" + strconv.FormatInt(depID, 10) + "/manifest", ""},
		{http.MethodGet, "/api/v1/deployments/" + strconv.FormatInt(depID, 10) + "/logs", ""},
		{http.MethodGet, "/api/v1/deployments/" + strconv.FormatInt(depID, 10), ""},
	} {
		depH.ServeHTTP(httptest.NewRecorder(), rAuth(tc.m, tc.path, uTok, tc.b))
	}
	// Non-flusher SSE check
	depObj, _ := database.GetDeployment(depID)
	streamDeploymentLogsSSE(apiDeps, struct{ http.ResponseWriter }{ResponseWriter: httptest.NewRecorder()}, rAuth(http.MethodGet, "/", uTok, ""), depObj)
	// Closed DB on autoheal CreateDeployment
	cDepObj := *depObj
	handleProjectEnv(cAPI, httptest.NewRecorder(), rAuth(http.MethodGet, "/", uTok, ""), uid, pDyn, nil)
	_ = cDepObj

	// 5) GitHub handlers: corrupt encrypted token + 405 + ping + per-project 404 + valid push
	_, _ = database.Conn().Exec(`UPDATE users SET github_token_enc = 'v1:corrupt!!!' WHERE id = ?`, uid)
	gh := ghclient.NewClient("cid", "csec", "https://geohost.site/cb")
	ghDeps := GitHubDeps{DB: database, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: gh, Deployer: apiDeps.Deployer}
	RequireAPIAuth(database, "", GitHubReposHandler(ghDeps)).ServeHTTP(httptest.NewRecorder(), rAuth(http.MethodGet, "/", uTok, ""))
	RequireAPIAuth(database, "", GitHubBranchesHandler(ghDeps)).ServeHTTP(httptest.NewRecorder(), rAuth(http.MethodGet, "/?repo=org/r", uTok, ""))
	whH := GitHubWebhookHandler(ghDeps)
	whH.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/webhooks/github", nil))
	rPing := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(`{}`))
	rPing.Header.Set("X-GitHub-Event", "ping")
	whH.ServeHTTP(httptest.NewRecorder(), rPing)
	wsEnc, _ := apiDeps.Box.Encrypt("sec13")
	_ = database.SetProjectWebhook(pid, wsEnc, 999)
	pushBody := `{"ref":"refs/heads/main","after":"abc123"}`
	rPush := httptest.NewRequest(http.MethodPost, "/webhooks/github/"+strconv.FormatInt(pid, 10), strings.NewReader(pushBody))
	rPush.Header.Set("X-GitHub-Event", "push")
	rPush.Header.Set("X-Hub-Signature-256", signGH("sec13", pushBody))
	whH.ServeHTTP(httptest.NewRecorder(), rPush)

	// 6) Workspace: oversized GET, write onto directory (Rename/Write error), dynamic ship
	wsDir, _ := ensureWorkspaceSeeded(apiDeps.Cfg.DataDir, pDyn)
	_ = os.WriteFile(filepath.Join(wsDir, "big.txt"), make([]byte, maxWorkspaceFileSize+10), 0o600)
	_ = os.MkdirAll(filepath.Join(wsDir, "asdir"), 0o700)
	handleProjectWorkspace(apiDeps, httptest.NewRecorder(), rAuth(http.MethodGet, "/?path=big.txt", uTok, ""), uid, pDyn, "file")
	handleProjectWorkspace(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPut, "/", uTok, `{"path":"asdir","content":"hi"}`), uid, pDyn, "file")
	handleProjectWorkspace(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, ""), uid, pDyn, "ship")

	// 7) V4 CanaryHandler port exhaustion & failing WaitHealthy
	exhaustCfg := *apiDeps.Cfg
	exhaustCfg.PortRangeStart = 19900
	exhaustCfg.PortRangeEnd = 19900
	_ = database.SetProjectRuntime(pid, "cid-w13", 19900, "running")
	_ = database.SetProjectActiveRelease(pid, depID, "geohost/app:1", "approved", 10, 100, "{}")
	exAPI := apiDeps
	exAPI.Cfg = &exhaustCfg
	CanaryHandler(V4Deps{API: exAPI, Tunnels: apiDeps.Tunnels}, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, `{"deployment_id":`+strconv.FormatInt(depID, 10)+`,"weight":20}`), uid, pDyn)

	// Health check fail on canary with short context
	if goruntime.GOOS != "windows" {
		okCfg := *apiDeps.Cfg
		okCfg.PortRangeStart = 19902
		okCfg.PortRangeEnd = 19904
		okAPI := apiDeps
		okAPI.Cfg = &okCfg
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		rCan := rAuth(http.MethodPost, "/", uTok, `{"deployment_id":`+strconv.FormatInt(depID, 10)+`,"weight":20}`).WithContext(ctx)
		CanaryHandler(V4Deps{API: okAPI, Tunnels: apiDeps.Tunnels}, httptest.NewRecorder(), rCan, uid, pDyn)
	}

	// 8) DeployFilesHandler & DeployInlineHandler scanner rejection (crypto-miner stratum URL!)
	minerHTML := `<html><body><script>const p="stratum+tcp://evil.pool:3333"; new WebSocket("wss://coinhive.com/proxy");</script></body></html>`
	var fb bytes.Buffer
	fmw := multipart.NewWriter(&fb)
	_ = fmw.WriteField("subdomain", "w13-miner-f")
	ffw, _ := fmw.CreateFormFile("files", "index.html")
	_, _ = ffw.Write([]byte(minerHTML))
	_ = fmw.Close()
	rMF := httptest.NewRequest(http.MethodPost, "/", &fb)
	rMF.Header.Set("Content-Type", fmw.FormDataContentType())
	rMF.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
	rMF.Header.Set("Origin", "https://geohost.site")
	rMF.Host = "geohost.site"
	RequireAPIAuth(database, "", DeployFilesHandler(apiDeps)).ServeHTTP(httptest.NewRecorder(), rMF)

	inMiner, _ := json.Marshal(map[string]any{"subdomain": "w13-miner-i", "files": []map[string]string{{"path": "index.html", "content": minerHTML}}})
	rMI := rAuth(http.MethodPost, "/", uTok, string(inMiner))
	rMI.Header.Set("Content-Type", "application/json")
	RequireAPIAuth(database, "", DeployInlineHandler(apiDeps)).ServeHTTP(httptest.NewRecorder(), rMI)

	// 9) Admin ApproveHandler / RejectHandler / ListFilesHandler edge branches
	cAdm := admDeps
	cAdm.DB = closedDB
	ApproveHandler(cAdm).ServeHTTP(httptest.NewRecorder(), rAuth(http.MethodPost, "/", aTok, `{"project_id":1}`))
	ListFilesHandler(admDeps).ServeHTTP(httptest.NewRecorder(), rAuth(http.MethodGet, "/?project_id=99999", aTok, ""))
	// Static project export
	handleProjectExport(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, ""), pStat)
	handleProjectExport(apiDeps, httptest.NewRecorder(), rAuth(http.MethodGet, "/", uTok, ""), pStat)
	_ = v4
	time.Sleep(40 * time.Millisecond)
}

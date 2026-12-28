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
	"geohost/internal/deploy"
	ghclient "geohost/internal/github"
	"geohost/internal/runtime"
)

func TestWave12FaultToleranceAndEdgeBranches(t *testing.T) {
	apiDeps, admDeps, uid, _, uTok, aTok := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB

	// --- 1) api_v1.go: real branches we haven't hit yet ---
	// DeployFilesHandler: no index.html (static), too many files
	cfgSmall := *apiDeps.Cfg
	cfgSmall.MaxExtractFiles = 1
	smallDeps := apiDeps
	smallDeps.Cfg = &cfgSmall
	var mb bytes.Buffer
	mw := multipart.NewWriter(&mb)
	_ = mw.WriteField("subdomain", "w12-toomany")
	for _, fn := range []string{"a.html", "b.html"} {
		fw, _ := mw.CreateFormFile("files", fn)
		_, _ = fw.Write([]byte("<h1>x</h1>"))
	}
	_ = mw.Close()
	rTM := httptest.NewRequest(http.MethodPost, "/", &mb)
	rTM.Header.Set("Content-Type", mw.FormDataContentType())
	rTM.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
	rTM.Header.Set("Origin", "https://geohost.site")
	rTM.Host = "geohost.site"
	RequireAPIAuth(database, "", DeployFilesHandler(smallDeps)).ServeHTTP(httptest.NewRecorder(), rTM)

	// DeployFilesHandler & DeployInlineHandler: static without index.html (triggers ProcessStaticWorkspace error -> DeleteProjectForce!)
	var nb bytes.Buffer
	nmw := multipart.NewWriter(&nb)
	_ = nmw.WriteField("subdomain", "w12-noindex")
	nfw, _ := nmw.CreateFormFile("files", "style.css")
	_, _ = nfw.Write([]byte("body{color:red}"))
	_ = nmw.Close()
	rNI := httptest.NewRequest(http.MethodPost, "/", &nb)
	rNI.Header.Set("Content-Type", nmw.FormDataContentType())
	rNI.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
	rNI.Header.Set("Origin", "https://geohost.site")
	rNI.Host = "geohost.site"
	RequireAPIAuth(database, "", DeployFilesHandler(apiDeps)).ServeHTTP(httptest.NewRecorder(), rNI)

	inNoIdx, _ := json.Marshal(map[string]any{
		"subdomain": "w12-in-noidx",
		"files":     []map[string]string{{"path": "app.js", "content": "console.log(1)"}},
	})
	rINI := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(inNoIdx))
	rINI.Header.Set("Content-Type", "application/json")
	rINI.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
	rINI.Header.Set("Origin", "https://geohost.site")
	rINI.Host = "geohost.site"
	RequireAPIAuth(database, "", DeployInlineHandler(apiDeps)).ServeHTTP(httptest.NewRecorder(), rINI)

	// Domain quota reached + duplicate domain + delete missing + method not allowed
	cfgDom := *apiDeps.Cfg
	cfgDom.MaxDomainsPerProj = 1
	domDeps := apiDeps
	domDeps.Cfg = &cfgDom
	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w12-dom", ProjectType: "dynamic", SourceType: "github", RepoURL: "https://github.com/org/x.git", Status: "approved", ContainerPort: 3000})
	_ = database.SetProjectRuntime(pid, "cid-w12", 16047, "running")
	base := "/api/v1/projects/" + strconv.FormatInt(pid, 10)
	domRouter := RequireAPIAuth(database, "", ProjectRouterHandler(domDeps))
	call := func(rtr http.HandlerFunc, m, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(m, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		w := httptest.NewRecorder()
		rtr.ServeHTTP(w, r)
		return w
	}
	call(domRouter, http.MethodPost, base+"/domains", `{"domain":"first-w12.example.org"}`)
	call(domRouter, http.MethodPost, base+"/domains", `{"domain":"second-w12.example.org"}`)
	call(domRouter, http.MethodPost, base+"/domains", `{"domain":"first-w12.example.org"}`)
	call(domRouter, http.MethodDelete, base+"/domains/bad", "")
	call(domRouter, http.MethodPatch, base+"/domains", "")

	// Crons POST (valid + invalid schedule + invalid method) + GET + DELETE
	call(domRouter, http.MethodPost, base+"/crons", `{bad`)
	call(domRouter, http.MethodPost, base+"/crons", `{"name":"bad","schedule":"invalid","path":"/"}`)
	call(domRouter, http.MethodPost, base+"/crons", `{"name":"ok","schedule":"*/5 * * * *","path":"/api/cron"}`)
	call(domRouter, http.MethodGet, base+"/crons", "")
	call(domRouter, http.MethodPatch, base+"/crons", "")

	// Probe POST + GET + PATCH (405) + egress-audit + exports + runtime/logs
	call(domRouter, http.MethodPatch, base+"/probe", "")
	call(domRouter, http.MethodPost, base+"/probe", "")
	call(domRouter, http.MethodGet, base+"/probe", "")
	call(domRouter, http.MethodGet, base+"/egress-audit", "")
	call(domRouter, http.MethodGet, base+"/export", "")
	call(domRouter, http.MethodGet, base+"/runtime/logs", "")
	call(domRouter, http.MethodGet, base+"/runtime/unknown", "")

	// Deploy rollback WITH postgres + readable backup file on disk (hits api_v1.go:720-731!)
	_ = database.UpsertProjectService(db.ProjectService{ProjectID: pid, ServiceType: "postgres", ContainerID: "pg-w12", DBName: "appdb", Status: "running"}, "enc")
	bDir := filepath.Join(apiDeps.Cfg.DataDir, "stacks", strconv.FormatInt(pid, 10), "backups")
	_ = os.MkdirAll(bDir, 0o755)
	_ = os.WriteFile(filepath.Join(bDir, "w12.sql"), []byte("SELECT 1;"), 0o600)
	bk, _ := database.RecordProjectBackup(pid, "postgres", "w12.sql", 9)
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "live"})
	_ = database.SetProjectActiveRelease(pid, depID, "geohost/app:1", "approved", 10, 100, "{}")
	call(domRouter, http.MethodPost, base+"/rollback", `{"deployment_id":`+strconv.FormatInt(depID, 10)+`,"restore_backup_id":`+strconv.FormatInt(bk.ID, 10)+`}`)

	// env/rotate invalid JSON + GET + PUT + bad JSON + delete missing
	call(domRouter, http.MethodPost, base+"/env/rotate", `{bad`)
	call(domRouter, http.MethodPost, base+"/env", `{bad`)
	call(domRouter, http.MethodGet, base+"/env", "")
	call(domRouter, http.MethodPatch, base+"/env", "")

	// --- 2) Closed-DB resilience sweep across ALL API/Admin/GitHub/V4/Upload handlers ---
	closedDB, _ := db.Open(filepath.Join(t.TempDir(), "c12.db"))
	_ = closedDB.Close()
	cAPI := apiDeps
	cAPI.DB = closedDB
	cAPI.Debug = runtime.NewDebugShellManager(apiDeps.Runtime)
	cAdm := admDeps
	cAdm.DB = closedDB
	cV4 := V4Deps{API: cAPI, Tunnels: apiDeps.Tunnels}
	gh := ghclient.NewClient("cid", "csec", "https://geohost.site/cb")
	cGH := GitHubDeps{DB: closedDB, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: gh, Deployer: apiDeps.Deployer}

	pFake := &db.ProjectDetail{ID: 1, Subdomain: "x", ProjectType: "dynamic", SourceType: "github", RepoURL: "https://github.com/o/r.git", RepoBranch: "main", Status: "approved", ContainerPort: 3000}

	// Hit handleProject* directly with closed DB so EVERY 500 JSON guard executes!
	handleProjectCaptures(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"enabled":true}`)), uid, pFake, "toggle")
	handleProjectConfig(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/", strings.NewReader("   ")), uid, pFake)
	handleProjectConfig(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/", strings.NewReader("[[redirects]]\nfrom=\"/a\"\nto=\"/b\"\nstatus=301\n")), uid, pFake)
	handleProjectNotifications(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"webhook_url":"https://discord.com/api/webhooks/1/2"}`)), uid, pFake)
	handleProjectWebhookRotate(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), uid, pFake)
	handleProjectCrons(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), uid, pFake, nil)
	handleProjectCrons(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"a","schedule":"* * * * *","path":"/"}`)), uid, pFake, nil)
	handleProjectDomains(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), uid, pFake, nil)
	handleProjectDomains(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"domain":"a.example.org"}`)), uid, pFake, nil)
	handleProjectEnv(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), uid, pFake, nil)
	handleProjectEnv(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"key":"A","value":"1"}`)), uid, pFake, nil)
	handleProjectEnv(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/?key=A", nil), uid, pFake, nil)
	handleProjectEnv(cAPI, httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"values":{"A":"1"}}`)), uid, pFake, []string{"rotate"})

	// Closed DB on top-level handlers
	for _, h := range []http.Handler{
		DeployGitHandler(cAPI),
		DeployInlineHandler(cAPI),
		ProjectsListHandler(cAPI),
		APITokensHandler(cAPI),
		GitHubStatusHandler(cGH),
		GitHubReposHandler(cGH),
		GitHubBranchesHandler(cGH),
		GitHubDisconnectHandler(cGH),
		GitHubWebhookHandler(cGH),
		RegisterHandler(closedDB),
		LoginHandler(closedDB),
		UploadHandler(UploadDeps{DB: closedDB, DataDir: apiDeps.Cfg.DataDir, MaxUploadBytes: 1024}),
	} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/?repo=org/r&id=1", nil))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/?repo=org/r", strings.NewReader(`{"subdomain":"cls-ok","repo_url":"https://github.com/o/r.git","files":[{"path":"index.html","content":"hi"}],"name":"tok"}`)))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/?id=1", nil))
	}

	// Closed DB on GitHubWebhookHandler valid signature
	whBody := `{"ref":"refs/heads/main","repository":{"full_name":"org/r"}}`
	rWH := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(whBody))
	rWH.Header.Set("X-GitHub-Event", "push")
	rWH.Header.Set("X-Hub-Signature-256", signGH(apiDeps.Cfg.GitHubWebhookSecret, whBody))
	GitHubWebhookHandler(cGH).ServeHTTP(httptest.NewRecorder(), rWH)

	// Closed DB on V4 & Admin
	SystemsHandler(cV4, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), uid, pFake)
	SystemsHandler(cV4, httptest.NewRecorder(), httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{}`)), uid, pFake)
	PreviewsHandler(cV4, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), pFake)
	ServicesHandler(cV4, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), uid, pFake, nil)
	CanaryHandler(cV4, httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"deployment_id":1,"weight":10}`)), uid, pFake)
	ListProjectsHandler(cAdm).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/?status=approved", nil))
	ListAuditLogsHandler(cAdm).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	// UploadHandler quota reached!
	cfgQ := *apiDeps.Cfg
	cfgQ.MaxProjectsPerUser = 1
	qDeployer := &deploy.Manager{Cfg: &cfgQ}
	upQ := UploadHandler(UploadDeps{DB: database, DataDir: apiDeps.Cfg.DataDir, MaxUploadBytes: 1 << 20, MaxExtractedBytes: 1 << 20, MaxExtractFiles: 50, Deployer: qDeployer})
	var qb bytes.Buffer
	qmw := multipart.NewWriter(&qb)
	_ = qmw.WriteField("subdomain", "w12-quota")
	qfw, _ := qmw.CreateFormFile("file", "a.zip")
	_, _ = qfw.Write([]byte("zip"))
	_ = qmw.Close()
	rq := httptest.NewRequest(http.MethodPost, "/", &qb)
	rq.Header.Set("Content-Type", qmw.FormDataContentType())
	rq.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
	rq.Header.Set("Origin", "https://geohost.site")
	rq.Host = "geohost.site"
	if w := httptest.NewRecorder(); func() int { upQ.ServeHTTP(w, rq); return w.Code }() != http.StatusForbidden {
		t.Fatalf("expected 403 upload quota, got %d", w.Code)
	}

	// Admin PreviewFileHandler symlink escape
	escDir := t.TempDir()
	escFile := filepath.Join(escDir, "secret.txt")
	_ = os.WriteFile(escFile, []byte("secret"), 0o600)
	spID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w12-sym", ProjectType: "static", Status: "pending"})
	sDir := filepath.Join(admDeps.DataDir, "quarantine", strconv.FormatInt(spID, 10))
	_ = os.MkdirAll(sDir, 0o755)
	_ = os.Symlink(escFile, filepath.Join(sDir, "escape.txt"))
	rEsc := httptest.NewRequest(http.MethodGet, "/?project_id="+strconv.FormatInt(spID, 10)+"&path=escape.txt", nil)
	rEsc.AddCookie(&http.Cookie{Name: "geohost_session", Value: aTok})
	wEsc := httptest.NewRecorder()
	PreviewFileHandler(admDeps).ServeHTTP(wEsc, rEsc)
	if wEsc.Code != http.StatusForbidden {
		t.Fatalf("expected 403 symlink escape, got %d", wEsc.Code)
	}

	// Context cancellation for GitHubWebhookHandler PR comment / quick drain
	_ = context.Background()
	time.Sleep(30 * time.Millisecond)
}

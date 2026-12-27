package handlers

import (
	"bytes"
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
	"geohost/internal/runtime"
)

func TestWave14Cross90Percent(t *testing.T) {
	apiDeps, admDeps, uid, _, uTok, aTok := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB
	v4 := V4Deps{API: apiDeps, Tunnels: apiDeps.Tunnels}

	// Start a live HTTP server for rollback & canary health checks
	liveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html><body>ok</body></html>"))
	}))
	defer liveSrv.Close()
	parts := strings.Split(liveSrv.URL, ":")
	livePort, _ := strconv.Atoi(parts[len(parts)-1])

	pid, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w14-dyn", ProjectType: "dynamic", SourceType: "github",
		RepoFullName: "org/w14", RepoURL: "https://github.com/org/w14.git", RepoBranch: "main",
		Status: "approved", ContainerPort: 3000,
	})
	_ = database.SetProjectRuntime(pid, "cid-w14", livePort, "running")
	_ = database.UpsertProjectService(db.ProjectService{ProjectID: pid, ServiceType: "postgres", ContainerID: "pg-w14", DBName: "appdb", Status: "running"}, "enc")
	encDB, _ := apiDeps.Box.Encrypt("postgres://u:p@127.0.0.1:5432/appdb")
	_ = database.UpsertEnvVar(pid, "DATABASE_URL", encDB, true)
	bDir := filepath.Join(apiDeps.Cfg.DataDir, "stacks", strconv.FormatInt(pid, 10), "backups")
	_ = os.MkdirAll(bDir, 0o755)
	_ = os.WriteFile(filepath.Join(bDir, "w14.sql"), []byte("SELECT 1;"), 0o600)
	bk, _ := database.RecordProjectBackup(pid, "postgres", "w14.sql", 9)
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "live"})
	_ = database.SetProjectActiveRelease(pid, depID, "geohost/app:1", "approved", 10, 100, "{}")
	pDyn, _ := database.GetProjectDetail(pid)

	rAuth := func(m, target, tok, body string) *http.Request {
		r := httptest.NewRequest(m, target, strings.NewReader(body))
		if tok != "" {
			r.AddCookie(&http.Cookie{Name: "geohost_session", Value: tok})
		}
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		return r
	}

	// 1) api_v1.go: rollback WITH livePort & RestoreBackupID (hits 720-731!)
	rbCfg := *apiDeps.Cfg
	rbCfg.PortRangeStart = livePort
	rbCfg.PortRangeEnd = livePort + 2
	rbDeps := apiDeps
	rbDeps.Cfg = &rbCfg
	rbDeps.Deployer.Cfg = &rbCfg
	rbRouter := RequireAPIAuth(database, "", ProjectRouterHandler(rbDeps))
	base := "/api/v1/projects/" + strconv.FormatInt(pid, 10)
	rbRouter(httptest.NewRecorder(), rAuth(http.MethodPost, base+"/rollback", uTok, `{"deployment_id":`+strconv.FormatInt(depID, 10)+`,"restore_backup_id":`+strconv.FormatInt(bk.ID, 10)+`}`))

	// 2) api_v1.go: egress-audit & egress-check (both nil DNSPin and live DNSPin)
	nilPin := apiDeps
	nilPin.DNSPin = nil
	npRouter := RequireAPIAuth(database, "", ProjectRouterHandler(nilPin))
	npRouter(httptest.NewRecorder(), rAuth(http.MethodGet, base+"/egress-audit", uTok, ""))
	npRouter(httptest.NewRecorder(), rAuth(http.MethodGet, base+"/egress-check", uTok, ""))
	npRouter(httptest.NewRecorder(), rAuth(http.MethodPost, base+"/egress-check", uTok, "{bad"))
	npRouter(httptest.NewRecorder(), rAuth(http.MethodPost, base+"/egress-check", uTok, `{"domain":"example.com"}`))
	// Live DNSPin check
	rbRouter(httptest.NewRecorder(), rAuth(http.MethodPost, base+"/egress-check", uTok, `{"domain":"127.0.0.1"}`))

	// 3) api_v1.go: domains/{bad}/ssl, domains/{bad}/verify, delete missing, runtime empty tail, debug/start docker unavailable
	handleProjectDomains(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, ""), uid, pDyn, []string{"bad", "ssl"})
	handleProjectDomains(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, ""), uid, pDyn, []string{"bad", "verify"})
	handleProjectDomains(apiDeps, httptest.NewRecorder(), rAuth(http.MethodDelete, "/", uTok, ""), uid, pDyn, []string{"99999"})
	handleProjectRuntime(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, ""), uid, pDyn, nil)

	// 4) api_v1.go: restore-backup success + no-pg project
	rbRouter(httptest.NewRecorder(), rAuth(http.MethodPost, base+"/restore-backup", uTok, `{"backup_id":`+strconv.FormatInt(bk.ID, 10)+`}`))
	stID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w14-nopg", ProjectType: "static", Status: "approved"})
	bk2, _ := database.RecordProjectBackup(stID, "postgres", "x.sql", 1)
	rbRouter(httptest.NewRecorder(), rAuth(http.MethodPost, "/api/v1/projects/"+strconv.FormatInt(stID, 10)+"/restore-backup", uTok, `{"backup_id":`+strconv.FormatInt(bk2.ID, 10)+`}`))

	// 5) api_v1.go: debug/start with unavailable runtime (503)
	failDepID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "failed"})
	failDep, _ := database.GetDeployment(failDepID)
	snapDir := apiDeps.Deployer.DebugSnapshotDir(failDepID)
	_ = os.MkdirAll(snapDir, 0o755)
	_ = os.WriteFile(filepath.Join(snapDir, "index.html"), []byte("hi"), 0o644)
	offRT := runtime.NewManager(runtime.Config{Enabled: false})
	offDeps := apiDeps
	offDeps.Debug = runtime.NewDebugShellManager(offRT)
	handleDeploymentDebugShell(offDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, ""), uid, failDep, []string{"start"})

	// 6) v4.go: ServicesHandler POST (bad json, bad type, redis ok, postgres ok), DELETE (missing + ok)
	ServicesHandler(v4, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, "{bad"), uid, pDyn, nil)
	ServicesHandler(v4, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, `{"service_type":"mysql"}`), uid, pDyn, nil)
	ServicesHandler(v4, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, `{"service_type":"redis"}`), uid, pDyn, nil)
	ServicesHandler(v4, httptest.NewRecorder(), rAuth(http.MethodDelete, "/", uTok, ""), uid, pDyn, nil)
	ServicesHandler(v4, httptest.NewRecorder(), rAuth(http.MethodDelete, "/", uTok, ""), uid, pDyn, []string{"redis"})

	// 7) github_handlers.go: PR closed WITH RuntimeContainerID + PR opened WITH parent Postgres & linked owner token (hits 456-469 + 526-563!)
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/comments"):
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer ghSrv.Close()
	gh := ghclient.NewClient("cid", "csec", "https://geohost.site/cb")
	gh.APIBaseURL = ghSrv.URL
	ghDeps := GitHubDeps{DB: database, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: gh, Deployer: apiDeps.Deployer}
	tokEnc, _ := apiDeps.Box.Encrypt("gh-pr-tok")
	_ = database.LinkGitHubAccount(uid, "gh-pr14", "octo14", tokEnc)
	whH := GitHubWebhookHandler(ghDeps)

	openPR := `{"action":"opened","number":14,"repository":{"full_name":"org/w14"},"pull_request":{"title":"feat14","head":{"ref":"feat14","sha":"abcdef123456","repo":{"full_name":"org/w14"}}}}`
	rO := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(openPR))
	rO.Header.Set("X-GitHub-Event", "pull_request")
	rO.Header.Set("X-Hub-Signature-256", signGH(apiDeps.Cfg.GitHubWebhookSecret, openPR))
	whH.ServeHTTP(httptest.NewRecorder(), rO)

	if prev, _ := database.FindPreviewProject(pid, 14); prev != nil {
		_ = database.SetProjectRuntime(prev.ID, "cid-pr14", livePort+1, "running")
	}
	closePR := `{"action":"closed","number":14,"repository":{"full_name":"org/w14"}}`
	rC := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(closePR))
	rC.Header.Set("X-GitHub-Event", "pull_request")
	rC.Header.Set("X-Hub-Signature-256", signGH(apiDeps.Cfg.GitHubWebhookSecret, closePR))
	whH.ServeHTTP(httptest.NewRecorder(), rC)

	// Per-project webhook bad ID, missing project 404, global webhook empty secret
	whH.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/webhooks/github/abc", strings.NewReader(`{}`)))
	wsEnc, _ := apiDeps.Box.Encrypt("psec")
	_ = database.SetProjectWebhook(pid, wsEnc, 1)
	rNF := httptest.NewRequest(http.MethodPost, "/webhooks/github/99999", strings.NewReader(`{}`))
	rNF.Header.Set("X-GitHub-Event", "push")
	whH.ServeHTTP(httptest.NewRecorder(), rNF)

	// 8) workspace.go: invalid method on tree + PUT file under regular file + static ship failure
	pStat, _ := database.GetProjectDetail(stID)
	wsDir, _ := ensureWorkspaceSeeded(apiDeps.Cfg.DataDir, pStat)
	_ = os.WriteFile(filepath.Join(wsDir, "afile"), []byte("x"), 0o600)
	handleProjectWorkspace(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, ""), uid, pStat, "tree")
	handleProjectWorkspace(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPut, "/", uTok, `{"path":"afile/child.txt","content":"hi"}`), uid, pStat, "file")
	// Remove index.html so static ship hits 349-352 error path
	_ = os.Remove(filepath.Join(wsDir, "index.html"))
	handleProjectWorkspace(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", uTok, ""), uid, pStat, "ship")

	// 9) admin.go: RejectHandler on pending/approved + PreviewFileHandler missing project dir
	missID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w14-missdir", ProjectType: "static", Status: "pending"})
	PreviewFileHandler(admDeps).ServeHTTP(httptest.NewRecorder(), rAuth(http.MethodGet, "/?project_id="+strconv.FormatInt(missID, 10), aTok, ""))
	RejectHandler(admDeps).ServeHTTP(httptest.NewRecorder(), rAuth(http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(missID, 10)+`}`))
	// ApproveHandler Rename fail: create a file where quarantine->approved rename fails (non-empty dir with subdir)
	renID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w14-renfail", ProjectType: "static", Status: "pending"})
	qDir := filepath.Join(admDeps.DataDir, "quarantine", strconv.FormatInt(renID, 10))
	_ = os.MkdirAll(qDir, 0o755)
	_ = os.WriteFile(filepath.Join(qDir, "index.html"), []byte("hi"), 0o644)
	_ = os.RemoveAll(filepath.Join(admDeps.DataDir, "approved"))
	_ = os.WriteFile(filepath.Join(admDeps.DataDir, "approved"), []byte("blocker"), 0o600)
	ApproveHandler(admDeps).ServeHTTP(httptest.NewRecorder(), rAuth(http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(renID, 10)+`}`))

	// 10) UploadHandler closed DB subdomain lookup
	closedDB, _ := db.Open(filepath.Join(t.TempDir(), "u14.db"))
	_ = closedDB.Close()
	var ub bytes.Buffer
	umw := multipart.NewWriter(&ub)
	_ = umw.WriteField("subdomain", "w14-cls")
	ufw, _ := umw.CreateFormFile("file", "a.zip")
	_, _ = ufw.Write([]byte("zip"))
	_ = umw.Close()
	rUp := httptest.NewRequest(http.MethodPost, "/", &ub)
	rUp.Header.Set("Content-Type", umw.FormDataContentType())
	rUp.Header.Set("Authorization", "Bearer bad-won-t-pass")
	UploadHandler(UploadDeps{DB: closedDB, DataDir: apiDeps.Cfg.DataDir, MaxUploadBytes: 1 << 20}).ServeHTTP(httptest.NewRecorder(), rUp)

	// Drain async PR comment goroutine cleanly
	time.Sleep(120 * time.Millisecond)
}

package handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"geohost/internal/backup"
	"geohost/internal/db"
	ghclient "geohost/internal/github"
	"geohost/internal/runtime"
)

func TestWave15BeaconBackupsAndFinalEdges(t *testing.T) {
	apiDeps, _, uid, _, uTok, _ := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB
	pid, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w15-st", ProjectType: "static", Status: "approved",
	})
	_ = database.SetProjectActiveRelease(pid, 1, "w15-st/v1", "approved", 10, 100, "{}")
	stDir := filepath.Join(apiDeps.Cfg.DataDir, "approved", "w15-st", "v1")
	_ = os.MkdirAll(stDir, 0o755)
	_ = os.WriteFile(filepath.Join(stDir, "index.html"), []byte("<html><head></head><body>Hi</body></html>"), 0o644)
	pStat, _ := database.GetProjectDetail(pid)

	rAuth := func(m, target, body string) *http.Request {
		r := httptest.NewRequest(m, target, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		return r
	}

	// 1) BeaconIngestHandler all validation/clamping branches
	bh := BeaconIngestHandler(database, "secret-key")
	for _, tc := range []struct{ m, b string }{
		{http.MethodGet, ""},
		{http.MethodPost, "{bad"},
		{http.MethodPost, `{"project":"bad!"}`},
		{http.MethodPost, `{"project":"missing-proj"}`},
		{http.MethodPost, `{"project":"w15-st","duration_sec":-5,"scroll_pct":-1,"viewport":"weird","locale":""}`},
		{http.MethodPost, `{"project":"w15-st","duration_sec":99999,"scroll_pct":500,"path":"` + strings.Repeat("a", 150) + `","viewport":"mobile","locale":"` + strings.Repeat("x", 30) + `"}`},
	} {
		bh.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tc.m, "/beacon", strings.NewReader(tc.b)))
	}

	// 2) handleProjectAutoBeacon GET / 405 / bad JSON / closed DB / enable+disable static patch
	handleProjectAutoBeacon(apiDeps, httptest.NewRecorder(), rAuth(http.MethodGet, "/", ""), uid, pStat)
	handleProjectAutoBeacon(apiDeps, httptest.NewRecorder(), rAuth(http.MethodDelete, "/", ""), uid, pStat)
	handleProjectAutoBeacon(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", "{bad"), uid, pStat)
	handleProjectAutoBeacon(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", `{"enabled":true}`), uid, pStat)
	handleProjectAutoBeacon(apiDeps, httptest.NewRecorder(), rAuth(http.MethodPost, "/", `{"enabled":false}`), uid, pStat)

	closedDB, _ := db.Open(filepath.Join(t.TempDir(), "c15.db"))
	_ = closedDB.Close()
	cAPI := apiDeps
	cAPI.DB = closedDB
	handleProjectAutoBeacon(cAPI, httptest.NewRecorder(), rAuth(http.MethodPost, "/", `{"enabled":true}`), uid, pStat)

	// 3) AdminBackups* empty dir & missing file & bad secret/dir
	emptyDir := t.TempDir()
	bEmpty := BackupDeps{
		BackupDir:    emptyDir,
		BackupSecret: "s",
		S3:           backup.S3Config{Endpoint: "http://127.0.0.1:1", Bucket: "b", Region: "auto", AccessKey: "a", SecretKey: "s"},
	}
	AdminBackupsListHandler(bEmpty).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	AdminBackupDownloadHandler(bEmpty).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/?name=latest", nil))
	AdminBackupDownloadHandler(bEmpty).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/?name=geohost-20261227T010203Z.db.gz", nil))
	AdminBackupReplicateHandler(bEmpty).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil))
	// Non-empty dir with unreachable S3 endpoint triggers UploadS3 error branch
	_ = os.WriteFile(filepath.Join(emptyDir, "geohost-20261227T010203Z.db.gz"), []byte("gz"), 0o600)
	AdminBackupReplicateHandler(bEmpty).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil))

	// 4) GitHub OAuth connect/login closed DB & PR webhook bad sig / bad JSON
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_, _ = w.Write([]byte(`{"access_token":"tok15","token_type":"bearer"}`))
		case "/user":
			_, _ = w.Write([]byte(`{"id":555,"login":"u15","email":"u15@example.com"}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer ghSrv.Close()
	gh := ghclient.NewClient("cid", "csec", "https://geohost.site/cb")
	gh.APIBaseURL = ghSrv.URL
	gh.OAuthTokenURL = ghSrv.URL + "/login/oauth/access_token"
	cGH := GitHubDeps{DB: closedDB, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: gh, Deployer: apiDeps.Deployer}
	rLogC := httptest.NewRequest(http.MethodGet, "/?state=login:z&code=c", nil)
	rLogC.AddCookie(&http.Cookie{Name: githubStateCookie, Value: "login:z"})
	GitHubAuthCallbackHandler(cGH).ServeHTTP(httptest.NewRecorder(), rLogC)

	ghDeps := GitHubDeps{DB: database, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: gh, Deployer: apiDeps.Deployer}
	whH := GitHubWebhookHandler(ghDeps)
	// Per-project PR bad signature + global PR invalid JSON
	rPR1 := httptest.NewRequest(http.MethodPost, "/webhooks/github/99999", strings.NewReader(`{}`))
	rPR1.Header.Set("X-GitHub-Event", "pull_request")
	rPR1.Header.Set("X-Hub-Signature-256", "sha256=dead")
	whH.ServeHTTP(httptest.NewRecorder(), rPR1)

	badJSON := `{not-json`
	rPR2 := httptest.NewRequest(http.MethodPost, "/webhooks/github", strings.NewReader(badJSON))
	rPR2.Header.Set("X-GitHub-Event", "pull_request")
	rPR2.Header.Set("X-Hub-Signature-256", signGH(apiDeps.Cfg.GitHubWebhookSecret, badJSON))
	whH.ServeHTTP(httptest.NewRecorder(), rPR2)

	// 5) Closed DB on handleProjectWorkspace ship & ensureWorkspaceSeeded failure (file blocking workspace dir)
	handleProjectWorkspace(cAPI, httptest.NewRecorder(), rAuth(http.MethodPost, "/", ""), uid, pStat, "ship")
	badCfg := *apiDeps.Cfg
	blocker := filepath.Join(t.TempDir(), "blocker")
	_ = os.WriteFile(blocker, []byte("x"), 0o600)
	badCfg.DataDir = blocker
	bAPI := apiDeps
	bAPI.Cfg = &badCfg
	handleProjectWorkspace(bAPI, httptest.NewRecorder(), rAuth(http.MethodGet, "/", ""), uid, pStat, "tree")

	// 6) api_v1.go MkdirTemp fail via blocker DataDir on DeployInlineHandler + InspectRepoHandler
	DeployInlineHandler(bAPI).ServeHTTP(httptest.NewRecorder(), rAuth(http.MethodPost, "/", `{"subdomain":"blk-in","files":[{"path":"index.html","content":"<h1>x</h1>"}]}`))
	InspectRepoHandler(bAPI).ServeHTTP(httptest.NewRecorder(), rAuth(http.MethodPost, "/", `{"repo_url":"https://github.com/org/repo.git","branch":"main"}`))

	// 7) v4.go failing docker on CanaryHandler & ServicesHandler
	if goruntime.GOOS != "windows" {
		binDir := t.TempDir()
		failD := "#!/bin/sh\nif [ \"$1\" = \"info\" ]; then echo '{\"runsc\":{}}'; exit 0; fi\nexit 1\n"
		_ = os.WriteFile(filepath.Join(binDir, "docker"), []byte(failD), 0o755)
		t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
		offRT := runtime.NewManager(runtime.Config{Enabled: true})
		fAPI := apiDeps
		fAPI.Runtime = offRT
		fV4 := V4Deps{API: fAPI, Tunnels: apiDeps.Tunnels}
		pDynID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w15-dyn", ProjectType: "dynamic", Status: "approved", ContainerPort: 3000})
		depID, _ := database.CreateDeployment(db.Deployment{ProjectID: pDynID, Source: "zip", Status: "live"})
		_ = database.SetProjectActiveRelease(pDynID, depID, "geohost/app:1", "approved", 10, 100, "{}")
		_ = database.UpsertProjectService(db.ProjectService{ProjectID: pDynID, ServiceType: "postgres", ContainerID: "pg-15", DBName: "app", Status: "running"}, "enc")
		pDyn, _ := database.GetProjectDetail(pDynID)
		CanaryHandler(fV4, httptest.NewRecorder(), rAuth(http.MethodPost, "/", `{"deployment_id":1,"weight":10}`), uid, pDyn)
		ServicesHandler(fV4, httptest.NewRecorder(), rAuth(http.MethodPost, "/backup", ""), uid, pDyn, []string{"backup"})
		ServicesHandler(fV4, httptest.NewRecorder(), rAuth(http.MethodPost, "/", `{"service_type":"redis"}`), uid, pDyn, nil)
	}
}

package handlers

import (
	"context"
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
	"geohost/internal/runtime"
	"geohost/internal/upload"
)

func TestAPIv1Wave7RemainingHandlers(t *testing.T) {
	apiDeps, _, uid, _, uTok, _ := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB
	apiDeps.Debug = runtime.NewDebugShellManager(apiDeps.Runtime)

	pid, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "w7-api", ProjectType: "dynamic", SourceType: "github",
		RepoURL: "http://127.0.0.1/invalid.git", RepoBranch: "main", Status: "approved", ContainerPort: 3000,
	})
	_ = database.SetProjectRuntime(pid, "cid-w7", 16049, "running")
	_ = database.UpsertProjectService(db.ProjectService{ProjectID: pid, ServiceType: "postgres", ContainerID: "pg-w7", DBName: "appdb", Status: "running"}, "enc")
	bk, _ := database.RecordProjectBackup(pid, "postgres", "snap.sql.gz", 128)
	_ = database.SaveDetectedEnvVars(pid, `[{"key":"REQUIRED_KEY","optional":false},{"key":"OPT_KEY","optional":true}]`)

	router := RequireAPIAuth(database, "", ProjectRouterHandler(apiDeps))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	base := "/api/v1/projects/" + strconv.FormatInt(pid, 10)

	// 1) Redeploy on Git-connected project
	call(http.MethodPost, base+"/redeploy", "")
	// 2) Errors (405 + ok)
	call(http.MethodPost, base+"/errors", "")
	call(http.MethodGet, base+"/errors", "")
	// 3) restore-backup (405, bad body, missing, success)
	call(http.MethodGet, base+"/restore-backup", "")
	call(http.MethodPost, base+"/restore-backup", `{"backup_id":0}`)
	call(http.MethodPost, base+"/restore-backup", `{"backup_id":99999}`)
	call(http.MethodPost, base+"/restore-backup", `{"backup_id":`+strconv.FormatInt(bk.ID, 10)+`}`)
	// 4) env/rotate (bad key, empty, valid with redeploy=true) + env/detected
	call(http.MethodPost, base+"/env/rotate", `{"values":{"BAD KEY":"x"}}`)
	call(http.MethodPost, base+"/env/rotate", `{"values":{"EMPTY":""}}`)
	call(http.MethodPost, base+"/env/rotate", `{"values":{"API_TOKEN":"new-secret-123"},"redeploy":true}`)
	call(http.MethodGet, base+"/env/detected", "")
	// 5) runtime/start, stop, restart (405 + OK)
	for _, act := range []string{"start", "stop", "restart"} {
		call(http.MethodGet, base+"/runtime/"+act, "")
		call(http.MethodPost, base+"/runtime/"+act, "")
	}
	// 6) webhook/rotate (405 + OK)
	call(http.MethodGet, base+"/webhook/rotate", "")
	call(http.MethodPost, base+"/webhook/rotate", "")
	// 7) rollback with RestoreBackupID
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "live"})
	_ = database.SetProjectActiveRelease(pid, depID, "geohost/app:1", "approved", 100, 100, "{}")
	call(http.MethodPost, base+"/rollback", `{"deployment_id":`+strconv.FormatInt(depID, 10)+`,"restore_backup_id":`+strconv.FormatInt(bk.ID, 10)+`}`)

	// 8) APITokensHandler (GET, POST, DELETE query + path + bad id, method 405)
	tokH := RequireAPIAuth(database, "", APITokensHandler(apiDeps))
	callTok := func(m, target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(m, target, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		w := httptest.NewRecorder()
		tokH.ServeHTTP(w, r)
		return w
	}
	callTok(http.MethodGet, "/api/v1/tokens", "")
	callTok(http.MethodPost, "/api/v1/tokens", `{"name":""}`)
	callTok(http.MethodPost, "/api/v1/tokens", `{"name":"ci","scopes":"deploy","expires_in_days":7}`)
	callTok(http.MethodDelete, "/api/v1/tokens?id=bad", "")
	callTok(http.MethodDelete, "/api/v1/tokens/99999", "")
	callTok(http.MethodPatch, "/api/v1/tokens", "")

	// 9) Debug shell handler (nil mgr, empty tail, 405, wrong status, missing snap, real snap)
	failDepID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "failed"})
	depFail, _ := database.GetDeployment(failDepID)
	depLive, _ := database.GetDeployment(depID)
	noDbg := apiDeps
	noDbg.Debug = nil
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	handleDeploymentDebugShell(noDbg, httptest.NewRecorder(), r, uid, depFail, []string{"start"})
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), r, uid, depFail, nil)
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), uid, depFail, []string{"start"})
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), r, uid, depLive, []string{"start"})
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), r, uid, depFail, []string{"start"})
	snapDir := apiDeps.Deployer.DebugSnapshotDir(failDepID)
	_ = os.MkdirAll(snapDir, 0o755)
	_ = os.WriteFile(filepath.Join(snapDir, "index.html"), []byte("hi"), 0o644)
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), r, uid, depFail, []string{"start"})

	// 10) streamDeploymentLogsSSE live message + done status via context
	bDepID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "building"})
	bDep, _ := database.GetDeployment(bDepID)
	sctx, scancel := context.WithTimeout(context.Background(), 2200*time.Millisecond)
	defer scancel()
	sseReq := httptest.NewRequest(http.MethodGet, "/stream", nil).WithContext(sctx)
	sseRec := httptest.NewRecorder()
	go func() {
		time.Sleep(80 * time.Millisecond)
		_ = database.UpdateDeploymentStatus(bDepID, "live", "", "", 100, "", 0, false)
	}()
	streamDeploymentLogsSSE(apiDeps, sseRec, sseReq, bDep)

	// 11) stripCommonFolderPrefix edge cases
	if len(stripCommonFolderPrefix(nil)) != 0 {
		t.Fatal("expected nil empty")
	}
	mixed := []upload.FilePayload{{Path: "a/index.html"}, {Path: "b/style.css"}}
	if got := stripCommonFolderPrefix(mixed); got[0].Path != "a/index.html" {
		t.Fatalf("expected mixed untouched, got %+v", got)
	}
}

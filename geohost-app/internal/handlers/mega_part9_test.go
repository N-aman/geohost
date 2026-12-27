package handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

func TestWorkspaceCopyEnvQuotaAndDebugExecClose(t *testing.T) {
	apiDeps, _, uid, _, uTok, _ := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB
	apiDeps.Debug = runtime.NewDebugShellManager(apiDeps.Runtime)

	// 1) copyWorkspaceDir skips .git, node_modules, symlinks, oversized files
	src := t.TempDir()
	dst := t.TempDir()
	_ = os.MkdirAll(filepath.Join(src, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(src, ".git", "config"), []byte("x"), 0o600)
	_ = os.MkdirAll(filepath.Join(src, "node_modules"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "node_modules", "a.js"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(src, "index.html"), []byte("<h1>ws</h1>"), 0o600)
	_ = os.WriteFile(filepath.Join(src, "huge.bin"), make([]byte, maxWorkspaceFileSize+10), 0o600)
	_ = os.Symlink(filepath.Join(src, "index.html"), filepath.Join(src, "sym.html"))
	if err := copyWorkspaceDir(src, dst); err != nil {
		t.Fatalf("copyWorkspaceDir failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "index.html")); err != nil {
		t.Fatal("expected index.html copied")
	}
	if _, err := os.Stat(filepath.Join(dst, ".git")); !os.IsNotExist(err) {
		t.Fatal("expected .git skipped")
	}

	// 2) Env vars CRUD + quota + bulk + delete
	cfgCopy := *apiDeps.Cfg
	cfgCopy.MaxEnvVarsPerProj = 2
	envDeps := apiDeps
	envDeps.Cfg = &cfgCopy
	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w9-env", ProjectType: "static", Status: "approved"})
	router := RequireAPIAuth(database, "", ProjectRouterHandler(envDeps))
	call := func(m, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(m, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	base := "/api/v1/projects/" + strconv.FormatInt(pid, 10)
	call(http.MethodPost, base+"/env", `{"key":"K1","value":"v1","scope":"runtime"}`)
	call(http.MethodPost, base+"/env", `{"key":"K2","value":"v2","scope":"build"}`)
	if rec := call(http.MethodPost, base+"/env", `{"key":"K3","value":"v3"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("expected env quota 403, got %d", rec.Code)
	}
	call(http.MethodPost, base+"/env", `{"dotenv":"BAD KEY=1\nGOOD_KEY=val\n"}`)
	call(http.MethodDelete, base+"/env/bad%20key", "")
	call(http.MethodDelete, base+"/env/K1", "")
	call(http.MethodGet, base+"/env", "")

	// 3) Debug exec & close branches
	failID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "github", Status: "failed"})
	depFail, _ := database.GetDeployment(failID)
	req := func(m, body string) *http.Request {
		r := httptest.NewRequest(m, "/", strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		return r
	}
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), req(http.MethodPost, `{"session_id":"missing","command":"ls"}`), uid, depFail, []string{"exec"})
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), req(http.MethodGet, ""), uid, depFail, []string{"exec"})
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), req(http.MethodPost, `{"session_id":"missing"}`), uid, depFail, []string{"close"})
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), req(http.MethodGet, ""), uid, depFail, []string{"close"})
	handleDeploymentDebugShell(apiDeps, httptest.NewRecorder(), req(http.MethodPost, ""), uid, depFail, []string{"unknown"})
}

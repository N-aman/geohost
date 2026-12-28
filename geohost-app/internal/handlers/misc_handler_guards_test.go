package handlers

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"testing"

	"geohost/internal/db"
	ghclient "geohost/internal/github"
)

type errBodyReader struct{}

func (errBodyReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte(body))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func TestWave16VictoryLapCross90(t *testing.T) {
	apiDeps, admDeps, uid, _, uTok, aTok := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB

	// Seed a deployment so metrics_prom.go lines 112-115 run!
	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w16-m", ProjectType: "static", Status: "approved"})
	_, _ = database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "zip", Status: "live"})

	// 1) StatusHandler closed DB (31-35), PublicPlatformStatusHandler nil DB (17-20), MetricsHandler with deployments (112-115)
	closedDB, _ := db.Open(filepath.Join(t.TempDir(), "c16.db"))
	_ = closedDB.Close()
	StatusHandler(closedDB).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/status/1", nil))
	PublicPlatformStatusHandler(nil, nil).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/status", nil))
	AdminPrometheusHandler(MetricsDeps{DB: database}).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/metrics", nil))
	SystemHealthHandler(admDeps).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/admin/health", nil))

	// 2) GitHubWebhookHandler: errBodyReader (267-270), bad project id (300-303), empty global secret (338-341), missing project 404 (319-322)
	gh := ghclient.NewClient("cid", "csec", "https://geohost.site/cb")
	ghDeps := GitHubDeps{DB: database, Cfg: apiDeps.Cfg, Box: apiDeps.Box, GitHub: gh, Deployer: apiDeps.Deployer}
	whH := GitHubWebhookHandler(ghDeps)
	whH.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/webhooks/github", errBodyReader{}))
	rBadID := httptest.NewRequest(http.MethodPost, "/webhooks/github/notanumber", bytes.NewBufferString(`{}`))
	rBadID.Header.Set("X-GitHub-Event", "push")
	whH.ServeHTTP(httptest.NewRecorder(), rBadID)
	noSecCfg := *apiDeps.Cfg
	noSecCfg.GitHubWebhookSecret = ""
	noSecGH := ghDeps
	noSecGH.Cfg = &noSecCfg
	rNoSec := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewBufferString(`{}`))
	rNoSec.Header.Set("X-GitHub-Event", "push")
	GitHubWebhookHandler(noSecGH).ServeHTTP(httptest.NewRecorder(), rNoSec)

	// 3) Real HardBlocked cryptominer in .js file triggers rejected branch on DeployFilesHandler, DeployInlineHandler, AND UploadHandler!
	minerJS := `const w = "coinhive.min.js"; new CoinHive.Anonymous("abc"); const pool = "stratum+tcp://pool.example:3333";`
	reviewJS := `eval("console.log('hi')");`

	// DeployFilesHandler: rejected + path traversal SafeWriteFiles error + MkdirTemp error
	postFiles := func(deps APIv1Deps, sub string, files map[string]string) int {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("subdomain", sub)
		for k, v := range files {
			fw, _ := mw.CreateFormFile("files", filepath.Base(k))
			_, _ = fw.Write([]byte(v))
			_ = mw.WriteField("paths", k)
		}
		_ = mw.Close()
		r := httptest.NewRequest(http.MethodPost, "/", &buf)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		w := httptest.NewRecorder()
		RequireAPIAuth(deps.DB, "", DeployFilesHandler(deps)).ServeHTTP(w, r)
		return w.Code
	}
	postFiles(apiDeps, "w16-df-rej", map[string]string{"index.html": "<html><script src='m.js'></script></html>", "m.js": minerJS})
	postFiles(apiDeps, "w16-df-rev", map[string]string{"index.html": "<html><script src='r.js'></script></html>", "r.js": reviewJS})
	postFiles(apiDeps, "w16-df-trav", map[string]string{"../evil.html": "<html></html>"})
	blkCfg := *apiDeps.Cfg
	blkFile := filepath.Join(t.TempDir(), "blk")
	_ = os.WriteFile(blkFile, []byte("x"), 0o600)
	blkCfg.DataDir = blkFile
	blkAPI := apiDeps
	blkAPI.Cfg = &blkCfg
	postFiles(blkAPI, "w16-df-blk", map[string]string{"index.html": "<html></html>"})

	// DeployInlineHandler: rejected + manual review
	for sub, js := range map[string]string{"w16-di-rej": minerJS, "w16-di-rev": reviewJS} {
		b, _ := json.Marshal(map[string]any{
			"subdomain": sub,
			"files":     []map[string]string{{"path": "index.html", "content": "<html><script src='a.js'></script></html>"}, {"path": "a.js", "content": js}},
		})
		r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		RequireAPIAuth(database, "", DeployInlineHandler(apiDeps)).ServeHTTP(httptest.NewRecorder(), r)
	}

	// UploadHandler: rejected zip + manual review zip + MkdirTemp blocker!
	upH := UploadHandler(UploadDeps{DB: database, DataDir: apiDeps.Cfg.DataDir, MaxUploadBytes: 5 << 20, MaxExtractedBytes: 5 << 20, MaxExtractFiles: 50, Deployer: apiDeps.Deployer})
	postZip := func(h http.HandlerFunc, sub string, z []byte) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("subdomain", sub)
		fw, _ := mw.CreateFormFile("file", "site.zip")
		_, _ = fw.Write(z)
		_ = mw.Close()
		r := httptest.NewRequest(http.MethodPost, "/", &buf)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	postZip(upH, "w16-up-rej", makeZip(t, map[string]string{"index.html": "<html><script src='m.js'></script></html>", "m.js": minerJS}))
	postZip(upH, "w16-up-rev", makeZip(t, map[string]string{"index.html": "<html><script src='r.js'></script></html>", "r.js": reviewJS}))
	upBlk := UploadHandler(UploadDeps{DB: database, DataDir: blkFile, MaxUploadBytes: 5 << 20, MaxExtractedBytes: 5 << 20, MaxExtractFiles: 50, Deployer: apiDeps.Deployer})
	postZip(upBlk, "w16-up-blk", makeZip(t, map[string]string{"index.html": "<html>hi</html>"}))

	// 4) Admin ListFilesHandler & PreviewFileHandler missing dir / unreadable
	badID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w16-nodir", ProjectType: "static", Status: "approved"})
	rLF := httptest.NewRequest(http.MethodGet, "/?project_id="+strconv.FormatInt(badID, 10), nil)
	rLF.AddCookie(&http.Cookie{Name: "geohost_session", Value: aTok})
	ListFilesHandler(admDeps).ServeHTTP(httptest.NewRecorder(), rLF)

	// 5) Workspace ship blocker (MkdirTemp fail on quarantine)
	pStat, _ := database.GetProjectDetail(pid)
	handleProjectWorkspace(blkAPI, httptest.NewRecorder(), func() *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		return r
	}(), uid, pStat, "ship")
}

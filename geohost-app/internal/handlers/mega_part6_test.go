package handlers

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"

	"geohost/internal/cache"
	"geohost/internal/db"
	"geohost/internal/deploy"
	"geohost/internal/edgeproxy"
	"geohost/internal/ratelimit"
)

func TestAPIv1DeployMethodsAdminBrowseAuthAndResolve(t *testing.T) {
	apiDeps, admDeps, uid, _, uTok, aTok := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB

	authedReq := func(method, target, tok, body, ct string) *http.Request {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		if tok != "" {
			r.AddCookie(&http.Cookie{Name: "geohost_session", Value: tok})
		}
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		return r
	}

	// --- DeployFilesHandler (method, bad multipart, bad subdomain, no files, static OK, dynamic OK, rejected) ---
	dfH := RequireAPIAuth(database, "", DeployFilesHandler(apiDeps))
	rec := httptest.NewRecorder()
	DeployFilesHandler(apiDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	rec = httptest.NewRecorder()
	dfH.ServeHTTP(rec, authedReq(http.MethodPost, "/", uTok, "not-multipart", "text/plain"))

	makeMulti := func(sub, ptype string, files map[string]string) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("subdomain", sub)
		_ = mw.WriteField("project_type", ptype)
		for name, content := range files {
			fw, _ := mw.CreateFormFile("files", name)
			_, _ = fw.Write([]byte(content))
			_ = mw.WriteField("paths", "app/"+name)
		}
		_ = mw.Close()
		return &buf, mw.FormDataContentType()
	}
	b1, ct1 := makeMulti("bad!", "static", map[string]string{"index.html": "<h1>ok</h1>"})
	rec = httptest.NewRecorder()
	dfH.ServeHTTP(rec, authedReq(http.MethodPost, "/", uTok, b1.String(), ct1))
	b2, ct2 := makeMulti("df-empty", "static", nil)
	rec = httptest.NewRecorder()
	dfH.ServeHTTP(rec, authedReq(http.MethodPost, "/", uTok, b2.String(), ct2))
	b3, ct3 := makeMulti("df-stat-ok", "static", map[string]string{"index.html": "<!doctype html><html><body>Hello</body></html>"})
	rec = httptest.NewRecorder()
	dfH.ServeHTTP(rec, authedReq(http.MethodPost, "/", uTok, b3.String(), ct3))
	b4, ct4 := makeMulti("df-dyn-ok", "dynamic", map[string]string{"package.json": `{"name":"x","scripts":{"start":"node index.js"}}`, "index.js": "console.log('hi')"})
	rec = httptest.NewRecorder()
	dfH.ServeHTTP(rec, authedReq(http.MethodPost, "/", uTok, b4.String(), ct4))
	// Collision with existing subdomain
	b5, ct5 := makeMulti("df-stat-ok", "static", map[string]string{"index.html": "<h1>dup</h1>"})
	rec = httptest.NewRecorder()
	dfH.ServeHTTP(rec, authedReq(http.MethodPost, "/", uTok, b5.String(), ct5))

	// --- DeployInlineHandler (method, bad json, bad sub, dup sub, bad files, static ok, dynamic ok) ---
	diH := RequireAPIAuth(database, "", DeployInlineHandler(apiDeps))
	rec = httptest.NewRecorder()
	DeployInlineHandler(apiDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	for _, body := range []string{
		"{bad",
		`{"subdomain":"x"}`,
		`{"subdomain":"df-stat-ok","files":[{"path":"index.html","content":"hi"}]}`,
		`{"subdomain":"di-bad","files":[{"path":"../evil.html","content":"hi"}]}`,
		`{"subdomain":"di-stat-ok","is_public":false,"files":[{"path":"index.html","content":"<!doctype html><html><body>Inline</body></html>"}]}`,
		`{"subdomain":"di-dyn-ok","project_type":"dynamic","files":[{"path":"server.js","content":"console.log(1)"}]}`,
	} {
		rec = httptest.NewRecorder()
		diH.ServeHTTP(rec, authedReq(http.MethodPost, "/", uTok, body, "application/json"))
	}

	// --- DeployGitHandler (method, bad json, bad sub, dup sub, bad url, bad branch, valid with env_vars) ---
	dgH := RequireAPIAuth(database, "", DeployGitHandler(apiDeps))
	rec = httptest.NewRecorder()
	DeployGitHandler(apiDeps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	for _, body := range []string{
		"{bad",
		`{"subdomain":"!"}`,
		`{"subdomain":"df-stat-ok","repo_url":"https://github.com/a/b.git"}`,
		`{"subdomain":"dg-badurl","repo_url":"http://127.0.0.1/evil.git"}`,
		`{"subdomain":"dg-badbr","repo_url":"https://github.com/a/b.git","branch":"-evil"}`,
		`{"subdomain":"dg-ok","repo_full_name":"org/repo","branch":"main","is_public":false,"spa_fallback":false,"env_vars":{"APP_MODE":"prod","BAD KEY":"x","EMPTY":""}}`,
	} {
		rec = httptest.NewRecorder()
		dgH.ServeHTTP(rec, authedReq(http.MethodPost, "/", uTok, body, "application/json"))
	}

	// --- admin.go remaining (Delete, ListProjects, ListAuditLogs, ListFiles, PreviewFile, DynamicInspect) ---
	statID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "admw6-stat", ProjectType: "static", Status: "rejected"})
	statDir := filepath.Join(admDeps.DataDir, "approved", strconv.FormatInt(statID, 10))
	_ = os.MkdirAll(statDir, 0o755)
	_ = os.WriteFile(filepath.Join(statDir, "index.html"), []byte("<h1>preview</h1>"), 0o644)
	dynID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "admw6-dyn", ProjectType: "dynamic", Status: "approved", ContainerPort: 3000})
	_ = database.SetProjectRuntime(dynID, "cid-w6", 16044, "running")
	_ = database.SaveProjectProbe(dynID, `{"ok":true}`)

	delH := DeleteHandler(admDeps)
	lpH := ListProjectsHandler(admDeps)
	laH := ListAuditLogsHandler(admDeps)
	lfH := ListFilesHandler(admDeps)
	pfH := PreviewFileHandler(admDeps)
	diAdmH := DynamicInspectHandler(admDeps)

	rec = httptest.NewRecorder()
	delH.ServeHTTP(rec, authedReq(http.MethodGet, "/", aTok, "", ""))
	rec = httptest.NewRecorder()
	delH.ServeHTTP(rec, authedReq(http.MethodPost, "/", aTok, "{bad", "application/json"))
	rec = httptest.NewRecorder()
	delH.ServeHTTP(rec, authedReq(http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(dynID, 10)+`}`, "application/json"))
	rec = httptest.NewRecorder()
	lpH.ServeHTTP(rec, authedReq(http.MethodPost, "/", aTok, "", ""))
	rec = httptest.NewRecorder()
	lpH.ServeHTTP(rec, authedReq(http.MethodGet, "/?status=approved", aTok, "", ""))
	rec = httptest.NewRecorder()
	lpH.ServeHTTP(rec, authedReq(http.MethodGet, "/", aTok, "", ""))
	rec = httptest.NewRecorder()
	laH.ServeHTTP(rec, authedReq(http.MethodPost, "/", aTok, "", ""))
	rec = httptest.NewRecorder()
	laH.ServeHTTP(rec, authedReq(http.MethodGet, "/?limit=10", aTok, "", ""))
	rec = httptest.NewRecorder()
	lfH.ServeHTTP(rec, authedReq(http.MethodPost, "/", aTok, "", ""))
	rec = httptest.NewRecorder()
	lfH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id=0", aTok, "", ""))
	rec = httptest.NewRecorder()
	lfH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id="+strconv.FormatInt(statID, 10), aTok, "", ""))
	rec = httptest.NewRecorder()
	lfH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id="+strconv.FormatInt(dynID, 10), aTok, "", ""))
	rec = httptest.NewRecorder()
	pfH.ServeHTTP(rec, authedReq(http.MethodPost, "/", aTok, "", ""))
	rec = httptest.NewRecorder()
	pfH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id=0", aTok, "", ""))
	rec = httptest.NewRecorder()
	pfH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id="+strconv.FormatInt(statID, 10)+"&path=../secret", aTok, "", ""))
	rec = httptest.NewRecorder()
	pfH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id="+strconv.FormatInt(statID, 10)+"&path=missing.html", aTok, "", ""))
	rec = httptest.NewRecorder()
	pfH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id="+strconv.FormatInt(statID, 10), aTok, "", ""))
	rec = httptest.NewRecorder()
	diAdmH.ServeHTTP(rec, authedReq(http.MethodPost, "/", aTok, "", ""))
	rec = httptest.NewRecorder()
	diAdmH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id=0", aTok, "", ""))
	rec = httptest.NewRecorder()
	diAdmH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id=99999", aTok, "", ""))
	rec = httptest.NewRecorder()
	diAdmH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id="+strconv.FormatInt(statID, 10), aTok, "", ""))
	rec = httptest.NewRecorder()
	diAdmH.ServeHTTP(rec, authedReq(http.MethodGet, "/?project_id="+strconv.FormatInt(dynID, 10), aTok, "", ""))
	rec = httptest.NewRecorder()
	delH.ServeHTTP(rec, authedReq(http.MethodPost, "/", aTok, `{"project_id":`+strconv.FormatInt(statID, 10)+`}`, "application/json"))

	// --- auth.go (Register, Login, AdminLogin, RequireAuth, RequireAdmin errors) ---
	regH := RegisterHandler(database)
	logH := LoginHandler(database)
	admLogH := AdminLoginHandler(database)
	reqAuth := RequireAuth(database, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	reqAdm := RequireAdmin(database, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	for _, tc := range []struct {
		h    http.HandlerFunc
		m, b string
	}{
		{regH, http.MethodGet, ""},
		{regH, http.MethodPost, "{bad"},
		{regH, http.MethodPost, `{"email":"bad","password":"short"}`},
		{logH, http.MethodGet, ""},
		{logH, http.MethodPost, "{bad"},
		{logH, http.MethodPost, `{"email":"no@example.com","password":"wrong"}`},
		{admLogH, http.MethodPost, `{"email":"no@example.com","password":"wrong"}`},
	} {
		rec = httptest.NewRecorder()
		tc.h.ServeHTTP(rec, authedReq(tc.m, "/", "", tc.b, "application/json"))
	}
	rec = httptest.NewRecorder()
	reqAuth.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	rBadTok := httptest.NewRequest(http.MethodGet, "/", nil)
	rBadTok.AddCookie(&http.Cookie{Name: "geohost_session", Value: "invalid"})
	rec = httptest.NewRecorder()
	reqAuth.ServeHTTP(rec, rBadTok)
	rec = httptest.NewRecorder()
	reqAdm.ServeHTTP(rec, authedReq(http.MethodGet, "/", uTok, "", ""))
	rec = httptest.NewRecorder()
	reqAdm.ServeHTTP(rec, authedReq(http.MethodGet, "/", aTok, "", ""))

	// --- resolve.go (rate limit, missing host, bad custom domain, unknown, static edge rules, dynamic port=0) ---
	lim := ratelimit.NewIPLimiter(10, 10)
	rtStore := edgeproxy.NewRoutingStore()
	resH := ResolveHandler(ResolveDeps{
		DB: database, Cache: cache.NewLRUCache(32), Limiter: lim,
		Tunnels: apiDeps.Tunnels, EdgeRouting: rtStore, BaseDomain: "geohost.site",
	})
	for _, host := range []string{"", "bad!", "x!.geohost.site", "bad domain.com", "unknown-zz.geohost.site", "admw6-dyn.geohost.site"} {
		r := httptest.NewRequest(http.MethodGet, "/resolve", nil)
		r.Header.Set("X-Original-Host", host)
		r.Header.Set("CF-Connecting-IP", "203.0.113.9")
		rec = httptest.NewRecorder()
		resH.ServeHTTP(rec, r)
	}
	rtStore.Set(statID, &deploy.GeoHostConfig{Redirects: []deploy.RedirectRule{{From: "/a", To: "/b", Status: 301}}})
	rStat := httptest.NewRequest(http.MethodGet, "/resolve", nil)
	rStat.Header.Set("X-Original-Host", "admw6-stat.geohost.site")
	rec = httptest.NewRecorder()
	resH.ServeHTTP(rec, rStat)
	// Rate limiter exhaustion
	lim1 := ratelimit.NewIPLimiter(1, 0)
	resH1 := ResolveHandler(ResolveDeps{DB: database, Limiter: lim1, BaseDomain: "geohost.site"})
	for i := 0; i < 3; i++ {
		r := httptest.NewRequest(http.MethodGet, "/resolve", nil)
		r.Header.Set("X-Original-Host", "admw6-dyn.geohost.site")
		r.RemoteAddr = "198.51.100.1:1234"
		rec = httptest.NewRecorder()
		resH1.ServeHTTP(rec, r)
	}
}

package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"geohost/internal/cluster"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	ghclient "geohost/internal/github"
	"geohost/internal/runtime"
	"geohost/internal/scanner"
)

func TestHandlersBadgeReceiptStatusClusterMetricsAndExport(t *testing.T) {
	apiDeps, _, uid, aid, uTok, aTok := setupMegaHandlersEnv(t, false)
	database := apiDeps.DB

	// Seed approved, pending, suspended projects + probe + signed receipt
	appID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "bdg-live", ProjectType: "dynamic", Status: "approved", ScanScore: 98})
	pendID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "bdg-pend", ProjectType: "static", Status: "pending", ScanScore: 70})
	suspID, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "bdg-susp", ProjectType: "static", Status: "suspended", ScanScore: 90})
	_ = database.SaveProjectProbe(appID, `{"ok":true,"routes":[{"path":"/","status":200,"latency_ms":12}]}`)
	_ = database.SaveProjectProbe(suspID, `{"ok":false,"routes":[{"path":"/","status":500,"latency_ms":50}]}`)
	signed, _ := gecrypto.SignBuildReceipt(gecrypto.BuildReceipt{ProjectID: appID, Subdomain: "bdg-live", DeploymentID: 1, ImageTag: "t:1", ImageDigest: "sha256:abc"}, "secret-key")
	rawRec, _ := json.Marshal(signed)
	_ = database.SaveProjectReceipt(appID, string(rawRec))

	// PublicBadgeHandler all branches
	bh := PublicBadgeHandler(database)
	for _, tc := range []struct {
		m, path string
		want    int
	}{
		{http.MethodPost, "/api/v1/badge/bdg-live.svg", 405},
		{http.MethodGet, "/api/v1/badge/BAD!.svg", 404},
		{http.MethodGet, "/api/v1/badge/missing-app.svg", 404},
		{http.MethodGet, "/api/v1/badge/bdg-live.svg", 200},
		{http.MethodGet, "/api/v1/badge/bdg-pend.svg", 200},
		{http.MethodGet, "/api/v1/badge/bdg-susp.svg", 200},
	} {
		rr := httptest.NewRecorder()
		bh(rr, httptest.NewRequest(tc.m, tc.path, nil))
		if rr.Code != tc.want {
			t.Errorf("badge %s %s = %d, want %d", tc.m, tc.path, rr.Code, tc.want)
		}
	}
	_ = database.SaveProjectProbe(appID, `{"ok":false,"routes":[{"path":"/","status":503,"latency_ms":10}]}`)
	rr := httptest.NewRecorder()
	bh(rr, httptest.NewRequest(http.MethodGet, "/api/v1/badge/bdg-live.svg", nil))
	if !strings.Contains(rr.Body.String(), "DEGRADED") {
		t.Errorf("expected DEGRADED badge, got %s", rr.Body.String())
	}
	_ = pendID

	// PublicReceiptHandler all branches
	rh := PublicReceiptHandler(database)
	for _, tc := range []struct {
		m, path string
		want    int
	}{
		{http.MethodPost, "/api/v1/receipt/bdg-live", 405},
		{http.MethodGet, "/api/v1/receipt/BAD!", 404},
		{http.MethodGet, "/api/v1/receipt/missing-app", 404},
		{http.MethodGet, "/api/v1/receipt/bdg-pend", 404},
		{http.MethodGet, "/api/v1/receipt/bdg-live.json", 200},
	} {
		rr := httptest.NewRecorder()
		rh(rr, httptest.NewRequest(tc.m, tc.path, nil))
		if rr.Code != tc.want {
			t.Errorf("receipt %s %s = %d, want %d", tc.m, tc.path, rr.Code, tc.want)
		}
	}
	_ = database.SaveProjectReceipt(pendID, `{corrupt`)
	rr = httptest.NewRecorder()
	rh(rr, httptest.NewRequest(http.MethodGet, "/api/v1/receipt/bdg-pend", nil))
	if rr.Code != http.StatusInternalServerError {
		t.Errorf("corrupt receipt = %d, want 500", rr.Code)
	}

	// StatusHandler (bad method, invalid id, missing, public redacted, owner full)
	sh := StatusHandler(database)
	for _, tc := range []struct {
		m, path string
		uid     int64
		tok     string
		want    int
	}{
		{http.MethodPost, "/status/1", 0, "", 405},
		{http.MethodGet, "/status/abc", 0, "", 400},
		{http.MethodGet, "/status/99999", 0, "", 404},
		{http.MethodGet, "/status/" + strconv.FormatInt(appID, 10), 0, "", 200},
		{http.MethodGet, "/status/" + strconv.FormatInt(appID, 10), uid, uTok, 200},
	} {
		rr := httptest.NewRecorder()
		sh(rr, authReq(tc.m, tc.path, nil, tc.uid, tc.tok))
		if rr.Code != tc.want {
			t.Errorf("status %s %s = %d, want %d", tc.m, tc.path, rr.Code, tc.want)
		}
	}

	// PublicPlatformStatusHandler
	rr = httptest.NewRecorder()
	PublicPlatformStatusHandler(database, apiDeps.Runtime)(rr, httptest.NewRequest(http.MethodGet, "/api/v1/status", nil))
	if rr.Code != 200 {
		t.Errorf("platform status = %d", rr.Code)
	}

	// ClusterHeartbeatHandler & AdminClusterHandler
	reg := cluster.NewRegistry()
	t.Setenv("GEOHOST_AGENT_TOKEN", "")
	rr = httptest.NewRecorder()
	ClusterHeartbeatHandler(reg)(rr, httptest.NewRequest(http.MethodPost, "/cluster/hb", strings.NewReader(`{}`)))
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("cluster missing token = %d, want 503", rr.Code)
	}
	t.Setenv("GEOHOST_AGENT_TOKEN", "agent-sec")
	hb := ClusterHeartbeatHandler(reg)
	rr = httptest.NewRecorder()
	hb(rr, httptest.NewRequest(http.MethodGet, "/cluster/hb", nil))
	if rr.Code != 405 {
		t.Errorf("cluster bad method = %d", rr.Code)
	}
	rBad := httptest.NewRequest(http.MethodPost, "/cluster/hb", strings.NewReader(`{}`))
	rBad.Header.Set("X-GeoHost-Agent-Token", "wrong")
	rr = httptest.NewRecorder()
	hb(rr, rBad)
	if rr.Code != 401 {
		t.Errorf("cluster wrong token = %d", rr.Code)
	}
	rNoID := httptest.NewRequest(http.MethodPost, "/cluster/hb", strings.NewReader(`{}`))
	rNoID.Header.Set("X-GeoHost-Agent-Token", "agent-sec")
	rr = httptest.NewRecorder()
	hb(rr, rNoID)
	if rr.Code != 400 {
		t.Errorf("cluster missing node_id = %d", rr.Code)
	}
	rOK := httptest.NewRequest(http.MethodPost, "/cluster/hb", strings.NewReader(`{"node_id":"eu-1","region":"eu"}`))
	rOK.Header.Set("X-GeoHost-Agent-Token", "agent-sec")
	rr = httptest.NewRecorder()
	hb(rr, rOK)
	if rr.Code != 200 {
		t.Errorf("cluster valid hb = %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	AdminClusterHandler(reg, apiDeps.Runtime, apiDeps.Cfg.DataDir)(rr, authReq(http.MethodGet, "/admin/cluster", nil, aid, aTok))
	if rr.Code != 200 {
		t.Errorf("AdminClusterHandler = %d", rr.Code)
	}

	// InternalPrometheusHandler + AdminPrometheusHandler
	cl := runtime.NewCrashLoopGuard()
	for i := 0; i < 6; i++ {
		cl.RecordFailure(1, nil)
	}
	mDeps := MetricsDeps{
		DB: database, DBPath: filepath.Join(apiDeps.Cfg.DataDir, "mega.db"), DataDir: apiDeps.Cfg.DataDir,
		EdgeMetrics: apiDeps.EdgeMetrics, CrashLoop: cl,
	}
	t.Setenv("GEOHOST_METRICS_TOKEN", "prom-tok")
	promH := InternalPrometheusHandler(mDeps)
	rLoop := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
	rLoop.RemoteAddr = "127.0.0.1:9999"
	rr = httptest.NewRecorder()
	promH(rr, rLoop)
	if rr.Code != 200 {
		t.Errorf("prom loopback = %d", rr.Code)
	}
	rTok := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
	rTok.RemoteAddr = "203.0.113.9:9999"
	rTok.Header.Set("Authorization", "Bearer prom-tok")
	rr = httptest.NewRecorder()
	promH(rr, rTok)
	if rr.Code != 200 {
		t.Errorf("prom bearer = %d", rr.Code)
	}
	rDeny := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
	rDeny.RemoteAddr = "203.0.113.9:9999"
	rr = httptest.NewRecorder()
	promH(rr, rDeny)
	if rr.Code != 403 {
		t.Errorf("prom deny = %d", rr.Code)
	}

	// Export bundle (with postgres + redis + env vars + detected vars)
	_ = database.UpsertProjectService(db.ProjectService{ProjectID: appID, ServiceType: "postgres", Status: "running"}, "e")
	_ = database.UpsertProjectService(db.ProjectService{ProjectID: appID, ServiceType: "redis", Status: "running"}, "e")
	_ = database.SaveDetectedEnvVars(appID, `[{"key":"STRIPE_KEY"}]`)
	rr = httptest.NewRecorder()
	ProjectRouterHandler(apiDeps)(rr, authReq(http.MethodGet, "/api/v1/projects/"+strconv.FormatInt(appID, 10)+"/export", nil, uid, uTok))
	if rr.Code != 200 {
		t.Fatalf("export = %d", rr.Code)
	}
	zr, err := zip.NewReader(bytes.NewReader(rr.Body.Bytes()), int64(rr.Body.Len()))
	if err != nil || len(zr.File) < 4 {
		t.Fatalf("unexpected export zip: err=%v files=%d", err, len(zr.File))
	}
}

func TestHandlersWSOriginAndErrorBranches(t *testing.T) {
	apiDeps, adminDeps, uid, aid, uTok, aTok := setupMegaHandlersEnv(t, true)
	database := apiDeps.DB

	// wsUpgrader CheckOrigin (CSWSH defense)
	for _, tc := range []struct {
		origin, host string
		want         bool
	}{
		{"", "geohost.site", false},
		{"ftp://geohost.site", "geohost.site", false},
		{"https://evil.geohost.site", "geohost.site", false},
		{"https://geohost.site", "geohost.site", true},
	} {
		r := httptest.NewRequest(http.MethodGet, "/ws", nil)
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if got := wsUpgrader.CheckOrigin(r); got != tc.want {
			t.Errorf("CheckOrigin(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}

	// Real WebSocket PTY test against fake docker (on Linux)
	if goruntime.GOOS != "windows" {
		pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "ws-proj", ProjectType: "dynamic", Status: "approved"})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = r.WithContext(context.WithValue(r.Context(), userContextKey, uid))
			ProjectRouterHandler(apiDeps)(w, r)
		}))
		defer srv.Close()
		su, _ := url.Parse(srv.URL)
		wsURL := "ws://" + su.Host + "/api/v1/projects/" + strconv.FormatInt(pid, 10) + "/workspace/ws"
		hdr := http.Header{"Origin": {"http://" + su.Host}}
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
		if err == nil {
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"resize","cols":80,"rows":24}`))
			_ = conn.WriteMessage(websocket.BinaryMessage, []byte("echo hi\n"))
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			_, _, _ = conn.ReadMessage()
			_ = conn.Close()
		}
	}

	// Exercise error branches across APIv1, Admin, V4, Auth, GitHub
	projH := ProjectRouterHandler(apiDeps)
	depH := DeploymentRouterHandler(apiDeps)
	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "err-proj", ProjectType: "static", Status: "approved"})
	pBase := "/api/v1/projects/" + strconv.FormatInt(pid, 10)

	for _, tc := range []struct {
		m, path, body string
		want          int
	}{
		{http.MethodGet, "/api/v1/projects/", "", 400},
		{http.MethodGet, "/api/v1/projects/bad", "", 400},
		{http.MethodGet, "/api/v1/projects/99999", "", 403},
		{http.MethodGet, pBase + "/unknown", "", 404},
		{http.MethodPost, pBase + "/redeploy", "", 400},
		{http.MethodPost, pBase + "/rollback", `{}`, 400},
		{http.MethodPost, pBase + "/restore-backup", `{}`, 400},
		{http.MethodPost, pBase + "/restore-backup", `{"backup_id":999}`, 404},
		{http.MethodPost, pBase + "/probe", "", 400},
		{http.MethodPut, pBase + "/notifications", `{"webhook_url":"http://127.0.0.1/x"}`, 400},
		{http.MethodPost, pBase + "/notifications", "", 400},
		{http.MethodPost, pBase + "/env", `{"key":"1BAD","value":"v"}`, 400},
		{http.MethodPost, pBase + "/env/rotate", `{}`, 400},
		{http.MethodDelete, pBase + "/env/1BAD", "", 400},
		{http.MethodPost, pBase + "/domains", `{"domain":"app.geohost.site"}`, 400},
		{http.MethodPost, pBase + "/domains/99/verify", "", 404},
		{http.MethodPost, pBase + "/domains/99/ssl", "", 404},
		{http.MethodDelete, pBase + "/domains", "", 400},
		{http.MethodGet, pBase + "/runtime/logs", "", 400},
		{http.MethodPost, pBase + "/crons", `{"name":"x","path":"noslash","schedule":"* * * * *"}`, 400},
		{http.MethodPost, pBase + "/crons", `{"name":"x","path":"/p","schedule":"bad"}`, 400},
		{http.MethodPost, pBase + "/crons/999", "", 404},
		{http.MethodPut, pBase + "/config", `bad toml`, 400},
		{http.MethodPost, pBase + "/canary", `{"weight":10}`, 400},
		{http.MethodPost, pBase + "/services", `{"service_type":"oracle"}`, 400},
		{http.MethodPost, pBase + "/services/backup", "", 400},
		{http.MethodPost, pBase + "/db-branches", `{"name":"x"}`, 400},
		{http.MethodGet, pBase + "/workspace/file?path=../secret", "", 400},
		{http.MethodGet, pBase + "/workspace/file?path=missing.txt", "", 404},
		{http.MethodPost, pBase + "/workspace/exec", `{}`, 400},
		{http.MethodGet, pBase + "/workspace/unknown", "", 404},
		{http.MethodGet, pBase + "/breaker/nope", "", 404},
	} {
		rr := httptest.NewRecorder()
		projH(rr, authReq(tc.m, tc.path, strings.NewReader(tc.body), uid, uTok))
		if rr.Code != tc.want {
			t.Errorf("%s %s = %d, want %d (%s)", tc.m, tc.path, rr.Code, tc.want, rr.Body.String())
		}
	}

	// Non-git autoheal returns 400; DeployFiles/Inline validation errors
	depID, _ := database.CreateDeployment(db.Deployment{ProjectID: pid, Source: "zip", Status: "failed"})
	rr := httptest.NewRecorder()
	depH(rr, authReq(http.MethodPost, "/api/v1/deployments/"+strconv.FormatInt(depID, 10)+"/autoheal", strings.NewReader(`{}`), uid, uTok))
	if rr.Code != 400 {
		t.Errorf("non-git autoheal = %d, want 400", rr.Code)
	}
	rr = httptest.NewRecorder()
	depH(rr, authReq(http.MethodGet, "/api/v1/deployments/bad", nil, uid, uTok))
	if rr.Code != 400 {
		t.Errorf("bad dep id = %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	depH(rr, authReq(http.MethodGet, "/api/v1/deployments/99999", nil, uid, uTok))
	if rr.Code != 404 {
		t.Errorf("missing dep id = %d", rr.Code)
	}

	// RequireAdmin CSRF + non-admin rejection
	adminGuard := RequireAdmin(database, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	rr = httptest.NewRecorder()
	adminGuard(rr, authReq(http.MethodPost, "/admin/x", nil, 0, uTok))
	if rr.Code != 403 {
		t.Errorf("non-admin RequireAdmin = %d", rr.Code)
	}
	csrfReq := authReq(http.MethodPost, "/admin/x", nil, 0, aTok)
	csrfReq.Header.Set("Origin", "https://evil.example")
	rr = httptest.NewRecorder()
	adminGuard(rr, csrfReq)
	if rr.Code != 403 {
		t.Errorf("admin CSRF = %d", rr.Code)
	}

	// Admin error branches
	rr = httptest.NewRecorder()
	ApproveHandler(adminDeps)(rr, authReq(http.MethodPost, "/admin/approve", strings.NewReader(`{"project_id":`+strconv.FormatInt(pid, 10)+`}`), aid, aTok))
	if rr.Code != http.StatusConflict {
		t.Errorf("approve non-pending = %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	RejectHandler(adminDeps)(rr, authReq(http.MethodPost, "/admin/reject", strings.NewReader(`{"project_id":99999}`), aid, aTok))
	if rr.Code != 404 {
		t.Errorf("reject missing = %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	DeleteHandler(adminDeps)(rr, authReq(http.MethodPost, "/admin/delete", strings.NewReader(`{"project_id":`+strconv.FormatInt(pid, 10)+`}`), aid, aTok))
	if rr.Code != 400 {
		t.Errorf("delete approved = %d", rr.Code)
	}

	// Upload missing file field + bad subdomain
	var emptyMW bytes.Buffer
	mw := multipart.NewWriter(&emptyMW)
	_ = mw.WriteField("subdomain", "nofile")
	_ = mw.Close()
	ureq := authReq(http.MethodPost, "/upload", &emptyMW, 0, uTok)
	ureq.Header.Set("Content-Type", mw.FormDataContentType())
	rr = httptest.NewRecorder()
	UploadHandler(UploadDeps{DB: database, DataDir: apiDeps.Cfg.DataDir, MaxUploadBytes: 1 << 20, Scanner: &scanner.SafetyScanner{}, Deployer: apiDeps.Deployer})(rr, ureq)
	if rr.Code != 400 {
		t.Errorf("upload missing file = %d", rr.Code)
	}

	// DeployGitHandler github repo + webhook creation mock
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":555}`))
	}))
	defer ghSrv.Close()
	apiDeps.GitHub = ghclient.NewClient("cid", "csec", "https://geohost.site/cb")
	apiDeps.GitHub.APIBaseURL = ghSrv.URL
	encTok, _ := apiDeps.Box.Encrypt("gho_tok")
	_ = database.LinkGitHubAccount(uid, "gh-555", "u", encTok)
	rr = httptest.NewRecorder()
	DeployGitHandler(apiDeps)(rr, authReq(http.MethodPost, "/api/v1/deploy/git", strings.NewReader(`{
		"subdomain":"gh-hook-app","project_type":"dynamic","repo_full_name":"u/app","auto_deploy":true
	}`), uid, uTok))
	if rr.Code != http.StatusAccepted {
		t.Errorf("DeployGit github webhook = %d %s", rr.Code, rr.Body.String())
	}

	// TunnelPollHandler errors (bad sub, claimed project sub)
	v4 := V4Deps{API: apiDeps, Breaker: apiDeps.Breaker, Tunnels: apiDeps.Tunnels}
	rr = httptest.NewRecorder()
	TunnelPollHandler(v4)(rr, authReq(http.MethodGet, "/tunnels/poll?subdomain=BAD!", nil, uid, uTok))
	if rr.Code != 400 {
		t.Errorf("TunnelPoll bad sub = %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	TunnelPollHandler(v4)(rr, authReq(http.MethodGet, "/tunnels/poll?subdomain=err-proj", nil, uid, uTok))
	if rr.Code != http.StatusConflict {
		t.Errorf("TunnelPoll claimed sub = %d", rr.Code)
	}

	// GoogleLoginHandler bad method & bad token
	rr = httptest.NewRecorder()
	GoogleLoginHandler(database, "cid")(rr, httptest.NewRequest(http.MethodGet, "/auth/google", nil))
	if rr.Code != 405 {
		t.Errorf("GoogleLogin GET = %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	GoogleLoginHandler(database, "cid")(rr, httptest.NewRequest(http.MethodPost, "/auth/google", strings.NewReader(`{"credential":"not-a-valid-jwt"}`)))
	if rr.Code != 401 {
		t.Errorf("GoogleLogin invalid jwt = %d", rr.Code)
	}

	// DeployFiles / DeployInline error paths
	rr = httptest.NewRecorder()
	DeployInlineHandler(apiDeps)(rr, authReq(http.MethodPost, "/api/v1/deploy/inline", strings.NewReader(`{"subdomain":"BAD!"}`), uid, uTok))
	if rr.Code != 400 {
		t.Errorf("DeployInline bad sub = %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	DeployInlineHandler(apiDeps)(rr, authReq(http.MethodPost, "/api/v1/deploy/inline", strings.NewReader(`{"subdomain":"inl-dyn","project_type":"dynamic","files":[{"path":"Dockerfile","content":"FROM alpine\n"}]}`), uid, uTok))
	if rr.Code != http.StatusAccepted {
		t.Errorf("DeployInline dynamic = %d", rr.Code)
	}
}

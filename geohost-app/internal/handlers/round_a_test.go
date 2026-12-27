package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"geohost/internal/breaker"
	"geohost/internal/cache"
	"geohost/internal/db"
	"geohost/internal/deploy"
	"geohost/internal/edgeproxy"
	"geohost/internal/ratelimit"
	"geohost/internal/runtime"
)

func TestBeaconAndResolveAndCapabilities(t *testing.T) {
	d, box, cfg := newTestEnv(t)
	rt := runtime.NewManager(runtime.Config{Enabled: false})
	routing := edgeproxy.NewRoutingStore()
	lru := cache.NewLRUCache(100)
	lim := ratelimit.NewIPLimiter(50, 10)
	tunnels := runtime.NewTunnelHub()

	// Seed approved static + dynamic projects
	uRes, _ := d.Conn().Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('r@example.com', 'x', 0)`)
	uid, _ := uRes.LastInsertId()
	d.Conn().Exec(`INSERT INTO projects (owner_id, subdomain, status, project_type, storage_path, is_public) VALUES (?, 'staticone', 'approved', 'static', '1/releases/1', 1)`, uid)
	pDyn, _ := d.Conn().Exec(`INSERT INTO projects (owner_id, subdomain, status, project_type, runtime_port, runtime_status, is_public) VALUES (?, 'dynone', 'approved', 'dynamic', 12055, 'running', 1)`, uid)
	dynID, _ := pDyn.LastInsertId()

	// 1. Beacon script + ingest
	bsRec := httptest.NewRecorder()
	BeaconScriptHandler()(bsRec, httptest.NewRequest(http.MethodGet, "/beacon.js", nil))
	if bsRec.Code != http.StatusOK || !strings.Contains(bsRec.Body.String(), "sendBeacon") {
		t.Fatalf("unexpected beacon.js response: %d", bsRec.Code)
	}
	biHandler := BeaconIngestHandler(d, "salt123")
	optRec := httptest.NewRecorder()
	biHandler(optRec, httptest.NewRequest(http.MethodOptions, "/api/v1/beacon", nil))
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on OPTIONS")
	}
	getRec := httptest.NewRecorder()
	biHandler(getRec, httptest.NewRequest(http.MethodGet, "/api/v1/beacon", nil))
	if getRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on GET")
	}
	postReq := httptest.NewRequest(http.MethodPost, "/api/v1/beacon", strings.NewReader(`{"project":"staticone","path":"/","duration_sec":12,"scroll_pct":80,"viewport":"desktop","locale":"en-US"}`))
	postReq.Header.Set("Content-Type", "application/json")
	postRec := httptest.NewRecorder()
	biHandler(postRec, postReq)
	if postRec.Code != http.StatusNoContent && postRec.Code != http.StatusOK {
		t.Fatalf("unexpected beacon POST code: %d %s", postRec.Code, postRec.Body.String())
	}

	// 2. ResolveHandler static, dynamic, unknown, bad host, static with geohost.toml -> X-Accel-Redirect via 8081
	resH := ResolveHandler(ResolveDeps{
		DB: d, Cache: lru, Limiter: lim, Tunnels: tunnels, EdgeRouting: routing, BaseDomain: "geohost.site",
	})
	badRec := httptest.NewRecorder()
	resH(badRec, httptest.NewRequest(http.MethodGet, "/resolve", nil))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing host, got %d", badRec.Code)
	}
	sReq := httptest.NewRequest(http.MethodGet, "/resolve", nil)
	sReq.Header.Set("X-Original-Host", "staticone.geohost.site")
	sRec := httptest.NewRecorder()
	resH(sRec, sReq)
	if sRec.Code != http.StatusOK || sRec.Header().Get("X-Project-Type") != "static" {
		t.Fatalf("expected static resolve OK, got %d type=%q", sRec.Code, sRec.Header().Get("X-Project-Type"))
	}
	dReq := httptest.NewRequest(http.MethodGet, "/resolve", nil)
	dReq.Header.Set("X-Original-Host", "dynone.geohost.site")
	dRec := httptest.NewRecorder()
	resH(dRec, dReq)
	if dRec.Code != http.StatusOK || dRec.Header().Get("X-Upstream-Port") != "8081" {
		t.Fatalf("expected dynamic resolve -> 8081, got %d port=%q", dRec.Code, dRec.Header().Get("X-Upstream-Port"))
	}
	uReq := httptest.NewRequest(http.MethodGet, "/resolve", nil)
	uReq.Header.Set("X-Original-Host", "nope.geohost.site")
	uRec := httptest.NewRecorder()
	resH(uRec, uReq)
	if uRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unknown subdomain, got %d", uRec.Code)
	}
	_ = dynID

	// 3. CapabilitiesHandler
	cRec := httptest.NewRecorder()
	CapabilitiesHandler(APIv1Deps{DB: d, Cfg: cfg, Box: box, Runtime: rt})(cRec, httptest.NewRequest(http.MethodGet, "/api/v1/capabilities", nil))
	if cRec.Code != http.StatusOK || !strings.Contains(cRec.Body.String(), `"base_domain"`) {
		t.Fatalf("unexpected capabilities response: %d %s", cRec.Code, cRec.Body.String())
	}

	// 4. VerifyCustomDomainAskHandler rejects unknown domains
	askRec := httptest.NewRecorder()
	VerifyCustomDomainAskHandler(d, "geohost.site")(askRec, httptest.NewRequest(http.MethodGet, "/internal/verify-custom-domain?domain=evil.example.com", nil))
	if askRec.Code == http.StatusOK {
		t.Fatalf("expected unverified domain denied")
	}
}

func TestAdminLifecycleAndProjectSubroutes(t *testing.T) {
	d, box, cfg := newTestEnv(t)
	rt := runtime.NewManager(runtime.Config{Enabled: false})
	lru := cache.NewLRUCache(100)
	brk := breaker.NewManager()
	metrics := edgeproxy.NewMetricsRing()
	errs := edgeproxy.NewErrorRing()
	autoBeacon := edgeproxy.NewAutoBeaconStore()
	routing := edgeproxy.NewRoutingStore()

	// Create admin + owner + pending project
	aRes, _ := d.Conn().Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('adm@example.com', 'x', 1)`)
	admID, _ := aRes.LastInsertId()
	admSess, _ := d.CreateSession(admID, time.Hour)
	pRes, _ := d.Conn().Exec(`INSERT INTO projects (owner_id, subdomain, status, is_public) VALUES (?, 'lifeproj', 'pending', 1)`, admID)
	pid, _ := pRes.LastInsertId()
	tok, _, _ := d.CreateAPIToken(admID, "full", "deploy,read", 0)

	admDeps := AdminDeps{DB: d, DataDir: cfg.DataDir, Cache: lru, Runtime: rt}
	callAdm := func(h http.HandlerFunc, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "geohost.site"
		req.Header.Set("Origin", "https://geohost.site")
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: admSess})
		rec := httptest.NewRecorder()
		RequireAdmin(d, h)(rec, req)
		return rec
	}

	// List pending -> Approve -> Suspend -> Delete refused while approved -> Reject -> Delete succeeds
	if r := callAdm(ListProjectsHandler(admDeps), http.MethodGet, "/admin/projects?status=pending", ""); r.Code != http.StatusOK {
		t.Fatalf("list pending: %d %s", r.Code, r.Body.String())
	}
	if r := callAdm(ApproveHandler(admDeps), http.MethodPost, "/admin/approve", `{"project_id":`+itoa64(pid)+`}`); r.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", r.Code, r.Body.String())
	}
	if r := callAdm(DeleteHandler(admDeps), http.MethodPost, "/admin/delete", `{"project_id":`+itoa64(pid)+`}`); r.Code != http.StatusBadRequest {
		t.Fatalf("expected approved delete blocked with 400, got %d", r.Code)
	}
	if r := callAdm(SuspendHandler(admDeps), http.MethodPost, "/admin/suspend", `{"project_id":`+itoa64(pid)+`}`); r.Code != http.StatusOK {
		t.Fatalf("suspend: %d %s", r.Code, r.Body.String())
	}
	if r := callAdm(UnsuspendHandler(admDeps), http.MethodPost, "/admin/unsuspend", `{"project_id":`+itoa64(pid)+`}`); r.Code != http.StatusOK {
		t.Fatalf("unsuspend: %d %s", r.Code, r.Body.String())
	}
	if r := callAdm(ListAuditLogsHandler(admDeps), http.MethodGet, "/admin/audit-logs", ""); r.Code != http.StatusOK {
		t.Fatalf("audit logs: %d", r.Code)
	}

	// ProjectRouterHandler subroutes
	apiDeps := APIv1Deps{
		DB: d, Cfg: cfg, Box: box, Cache: lru, Runtime: rt, Breaker: brk,
		EdgeMetrics: metrics, EdgeErrors: errs, AutoBeacon: autoBeacon, EdgeRouting: routing,
		Deployer: &deploy.Manager{DB: d, Cfg: cfg, Box: box, Cache: lru, Runtime: rt},
	}
	apiH := RequireAPIAuth(d, "read", ProjectRouterHandler(apiDeps))
	callAPI := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		apiH(rec, req)
		return rec
	}
	pidStr := itoa64(pid)
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/api/v1/projects/" + pidStr + "/deployments", "", 200},
		{http.MethodGet, "/api/v1/projects/" + pidStr + "/metrics", "", 200},
		{http.MethodGet, "/api/v1/projects/" + pidStr + "/errors", "", 200},
		{http.MethodGet, "/api/v1/projects/" + pidStr + "/systems", "", 200},
		{http.MethodPatch, "/api/v1/projects/" + pidStr + "/systems", `{"max_requests_per_min":120}`, 200},
		{http.MethodGet, "/api/v1/projects/" + pidStr + "/auto-beacon", "", 200},
		{http.MethodPost, "/api/v1/projects/" + pidStr + "/auto-beacon", `{"enabled":true}`, 200},
		{http.MethodGet, "/api/v1/projects/" + pidStr + "/notifications", "", 200},
		{http.MethodDelete, "/api/v1/projects/" + pidStr + "/notifications", "", 200},
		{http.MethodGet, "/api/v1/projects/" + pidStr + "/domains", "", 200},
		{http.MethodGet, "/api/v1/projects/" + pidStr + "/crons", "", 200},
		{http.MethodPost, "/api/v1/projects/" + pidStr + "/crons", `{"name":"hb","schedule":"*/5 * * * *","path":"/health","method":"GET"}`, 201},
		{http.MethodGet, "/api/v1/projects/" + pidStr + "/config", "", 200},
	} {
		rec := callAPI(tc.method, tc.path, tc.body)
		if rec.Code != tc.want {
			t.Fatalf("%s %s = %d (want %d): %s", tc.method, tc.path, rec.Code, tc.want, rec.Body.String())
		}
	}

	// API token CRUD
	tokH := RequireAPIAuth(d, "read", APITokensHandler(apiDeps))
	tCreate := httptest.NewRecorder()
	tReq := httptest.NewRequest(http.MethodPost, "/api/v1/tokens", strings.NewReader(`{"name":"t2","scopes":"read","expires_in_days":30}`))
	tReq.Header.Set("Authorization", "Bearer "+tok)
	tReq.Header.Set("Content-Type", "application/json")
	tokH(tCreate, tReq)
	if tCreate.Code != http.StatusCreated {
		t.Fatalf("create token: %d %s", tCreate.Code, tCreate.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(tCreate.Body.Bytes(), &created)
	tList := httptest.NewRecorder()
	tlReq := httptest.NewRequest(http.MethodGet, "/api/v1/tokens", nil)
	tlReq.Header.Set("Authorization", "Bearer "+tok)
	tokH(tList, tlReq)
	if tList.Code != http.StatusOK {
		t.Fatalf("list tokens: %d", tList.Code)
	}
	_ = db.NormalizeEnvScope("both")

	// Reject -> permanently Delete succeeds
	if r := callAdm(RejectHandler(admDeps), http.MethodPost, "/admin/reject", `{"project_id":`+pidStr+`,"reason":"test"}`); r.Code != http.StatusOK {
		t.Fatalf("reject: %d %s", r.Code, r.Body.String())
	}
	if r := callAdm(DeleteHandler(admDeps), http.MethodPost, "/admin/delete", `{"project_id":`+pidStr+`}`); r.Code != http.StatusOK {
		t.Fatalf("delete rejected project: %d %s", r.Code, r.Body.String())
	}
}

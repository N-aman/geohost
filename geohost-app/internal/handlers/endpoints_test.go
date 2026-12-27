package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/edgeproxy"
	"geohost/internal/runtime"
)

func newTestEnv(t *testing.T) (*db.DB, *gecrypto.SecretBox, *config.Config) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	key := bytes.Repeat([]byte{0x42}, 32)
	box, err := gecrypto.NewSecretBox(key)
	if err != nil {
		t.Fatalf("secret box: %v", err)
	}
	cfg := &config.Config{
		DataDir:           t.TempDir(),
		BaseDomain:        "geohost.site",
		MaxEnvVarsPerProj: 100,
		MaxDomainsPerProj: 10,
	}
	return d, box, cfg
}

func TestEnvScopingAndConfigTOMLHandlers(t *testing.T) {
	d, box, cfg := newTestEnv(t)
	uRes, _ := d.Conn().Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('dev@example.com', 'x', 0)`)
	uid, _ := uRes.LastInsertId()
	pRes, _ := d.Conn().Exec(`INSERT INTO projects (owner_id, subdomain, status, is_public) VALUES (?, 'scopedev', 'approved', 1)`, uid)
	pid, _ := pRes.LastInsertId()
	tok, _, _ := d.CreateAPIToken(uid, "ci", "deploy,read", 0)

	routing := edgeproxy.NewRoutingStore()
	h := RequireAPIAuth(d, "read", ProjectRouterHandler(APIv1Deps{
		DB:          d,
		Cfg:         cfg,
		Box:         box,
		EdgeRouting: routing,
	}))

	// Create build-scoped and runtime-scoped env vars
	for _, body := range []string{
		`{"key":"NEXT_PUBLIC_API","value":"https://api.example.com","scope":"build"}`,
		`{"key":"DATABASE_URL","value":"postgres://secret","scope":"runtime"}`,
		`{"key":"APP_NAME","value":"demo"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/"+itoa64(pid)+"/env", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("env POST %s failed: %d %s", body, rec.Code, rec.Body.String())
		}
	}

	// Verify GET returns scopes accurately (and never leaks plaintext values)
	gReq := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+itoa64(pid)+"/env", nil)
	gReq.Header.Set("Authorization", "Bearer "+tok)
	gRec := httptest.NewRecorder()
	h(gRec, gReq)
	if gRec.Code != http.StatusOK || strings.Contains(gRec.Body.String(), "postgres://secret") {
		t.Fatalf("unexpected env GET: %d %s", gRec.Code, gRec.Body.String())
	}
	var metas []db.EnvVarMeta
	_ = json.Unmarshal(gRec.Body.Bytes(), &metas)
	gotScopes := map[string]string{}
	for _, m := range metas {
		gotScopes[m.Key] = m.Scope
	}
	if gotScopes["NEXT_PUBLIC_API"] != "build" || gotScopes["DATABASE_URL"] != "runtime" || gotScopes["APP_NAME"] != "both" {
		t.Fatalf("unexpected scopes: %+v", gotScopes)
	}

	// Save valid geohost.toml and verify instant hot-reload into RoutingStore
	tomlBody := `{"raw":"[[redirects]]\nfrom = \"/docs\"\nto = \"https://docs.geohost.site\"\nstatus = 301\n"}`
	cReq := httptest.NewRequest(http.MethodPut, "/api/v1/projects/"+itoa64(pid)+"/config", strings.NewReader(tomlBody))
	cReq.Header.Set("Authorization", "Bearer "+tok)
	cReq.Header.Set("Content-Type", "application/json")
	cRec := httptest.NewRecorder()
	h(cRec, cReq)
	if cRec.Code != http.StatusOK {
		t.Fatalf("config PUT failed: %d %s", cRec.Code, cRec.Body.String())
	}
	if dest, code, ok := routing.MatchRedirect(pid, "/docs"); !ok || dest != "https://docs.geohost.site" || code != 301 {
		t.Fatalf("expected hot-reloaded redirect rule, got ok=%v dest=%q code=%d", ok, dest, code)
	}

	// Cross-tenant isolation: another user cannot access project
	u2Res, _ := d.Conn().Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('other@example.com', 'x', 0)`)
	u2, _ := u2Res.LastInsertId()
	tok2, _, _ := d.CreateAPIToken(u2, "other", "deploy,read", 0)
	xReq := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+itoa64(pid), nil)
	xReq.Header.Set("Authorization", "Bearer "+tok2)
	xRec := httptest.NewRecorder()
	h(xRec, xReq)
	if xRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 cross-tenant access, got %d", xRec.Code)
	}
}

func TestAuthLifecycleAndPublicStatus(t *testing.T) {
	d, _, _ := newTestEnv(t)

	// Public status endpoint
	stRec := httptest.NewRecorder()
	PublicPlatformStatusHandler(d, runtime.NewManager(runtime.Config{Enabled: false}))(stRec, httptest.NewRequest(http.MethodGet, "/api/v1/status", nil))
	if stRec.Code != http.StatusOK || !strings.Contains(stRec.Body.String(), `"Control Plane API"`) {
		t.Fatalf("unexpected public status response: %d %s", stRec.Code, stRec.Body.String())
	}

	// Healthz
	hzRec := httptest.NewRecorder()
	HealthzHandler(d)(hzRec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if hzRec.Code != http.StatusOK {
		t.Fatalf("expected healthz 200, got %d", hzRec.Code)
	}

	// Register -> Login -> Me -> Logout flow
	regReq := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(`{"email":"new@example.com","password":"strongpassword123","display_name":"New Dev"}`))
	regReq.Header.Set("Content-Type", "application/json")
	regRec := httptest.NewRecorder()
	RegisterHandler(d)(regRec, regReq)
	if regRec.Code != http.StatusOK && regRec.Code != http.StatusCreated {
		t.Fatalf("register failed: %d %s", regRec.Code, regRec.Body.String())
	}

	uid, err := d.AuthUser("new@example.com", "strongpassword123")
	if err != nil || uid <= 0 {
		t.Fatalf("expected registered user auth ok, err=%v uid=%d", err, uid)
	}
	tok, _ := d.CreateSession(uid, time.Hour)
	meReq := httptest.NewRequest(http.MethodGet, "/me", nil)
	meReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	meRec := httptest.NewRecorder()
	MeHandler(d)(meRec, meReq)
	if meRec.Code != http.StatusOK || !strings.Contains(meRec.Body.String(), "new@example.com") {
		t.Fatalf("unexpected /me response: %d %s", meRec.Code, meRec.Body.String())
	}
}

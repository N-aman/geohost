package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"geohost/internal/auth2fa"
	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
)

func TestAccount2FASessionsExportDeleteAndBugShare(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("k"), 32))
	uid, _ := d.CreatePasswordUser("alice@example.com", "password123", "Alice")
	tok, _ := d.CreateSession(uid, time.Hour)

	authCookie := &http.Cookie{Name: sessionCookieName, Value: tok}
	call := func(h http.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.AddCookie(authCookie)
		rr := httptest.NewRecorder()
		h(rr, r)
		return rr
	}

	// Setup -> Enable -> Login challenge -> Disable
	setupRR := call(RequireAuth(d, AccountTOTPSetupHandler(d, box)), http.MethodPost, "/api/v1/account/2fa/setup", "")
	if setupRR.Code != http.StatusOK {
		t.Fatalf("2fa setup: %d %s", setupRR.Code, setupRR.Body.String())
	}
	var setupResp struct {
		Secret        string   `json:"secret"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(setupRR.Body.Bytes(), &setupResp)
	code, _ := auth2fa.CodeAt(setupResp.Secret, time.Now())
	if rr := call(RequireAuth(d, AccountTOTPEnableHandler(d, box)), http.MethodPost, "/api/v1/account/2fa/enable", `{"code":"`+code+`"}`); rr.Code != http.StatusOK {
		t.Fatalf("2fa enable: %d %s", rr.Code, rr.Body.String())
	}

	// Login without code must return 401 requires_2fa=true
	loginNo2FA := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"email":"alice@example.com","password":"password123"}`))
	rrNo := httptest.NewRecorder()
	LoginHandlerWith2FA(d, box)(rrNo, loginNo2FA)
	if rrNo.Code != http.StatusUnauthorized || !strings.Contains(rrNo.Body.String(), "requires_2fa") {
		t.Fatalf("expected 2FA prompt, got %d %s", rrNo.Code, rrNo.Body.String())
	}

	// Replaying the exact same TOTP code used to enable 2FA must be rejected.
	loginReplay := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"email":"alice@example.com","password":"password123","totp_code":"`+code+`"}`))
	rrReplay := httptest.NewRecorder()
	LoginHandlerWith2FA(d, box)(rrReplay, loginReplay)
	if rrReplay.Code != http.StatusUnauthorized || !strings.Contains(rrReplay.Body.String(), "already used") {
		t.Fatalf("expected replay rejection 401, got %d %s", rrReplay.Code, rrReplay.Body.String())
	}

	// Login with next-window TOTP succeeds and advances the replay step.
	nextCode, _ := auth2fa.CodeAt(setupResp.Secret, time.Now().Add(30*time.Second))
	loginOK := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"email":"alice@example.com","password":"password123","totp_code":"`+nextCode+`"}`))
	rrOK := httptest.NewRecorder()
	LoginHandlerWith2FA(d, box)(rrOK, loginOK)
	if rrOK.Code != http.StatusOK {
		t.Fatalf("expected 2FA login 200, got %d %s", rrOK.Code, rrOK.Body.String())
	}

	// Recovery code succeeds once and fails on reuse.
	recCode := setupResp.RecoveryCodes[0]
	loginRec := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"email":"alice@example.com","password":"password123","totp_code":"`+recCode+`"}`))
	rrRec := httptest.NewRecorder()
	LoginHandlerWith2FA(d, box)(rrRec, loginRec)
	if rrRec.Code != http.StatusOK {
		t.Fatalf("expected recovery code login 200, got %d %s", rrRec.Code, rrRec.Body.String())
	}
	loginRecReuse := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"email":"alice@example.com","password":"password123","totp_code":"`+recCode+`"}`))
	rrRecReuse := httptest.NewRecorder()
	LoginHandlerWith2FA(d, box)(rrRecReuse, loginRecReuse)
	if rrRecReuse.Code != http.StatusUnauthorized {
		t.Fatalf("expected recovery code reuse rejected, got %d %s", rrRecReuse.Code, rrRecReuse.Body.String())
	}

	// Status, Sessions, Export
	if rr := call(RequireAuth(d, AccountTOTPStatusHandler(d)), http.MethodGet, "/api/v1/account/2fa", ""); rr.Code != http.StatusOK {
		t.Fatalf("2fa status: %d", rr.Code)
	}
	if rr := call(RequireAuth(d, AccountSessionsHandler(d)), http.MethodGet, "/api/v1/account/sessions", ""); rr.Code != http.StatusOK {
		t.Fatalf("sessions get: %d", rr.Code)
	}
	if rr := call(RequireAuth(d, AccountSessionsHandler(d)), http.MethodPost, "/api/v1/account/sessions", ""); rr.Code != http.StatusOK {
		t.Fatalf("sessions revoke others: %d", rr.Code)
	}
	if rr := call(RequireAuth(d, AccountExportHandler(d)), http.MethodGet, "/api/v1/account/export", ""); rr.Code != http.StatusOK {
		t.Fatalf("export: %d", rr.Code)
	}

	// Password reset fails closed without SMTP
	t.Setenv("GEOHOST_SMTP_HOST", "")
	rrReset := httptest.NewRecorder()
	PasswordResetRequestHandler(d)(rrReset, httptest.NewRequest(http.MethodPost, "/auth/password-reset/request", strings.NewReader(`{"email":"alice@example.com"}`)))
	if rrReset.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without SMTP, got %d", rrReset.Code)
	}

	// Email verify confirm with real token
	vTok, _ := d.CreateAuthToken(uid, "email_verify", time.Hour)
	rrVer := httptest.NewRecorder()
	EmailVerifyConfirmHandler(d)(rrVer, httptest.NewRequest(http.MethodPost, "/auth/verify-email", strings.NewReader(`{"token":"`+vTok+`"}`)))
	if rrVer.Code != http.StatusOK {
		t.Fatalf("verify email: %d %s", rrVer.Code, rrVer.Body.String())
	}

	// Bug share + secret redaction + Templates + Status RSS + Incidents
	pid, _ := d.CreatePendingProject("share-test-app", &uid, 100, "")
	p, _ := d.GetProjectDetail(pid)
	deps := APIv1Deps{DB: d, Box: box, Cfg: &config.Config{PublicURL: "https://geohost.site"}}
	rrShare := call(CreateBugShareHandler(deps, uid, p), http.MethodPost, "/api/v1/projects/1/bug-share", `{"ttl_hours":1,"summary":"crash","payload":{"tok":"gh_live_abcdef0123456789ABCDEF"}}`)
	if rrShare.Code != http.StatusCreated {
		t.Fatalf("bug share create: %d %s", rrShare.Code, rrShare.Body.String())
	}
	var shareResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rrShare.Body.Bytes(), &shareResp)
	rrGetShare := httptest.NewRecorder()
	PublicBugShareHandler(d, box)(rrGetShare, httptest.NewRequest(http.MethodGet, "/api/v1/bug-share/"+shareResp.Token, nil))
	if rrGetShare.Code != http.StatusOK || strings.Contains(rrGetShare.Body.String(), "gh_live_abcdef0123456789ABCDEF") {
		t.Fatalf("bug share read failed or leaked token: %d %s", rrGetShare.Code, rrGetShare.Body.String())
	}

	rrTpl := httptest.NewRecorder()
	PublicTemplatesHandler()(rrTpl, httptest.NewRequest(http.MethodGet, "/api/v1/templates", nil))
	if rrTpl.Code != http.StatusOK || !strings.Contains(rrTpl.Body.String(), "landing-minimal") {
		t.Fatalf("templates unexpected: %d", rrTpl.Code)
	}

	_, _ = d.CreateStatusIncident("DB maintenance", "Planned", "maintenance", "monitoring")
	rrRSS := httptest.NewRecorder()
	PublicStatusRSSHandler(d, "https://geohost.site")(rrRSS, httptest.NewRequest(http.MethodGet, "/api/v1/status.xml", nil))
	if rrRSS.Code != http.StatusOK || !strings.Contains(rrRSS.Body.String(), "DB maintenance") {
		t.Fatalf("rss unexpected: %d %s", rrRSS.Code, rrRSS.Body.String())
	}

	// Delete account requires DELETE confirmation
	if rr := call(RequireAuth(d, AccountDeleteHandler(d)), http.MethodDelete, "/api/v1/account", `{"confirm":"nope"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without DELETE confirm, got %d", rr.Code)
	}
	if rr := call(RequireAuth(d, AccountDeleteHandler(d)), http.MethodDelete, "/api/v1/account", `{"confirm":"DELETE"}`); rr.Code != http.StatusOK {
		t.Fatalf("account delete: %d %s", rr.Code, rr.Body.String())
	}
}

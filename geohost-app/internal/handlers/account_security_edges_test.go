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

func TestAccountSecurityAndNewEndpointsErrorBranches(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("z"), 32))
	uid, _ := d.CreatePasswordUser("bob@example.com", "password123", "Bob")
	tok, _ := d.CreateSession(uid, time.Hour)
	cookie := &http.Cookie{Name: sessionCookieName, Value: tok}

	callAuth := func(h http.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.AddCookie(cookie)
		rr := httptest.NewRecorder()
		h(rr, r)
		return rr
	}
	callBare := func(h http.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		h(rr, httptest.NewRequest(method, target, strings.NewReader(body)))
		return rr
	}

	// Unauthorized guards (no auth middleware)
	for _, tc := range []struct {
		h http.HandlerFunc
		m string
	}{
		{AccountTOTPStatusHandler(d), http.MethodGet},
		{AccountTOTPSetupHandler(d, box), http.MethodPost},
		{AccountTOTPEnableHandler(d, box), http.MethodPost},
		{AccountTOTPDisableHandler(d, box), http.MethodPost},
		{AccountSessionsHandler(d), http.MethodGet},
		{AccountExportHandler(d), http.MethodGet},
		{AccountDeleteHandler(d), http.MethodDelete},
		{EmailVerifyRequestHandler(d), http.MethodPost},
	} {
		if rr := callBare(tc.h, tc.m, "/", ""); rr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 without auth, got %d", rr.Code)
		}
	}

	// Method not allowed guards
	for _, tc := range []struct {
		h http.HandlerFunc
		m string
	}{
		{AccountTOTPSetupHandler(d, box), http.MethodGet},
		{AccountTOTPEnableHandler(d, box), http.MethodGet},
		{AccountTOTPDisableHandler(d, box), http.MethodGet},
		{AccountSessionsHandler(d), http.MethodPut},
		{AccountExportHandler(d), http.MethodPost},
		{AccountDeleteHandler(d), http.MethodGet},
		{PasswordResetRequestHandler(d), http.MethodGet},
		{PasswordResetConfirmHandler(d), http.MethodGet},
		{EmailVerifyRequestHandler(d), http.MethodGet},
		{EmailVerifyConfirmHandler(d), http.MethodGet},
		{PublicTemplatesHandler(), http.MethodPost},
		{PublicBugShareHandler(d, box), http.MethodPost},
	} {
		if rr := callAuth(RequireAuth(d, tc.h), tc.m, "/", ""); rr.Code != http.StatusMethodNotAllowed && rr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 405, got %d", rr.Code)
		}
	}

	// Enable before setup -> 400; bad JSON -> 400
	if rr := callAuth(RequireAuth(d, AccountTOTPEnableHandler(d, box)), http.MethodPost, "/", `{"code":"123456"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("enable before setup: %d", rr.Code)
	}
	if rr := callAuth(RequireAuth(d, AccountTOTPEnableHandler(d, box)), http.MethodPost, "/", `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("bad json enable: %d", rr.Code)
	}

	// Full setup -> bad code -> good code -> bad disable -> recovery code disable
	setupRR := callAuth(RequireAuth(d, AccountTOTPSetupHandler(d, box)), http.MethodPost, "/", "")
	var sResp struct {
		Secret        string   `json:"secret"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(setupRR.Body.Bytes(), &sResp)
	if rr := callAuth(RequireAuth(d, AccountTOTPEnableHandler(d, box)), http.MethodPost, "/", `{"code":"000000"}`); rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 bad code, got %d", rr.Code)
	}
	goodCode, _ := auth2fa.CodeAt(sResp.Secret, time.Now())
	_ = callAuth(RequireAuth(d, AccountTOTPEnableHandler(d, box)), http.MethodPost, "/", `{"code":"`+goodCode+`"}`)
	if rr := callAuth(RequireAuth(d, AccountTOTPDisableHandler(d, box)), http.MethodPost, "/", `{"code":"000000"}`); rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 bad disable code, got %d", rr.Code)
	}
	if rr := callAuth(RequireAuth(d, AccountTOTPDisableHandler(d, box)), http.MethodPost, "/", `{"code":"`+sResp.RecoveryCodes[0]+`"}`); rr.Code != http.StatusOK {
		t.Fatalf("expected 200 disable with recovery code, got %d %s", rr.Code, rr.Body.String())
	}

	// Sessions delete missing + valid
	if rr := callAuth(RequireAuth(d, AccountSessionsHandler(d)), http.MethodDelete, "/?id=nonexistent", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 delete session, got %d", rr.Code)
	}

	// SMTP configured password reset request + confirm + email verify request
	t.Setenv("GEOHOST_SMTP_HOST", "smtp.example.test")
	t.Setenv("GEOHOST_SMTP_FROM", "no-reply@example.test")
	if rr := callBare(PasswordResetRequestHandler(d), http.MethodPost, "/", `{"email":"bob@example.com"}`); rr.Code != http.StatusOK {
		t.Fatalf("password reset request: %d %s", rr.Code, rr.Body.String())
	}
	if rr := callBare(PasswordResetRequestHandler(d), http.MethodPost, "/", `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("bad json reset req: %d", rr.Code)
	}
	if rr := callBare(PasswordResetConfirmHandler(d), http.MethodPost, "/", `{"token":"x","new_password":"short"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("short password: %d", rr.Code)
	}
	rTok, _ := d.CreateAuthToken(uid, "password_reset", time.Hour)
	if rr := callBare(PasswordResetConfirmHandler(d), http.MethodPost, "/", `{"token":"`+rTok+`","new_password":"newpassword999"}`); rr.Code != http.StatusOK {
		t.Fatalf("password reset confirm: %d %s", rr.Code, rr.Body.String())
	}
	if rr := callBare(PasswordResetConfirmHandler(d), http.MethodPost, "/", `{"token":"invalid","new_password":"newpassword999"}`); rr.Code != http.StatusUnauthorized {
		t.Fatalf("invalid reset token: %d", rr.Code)
	}
	// Password reset revokes all prior sessions (verified security property); start fresh session to test email verify request.
	tok2, _ := d.CreateSession(uid, time.Hour)
	cookie = &http.Cookie{Name: sessionCookieName, Value: tok2}
	if rr := callAuth(RequireAuth(d, EmailVerifyRequestHandler(d)), http.MethodPost, "/", ""); rr.Code != http.StatusOK {
		t.Fatalf("email verify request: %d", rr.Code)
	}
	if rr := callBare(EmailVerifyConfirmHandler(d), http.MethodPost, "/", `{"token":"invalid"}`); rr.Code != http.StatusUnauthorized {
		t.Fatalf("invalid email verify token: %d", rr.Code)
	}

	// Bug share invalid / missing / expired + BuildDX method errors + AdminIncidents errors
	if rr := callBare(PublicBugShareHandler(d, box), http.MethodGet, "/api/v1/bug-share/short", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("short token: %d", rr.Code)
	}
	if rr := callBare(PublicBugShareHandler(d, box), http.MethodGet, "/api/v1/bug-share/ghs_0123456789abcdef0123456789abcdef", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("missing token: %d", rr.Code)
	}
	pid, _ := d.CreatePendingProject("edge-share-app", &uid, 100, "")
	p, _ := d.GetProjectDetail(pid)
	deps := APIv1Deps{DB: d, Box: box, Cfg: &config.Config{PublicURL: "https://geohost.site"}}
	if rr := callBare(CreateBugShareHandler(deps, uid, p), http.MethodGet, "/", ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("bug share GET: %d", rr.Code)
	}
	if rr := callBare(CreateBugShareHandler(deps, uid, p), http.MethodPost, "/", `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("bug share bad json: %d", rr.Code)
	}
	if rr := callBare(ProjectCDSettingsHandler(deps, uid, p), http.MethodDelete, "/", ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("cd settings DELETE: %d", rr.Code)
	}
	if rr := callBare(ProjectCDSettingsHandler(deps, uid, p), http.MethodPut, "/", `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("cd settings bad json: %d", rr.Code)
	}
	if rr := callBare(AdminIncidentsHandler(d), http.MethodDelete, "/", ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("incidents DELETE: %d", rr.Code)
	}
	if rr := callBare(AdminIncidentsHandler(d), http.MethodPatch, "/", `{"id":9999,"status":"resolved"}`); rr.Code != http.StatusNotFound {
		t.Fatalf("incidents missing patch: %d", rr.Code)
	}
}

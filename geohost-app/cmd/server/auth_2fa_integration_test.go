package main

import (
	"net/http"
	"testing"
	"time"

	"geohost/internal/auth2fa"
)

func TestFullUserAndAdmin2FALifecycle(t *testing.T) {
	env := newTestEnv(t)

	// 1. Register user over real TLS server with Secure cookie jar.
	resp, body := env.doJSON(http.MethodPost, "/register", map[string]string{
		"email":        "user@example.test",
		"password":     "strongpass123",
		"display_name": "Test User",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: %d %s", resp.StatusCode, body)
	}

	// Verify /me sees authenticated user.
	resp, body = env.doJSON(http.MethodGet, "/me", nil, nil)
	if resp.StatusCode != http.StatusOK || !contains(body, "user@example.test") {
		t.Fatalf("/me: %d %s", resp.StatusCode, body)
	}

	// 2. Setup 2FA, reject invalid code, activate with valid TOTP.
	resp, body = env.doJSON(http.MethodPost, "/api/v1/account/2fa/setup", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("2fa setup: %d %s", resp.StatusCode, body)
	}
	setup := mustJSONMap(t, body)
	secret := setup["secret"].(string)
	recCodesIface := setup["recovery_codes"].([]any)
	rec1 := recCodesIface[0].(string)
	rec2 := recCodesIface[1].(string)

	resp, _ = env.doJSON(http.MethodPost, "/api/v1/account/2fa/enable", map[string]string{"code": "000000"}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 bad enable code, got %d", resp.StatusCode)
	}

	now := time.Now()
	enableCode, err := auth2fa.CodeAt(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	resp, body = env.doJSON(http.MethodPost, "/api/v1/account/2fa/enable", map[string]string{"code": enableCode}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("2fa enable: %d %s", resp.StatusCode, body)
	}

	// 3. Logout and confirm 2FA enforcement + replay prevention + recovery code one-time use.
	resp, _ = env.doJSON(http.MethodPost, "/logout", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout: %d", resp.StatusCode)
	}

	resp, body = env.doJSON(http.MethodPost, "/login", map[string]string{
		"email":    "user@example.test",
		"password": "strongpass123",
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized || !contains(body, `"requires_2fa":true`) {
		t.Fatalf("expected requires_2fa prompt, got %d %s", resp.StatusCode, body)
	}

	// Replay the enable code within the same 30s step -> must fail.
	resp, body = env.doJSON(http.MethodPost, "/login", map[string]string{
		"email":     "user@example.test",
		"password":  "strongpass123",
		"totp_code": enableCode,
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized || !contains(body, "already used") {
		t.Fatalf("expected replay rejection, got %d %s", resp.StatusCode, body)
	}

	// Next-step TOTP succeeds.
	nextCode, _ := auth2fa.CodeAt(secret, now.Add(30*time.Second))
	resp, body = env.doJSON(http.MethodPost, "/login", map[string]string{
		"email":     "user@example.test",
		"password":  "strongpass123",
		"totp_code": nextCode,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("2fa login failed: %d %s", resp.StatusCode, body)
	}

	// Recovery code logs in once and fails on reuse.
	resp, body = env.doJSON(http.MethodPost, "/login", map[string]string{
		"email":     "user@example.test",
		"password":  "strongpass123",
		"totp_code": rec1,
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("recovery login failed: %d %s", resp.StatusCode, body)
	}
	resp, _ = env.doJSON(http.MethodPost, "/login", map[string]string{
		"email":     "user@example.test",
		"password":  "strongpass123",
		"totp_code": rec1,
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected reused recovery code rejected, got %d", resp.StatusCode)
	}

	// 4. Active sessions: list + revoke other session.
	resp, body = env.doJSON(http.MethodGet, "/api/v1/account/sessions", nil, nil)
	if resp.StatusCode != http.StatusOK || !contains(body, `"is_current":true`) {
		t.Fatalf("sessions list: %d %s", resp.StatusCode, body)
	}
	resp, body = env.doJSON(http.MethodPost, "/api/v1/account/sessions", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke other sessions: %d %s", resp.StatusCode, body)
	}

	// 5. Non-admin cannot access /admin/login or /admin/projects.
	resp, _ = env.doJSON(http.MethodPost, "/admin/login", map[string]string{
		"email":    "user@example.test",
		"password": "strongpass123",
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 non-admin /admin/login, got %d", resp.StatusCode)
	}
	resp, _ = env.doJSON(http.MethodGet, "/admin/projects", nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 non-admin /admin/projects, got %d", resp.StatusCode)
	}

	// 6. Disable 2FA using remaining recovery code, export JSON, delete account.
	resp, body = env.doJSON(http.MethodPost, "/api/v1/account/2fa/disable", map[string]string{"code": rec2}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable 2fa: %d %s", resp.StatusCode, body)
	}
	resp, body = env.doJSON(http.MethodGet, "/api/v1/account/export", nil, nil)
	if resp.StatusCode != http.StatusOK || !contains(body, "user@example.test") {
		t.Fatalf("account export: %d %s", resp.StatusCode, body)
	}
	resp, body = env.doJSON(http.MethodDelete, "/api/v1/account", map[string]string{"confirm": "DELETE"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("account delete: %d %s", resp.StatusCode, body)
	}

	// 7. Admin 2FA login via /admin/login works end-to-end.
	adminID, err := env.app.DB.CreateAdminUser("admin@example.test", "adminpass1234", "Root Admin")
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	aSecret, _ := auth2fa.GenerateSecret()
	encSecret, _ := env.app.Box.Encrypt(aSecret)
	_, hashes, _ := auth2fa.GenerateRecoveryCodes(4)
	if err := env.app.DB.SetUserTOTPSecret(adminID, encSecret, hashes); err != nil {
		t.Fatal(err)
	}
	if err := env.app.DB.EnableUserTOTP(adminID, true); err != nil {
		t.Fatal(err)
	}

	resp, body = env.doJSON(http.MethodPost, "/admin/login", map[string]string{
		"email":    "admin@example.test",
		"password": "adminpass1234",
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized || !contains(body, `"requires_2fa":true`) {
		t.Fatalf("expected admin requires_2fa, got %d %s", resp.StatusCode, body)
	}

	aCode, _ := auth2fa.CodeAt(aSecret, time.Now())
	resp, body = env.doJSON(http.MethodPost, "/admin/login", map[string]string{
		"email":     "admin@example.test",
		"password":  "adminpass1234",
		"totp_code": aCode,
	}, nil)
	if resp.StatusCode != http.StatusOK || !contains(body, `"is_admin":true`) {
		t.Fatalf("admin 2fa login: %d %s", resp.StatusCode, body)
	}

	// Admin endpoints now accessible.
	for _, p := range []string{"/admin/projects", "/admin/doctor", "/admin/ops-events", "/admin/incidents", "/admin/audit-logs"} {
		resp, body = env.doJSON(http.MethodGet, p, nil, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("admin GET %s: %d %s", p, resp.StatusCode, body)
		}
	}
}

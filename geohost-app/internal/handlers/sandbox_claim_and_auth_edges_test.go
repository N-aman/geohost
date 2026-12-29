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
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
)

func TestSandboxAnd2FALoginEdgePaths(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("e"), 32))
	uid, _ := d.CreatePasswordUser("twofa@example.com", "password123", "TwoFA")

	// Setup + enable 2FA
	secret, _ := auth2fa.GenerateSecret()
	plain, hashes, _ := auth2fa.GenerateRecoveryCodes(2)
	enc, _ := box.Encrypt(secret)
	_ = d.SetUserTOTPSecret(uid, enc, hashes)
	_ = d.EnableUserTOTP(uid, true)

	// Invalid 2FA code -> 401 requires_2fa
	rrBad := httptest.NewRecorder()
	LoginHandlerWith2FA(d, box)(rrBad, httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"email":"twofa@example.com","password":"password123","totp_code":"000000"}`)))
	if rrBad.Code != http.StatusUnauthorized || !strings.Contains(rrBad.Body.String(), "requires_2fa") {
		t.Fatalf("expected 401 requires_2fa, got %d %s", rrBad.Code, rrBad.Body.String())
	}

	// Recovery code login succeeds
	rrRec := httptest.NewRecorder()
	LoginHandlerWith2FA(d, box)(rrRec, httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"email":"twofa@example.com","password":"password123","totp_code":"`+plain[0]+`"}`)))
	if rrRec.Code != http.StatusOK {
		t.Fatalf("expected 200 recovery login, got %d %s", rrRec.Code, rrRec.Body.String())
	}

	// AdminLoginHandlerWith2FA wrapper returns 401 for non-admin
	rrAdm := httptest.NewRecorder()
	AdminLoginHandlerWith2FA(d, box)(rrAdm, httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(`{"email":"twofa@example.com","password":"password123"}`)))
	if rrAdm.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 non-admin, got %d", rrAdm.Code)
	}

	// SandboxClaimHandler method, unauth, bad json, expired token
	claimH := SandboxClaimHandler(d, box)
	if rr := httptest.NewRecorder(); func() int { claimH(rr, httptest.NewRequest(http.MethodGet, "/", nil)); return rr.Code }() != http.StatusMethodNotAllowed {
		t.Fatal("expected 405")
	}
	if rr := httptest.NewRecorder(); func() int { claimH(rr, httptest.NewRequest(http.MethodPost, "/", nil)); return rr.Code }() != http.StatusUnauthorized {
		t.Fatal("expected 401")
	}
	tok, _ := d.CreateSession(uid, time.Hour)
	expPayload, _ := json.Marshal(sandboxClaimPayload{ProjectID: 1, Subdomain: "sb-1", ExpiresAt: time.Now().Add(-time.Hour).Unix()})
	expTok, _ := box.Encrypt(string(expPayload))
	reqExp := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"claim_token":"`+expTok+`"}`))
	reqExp.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	rrExp := httptest.NewRecorder()
	RequireAuth(d, claimH)(rrExp, reqExp)
	if rrExp.Code != http.StatusGone {
		t.Fatalf("expected 410 expired claim token, got %d %s", rrExp.Code, rrExp.Body.String())
	}
	reqBadJ := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{bad`))
	reqBadJ.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	rrBadJ := httptest.NewRecorder()
	RequireAuth(d, claimH)(rrBadJ, reqBadJ)
	if rrBadJ.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 bad json, got %d", rrBadJ.Code)
	}
	rrNilBox := httptest.NewRecorder()
	reqNB := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"claim_token":"abc"}`))
	reqNB.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	RequireAuth(d, SandboxClaimHandler(d, nil))(rrNilBox, reqNB)
	if rrNilBox.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 nil box, got %d", rrNilBox.Code)
	}
	rrCreateBad := httptest.NewRecorder()
	SandboxCreateHandler(d, box, t.TempDir(), "geohost.site", "https://geohost.site", nil)(rrCreateBad, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{bad`)))
	if rrCreateBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 bad json sandbox create, got %d", rrCreateBad.Code)
	}
}

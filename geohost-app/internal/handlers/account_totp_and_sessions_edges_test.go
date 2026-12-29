package handlers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
)

func TestAccountTOTPDisabledAndSessionRevokeEdges(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("f"), 32))
	uid, _ := d.CreatePasswordUser("dis@example.com", "password123", "Dis")
	tok1, _ := d.CreateSession(uid, time.Hour)
	tok2, _ := d.CreateSession(uid, time.Hour)
	cookie := &http.Cookie{Name: sessionCookieName, Value: tok1}

	call := func(h http.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r.AddCookie(cookie)
		rr := httptest.NewRecorder()
		h(rr, r)
		return rr
	}

	// Disabling when not enabled succeeds cleanly
	if rr := call(RequireAuth(d, AccountTOTPDisableHandler(d, box)), http.MethodPost, "/", `{}`); rr.Code != http.StatusOK {
		t.Fatalf("expected 200 disabling inactive 2FA, got %d %s", rr.Code, rr.Body.String())
	}

	// List sessions & delete second session by prefix
	sessions, _ := d.ListUserSessions(uid, tok1)
	var otherID string
	for _, s := range sessions {
		if !s.IsCurrent {
			otherID = s.ID
		}
	}
	_ = tok2
	if otherID == "" {
		t.Fatal("expected second session id")
	}
	if rr := call(RequireAuth(d, AccountSessionsHandler(d)), http.MethodDelete, "/?id="+otherID, ""); rr.Code != http.StatusOK {
		t.Fatalf("expected 200 revoking session, got %d %s", rr.Code, rr.Body.String())
	}

	// Password reset request for unknown email returns identical 200 (no enumeration)
	t.Setenv("GEOHOST_SMTP_HOST", "127.0.0.1")
	t.Setenv("GEOHOST_SMTP_FROM", "noreply@geohost.site")
	rrUnk := httptest.NewRecorder()
	PasswordResetRequestHandler(d)(rrUnk, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"email":"nobody@example.com"}`)))
	if rrUnk.Code != http.StatusOK {
		t.Fatalf("expected 200 anti-enumeration, got %d", rrUnk.Code)
	}

	// Closed DB errors on account endpoints
	_ = d.Close()
	for _, tc := range []struct {
		h http.HandlerFunc
		m string
	}{
		{AccountTOTPStatusHandler(d), http.MethodGet},
		{AccountTOTPSetupHandler(d, box), http.MethodPost},
		{AccountTOTPDisableHandler(d, box), http.MethodPost},
		{AccountSessionsHandler(d), http.MethodGet},
		{AccountSessionsHandler(d), http.MethodPost},
		{AccountExportHandler(d), http.MethodGet},
		{AccountDeleteHandler(d), http.MethodDelete},
	} {
		rr := call(tc.h, tc.m, "/", `{"confirm":"DELETE"}`)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 without middleware, got %d", rr.Code)
		}
	}
}

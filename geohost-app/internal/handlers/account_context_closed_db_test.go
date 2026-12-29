package handlers

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
)

func TestAccountSecurityClosedDBHandlers(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("c"), 32))

	callWithUID := func(h http.HandlerFunc, method, target, body string) int {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), userContextKey, int64(1)))
		rr := httptest.NewRecorder()
		h(rr, r)
		return rr.Code
	}

	if code := callWithUID(AccountTOTPStatusHandler(d), http.MethodGet, "/", ""); code != http.StatusInternalServerError {
		t.Fatalf("status closed db: %d", code)
	}
	if code := callWithUID(AccountTOTPSetupHandler(d, box), http.MethodPost, "/", ""); code != http.StatusInternalServerError {
		t.Fatalf("setup closed db: %d", code)
	}
	if code := callWithUID(AccountTOTPDisableHandler(d, box), http.MethodPost, "/", `{}`); code != http.StatusInternalServerError {
		t.Fatalf("disable closed db: %d", code)
	}
	if code := callWithUID(AccountSessionsHandler(d), http.MethodGet, "/", ""); code != http.StatusInternalServerError {
		t.Fatalf("sessions get closed db: %d", code)
	}
	if code := callWithUID(AccountSessionsHandler(d), http.MethodPost, "/", ""); code != http.StatusInternalServerError {
		t.Fatalf("sessions post closed db: %d", code)
	}
	if code := callWithUID(AccountExportHandler(d), http.MethodGet, "/", ""); code != http.StatusInternalServerError {
		t.Fatalf("export closed db: %d", code)
	}
	if code := callWithUID(AccountDeleteHandler(d), http.MethodDelete, "/", `{"confirm":"DELETE"}`); code != http.StatusInternalServerError {
		t.Fatalf("delete closed db: %d", code)
	}
	t.Setenv("GEOHOST_SMTP_HOST", "127.0.0.1")
	t.Setenv("GEOHOST_SMTP_FROM", "noreply@geohost.site")
	if code := callWithUID(EmailVerifyRequestHandler(d), http.MethodPost, "/", ""); code != http.StatusInternalServerError {
		t.Fatalf("verify email req closed db: %d", code)
	}
}

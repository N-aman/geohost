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

func TestFinalCDSettingsAndSandboxClosedDBEdges(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("n"), 32))
	uid, _ := d.CreatePasswordUser("final@example.com", "password123", "Final")
	pid, _ := d.CreatePendingProject("final-cd-app", &uid, 100, "")
	p, _ := d.GetProjectDetail(pid)
	deps := APIv1Deps{DB: d, Box: box}

	// Clearing alert webhook URL with empty string succeeds
	rrClr := httptest.NewRecorder()
	ProjectCDSettingsHandler(deps, uid, p)(rrClr, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"alert_webhook_url":""}`)))
	if rrClr.Code != http.StatusOK || !strings.Contains(rrClr.Body.String(), `"alert_webhook_configured":false`) {
		t.Fatalf("expected webhook cleared, got %d %s", rrClr.Code, rrClr.Body.String())
	}

	// Closed DB branches
	_ = d.Close()
	if rr := httptest.NewRecorder(); func() int { ProjectCDSettingsHandler(deps, uid, p)(rr, httptest.NewRequest(http.MethodGet, "/", nil)); return rr.Code }() != http.StatusInternalServerError {
		t.Fatal("expected 500 GET cd-settings closed db")
	}
	if rr := httptest.NewRecorder(); func() int { ProjectCDSettingsHandler(deps, uid, p)(rr, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"wait_for_ci":true}`))); return rr.Code }() != http.StatusInternalServerError {
		t.Fatal("expected 500 PUT cd-settings closed db")
	}
	if rr := httptest.NewRecorder(); func() int { SandboxCreateHandler(d, box, t.TempDir(), "geohost.site", "https://geohost.site", nil)(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"html":"<h1>x</h1>"}`))); return rr.Code }() != http.StatusInternalServerError {
		t.Fatal("expected 500 sandbox create closed db")
	}
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"code":"123456"}`))
	r = r.WithContext(context.WithValue(r.Context(), userContextKey, int64(1)))
	rr := httptest.NewRecorder()
	AccountTOTPEnableHandler(d, box)(rr, r)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 enable closed db, got %d", rr.Code)
	}
	if n := ReapExpiredSandboxes(d, t.TempDir()); n != 0 {
		t.Fatalf("expected 0 on closed db reap, got %d", n)
	}
}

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

func TestBuildCancelerAndProjectCDSettings(t *testing.T) {
	canceled := false
	bc := NewBuildCanceler()
	_, cancel := context.WithCancel(context.Background())
	bc.Register(42, func() {
		canceled = true
		cancel()
	})
	if !bc.Cancel(42) || !canceled {
		t.Fatal("expected build canceler to invoke cancel func")
	}
	if bc.Cancel(42) {
		t.Fatal("second cancel should return false")
	}
	bc.Register(99, cancel)
	bc.Unregister(99)
	if bc.Cancel(99) {
		t.Fatal("unregistered build should return false")
	}

	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("s"), 32))
	uid, _ := d.CreatePasswordUser("cd@example.com", "password123", "CD")
	pid, _ := d.CreatePendingProject("cd-hook-app", &uid, 100, "")
	p, _ := d.GetProjectDetail(pid)
	deps := APIv1Deps{DB: d, Box: box}

	// Reject non-http webhook URL
	bad := httptest.NewRecorder()
	ProjectCDSettingsHandler(deps, uid, p)(bad, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"alert_webhook_url":"ftp://bad"}`)))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad webhook scheme, got %d", bad.Code)
	}

	// Save valid CD settings
	put := httptest.NewRecorder()
	ProjectCDSettingsHandler(deps, uid, p)(put, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"alert_webhook_url":"https://discord.com/api/webhooks/1/2","pre_deploy_command":"npm run migrate","wait_for_ci":true,"runtime_version":"node:22-alpine"}`)))
	if put.Code != http.StatusOK || !strings.Contains(put.Body.String(), `"alert_webhook_configured":true`) {
		t.Fatalf("PUT cd-settings failed: %d %s", put.Code, put.Body.String())
	}

	// Read back
	get := httptest.NewRecorder()
	ProjectCDSettingsHandler(deps, uid, p)(get, httptest.NewRequest(http.MethodGet, "/", nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "node:22-alpine") {
		t.Fatalf("GET cd-settings failed: %d %s", get.Code, get.Body.String())
	}
}

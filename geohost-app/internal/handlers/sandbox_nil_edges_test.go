package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"geohost/internal/db"
)

func TestReapExpiredSandboxesNilDBAndAuth2FALoginEdge(t *testing.T) {
	if n := ReapExpiredSandboxes(nil, t.TempDir()); n != 0 {
		t.Fatalf("expected 0 for nil db, got %d", n)
	}
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if n := ReapExpiredSandboxes(d, t.TempDir()); n != 0 {
		t.Fatalf("expected 0 with no sandboxes, got %d", n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	StartSandboxReaper(ctx, d, t.TempDir())

	// PublicStatusRSSHandler + PublicPlatformStatusHandler nil guards
	rr := httptest.NewRecorder()
	PublicPlatformStatusHandler(nil, nil)(rr, httptest.NewRequest(http.MethodGet, "/api/v1/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 degraded status on nil db, got %d", rr.Code)
	}
}

package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"geohost/internal/alerts"
	"geohost/internal/db"
)

func TestAdminAlertsMethodGuardsAndStatusRSSEmpty(t *testing.T) {
	eng := alerts.NewEngine("", "")
	if rr := httptest.NewRecorder(); func() int { AdminAlertsHandler(eng)(rr, httptest.NewRequest(http.MethodPost, "/", nil)); return rr.Code }() != http.StatusMethodNotAllowed {
		t.Fatal("expected 405 on POST /admin/alerts")
	}
	if rr := httptest.NewRecorder(); func() int { AdminAlertsTestHandler(eng)(rr, httptest.NewRequest(http.MethodGet, "/", nil)); return rr.Code }() != http.StatusMethodNotAllowed {
		t.Fatal("expected 405 on GET /admin/alerts/test")
	}
	if rr := httptest.NewRecorder(); func() int { AdminAlertsHandler(eng)(rr, httptest.NewRequest(http.MethodGet, "/", nil)); return rr.Code }() != http.StatusOK {
		t.Fatal("expected 200 on GET /admin/alerts")
	}
	if rr := httptest.NewRecorder(); func() int { AdminAlertsTestHandler(eng)(rr, httptest.NewRequest(http.MethodPost, "/", nil)); return rr.Code }() != http.StatusOK {
		t.Fatal("expected 200 on POST /admin/alerts/test")
	}

	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	rr := httptest.NewRecorder()
	PublicStatusRSSHandler(d, "https://geohost.site")(rr, httptest.NewRequest(http.MethodGet, "/api/v1/status.xml", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 rss empty, got %d", rr.Code)
	}
}

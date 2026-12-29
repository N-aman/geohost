package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"geohost/internal/db"
)

func TestPublicBadgeAndReceiptExtraEdges(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Rejected badge returns OFFLINE
	pid, _ := d.CreatePendingProject("badge-rej-app", nil, 40, "")
	_, _ = d.Conn().Exec(`UPDATE projects SET status='rejected' WHERE id=?`, pid)
	rr := httptest.NewRecorder()
	PublicBadgeHandler(d)(rr, httptest.NewRequest(http.MethodGet, "/api/v1/badge/badge-rej-app.svg", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 rejected badge, got %d", rr.Code)
	}

	// Receipt method guard & unknown subdomain
	rrM := httptest.NewRecorder()
	PublicReceiptHandler(d)(rrM, httptest.NewRequest(http.MethodPost, "/api/v1/receipt/badge-rej-app", nil))
	if rrM.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rrM.Code)
	}
	rr404 := httptest.NewRecorder()
	PublicReceiptHandler(d)(rr404, httptest.NewRequest(http.MethodGet, "/api/v1/receipt/unknown-app", nil))
	if rr404.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr404.Code)
	}
}

package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"geohost/internal/db"
)

func TestPublicBadgeStatusesAndInvalidCases(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	h := PublicBadgeHandler(d)
	if rr := httptest.NewRecorder(); func() int { h(rr, httptest.NewRequest(http.MethodPost, "/api/v1/badge/app.svg", nil)); return rr.Code }() != http.StatusMethodNotAllowed {
		t.Fatal("expected 405")
	}
	if rr := httptest.NewRecorder(); func() int { h(rr, httptest.NewRequest(http.MethodGet, "/api/v1/badge/!!.svg", nil)); return rr.Code }() != http.StatusNotFound {
		t.Fatal("expected 404 invalid subdomain")
	}
	if rr := httptest.NewRecorder(); func() int { h(rr, httptest.NewRequest(http.MethodGet, "/api/v1/badge/missing-app.svg", nil)); return rr.Code }() != http.StatusNotFound {
		t.Fatal("expected 404 unknown subdomain")
	}

	p1, _ := d.CreatePendingProject("badge-pend-app", nil, 80, "")
	p2, _ := d.CreatePendingProject("badge-susp-app", nil, 60, "")
	p3, _ := d.CreatePendingProject("badge-live-app", nil, 99, "")
	_, _ = d.Conn().Exec(`UPDATE projects SET status='suspended' WHERE id=?`, p2)
	_, _ = d.Conn().Exec(`UPDATE projects SET status='approved', last_probe='{"ok":false,"routes":[{"latency_ms":42}]}' WHERE id=?`, p3)
	_ = p1

	for _, tc := range []struct {
		sub  string
		want string
	}{
		{"badge-pend-app", "REVIEW"},
		{"badge-susp-app", "OFFLINE"},
		{"badge-live-app", "DEGRADED"},
	} {
		rr := httptest.NewRecorder()
		h(rr, httptest.NewRequest(http.MethodGet, "/api/v1/badge/"+tc.sub+".svg", nil))
		if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), tc.want) {
			t.Fatalf("badge %s expected %s, got %d %s", tc.sub, tc.want, rr.Code, rr.Body.String())
		}
	}
}

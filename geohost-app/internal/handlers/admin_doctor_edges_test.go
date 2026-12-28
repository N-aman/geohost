package handlers

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"geohost/internal/db"
)

func TestAdminDoctorLogLevelAndProductToolsEdges(t *testing.T) {
	// Log level nil var, GET, bad method, bad JSON, warn, error, invalid
	rrNil := httptest.NewRecorder()
	AdminLogLevelHandler(nil)(rrNil, httptest.NewRequest(http.MethodGet, "/admin/log-level", nil))
	if rrNil.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 nil levelVar, got %d", rrNil.Code)
	}
	lv := new(slog.LevelVar)
	h := AdminLogLevelHandler(lv)
	rrBadM := httptest.NewRecorder()
	h(rrBadM, httptest.NewRequest(http.MethodDelete, "/", nil))
	if rrBadM.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rrBadM.Code)
	}
	rrBadJ := httptest.NewRecorder()
	h(rrBadJ, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{bad`)))
	if rrBadJ.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 bad JSON, got %d", rrBadJ.Code)
	}
	for _, tc := range []struct {
		lvl  string
		want int
	}{
		{"info", http.StatusOK},
		{"warn", http.StatusOK},
		{"error", http.StatusOK},
		{"bogus", http.StatusBadRequest},
	} {
		rr := httptest.NewRecorder()
		h(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"level":"`+tc.lvl+`"}`)))
		if rr.Code != tc.want {
			t.Fatalf("level=%s want=%d got=%d", tc.lvl, tc.want, rr.Code)
		}
	}

	// AdminDoctor + AdminIncidentBundle with diskFreeFn and audit logs
	d, _ := db.Open(":memory:")
	defer d.Close()
	d.RecordAuditLog(nil, "test.action", nil, "meta")
	deps := AdminDeps{DB: d}
	rrDoc := httptest.NewRecorder()
	AdminDoctorHandler(deps, t.TempDir(), func() float64 { return 55.0 })(rrDoc, httptest.NewRequest(http.MethodGet, "/admin/doctor", nil))
	if rrDoc.Code != http.StatusOK {
		t.Fatalf("doctor: %d", rrDoc.Code)
	}
	rrBun := httptest.NewRecorder()
	AdminIncidentBundleHandler(deps, t.TempDir(), func() float64 { return 55.0 })(rrBun, httptest.NewRequest(http.MethodGet, "/admin/incident-bundle", nil))
	if rrBun.Code != http.StatusOK || rrBun.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("incident bundle: %d", rrBun.Code)
	}

	// Product tools error branches
	for _, fn := range []http.HandlerFunc{ImportConfigHandler(), VibeAuditHandler(), CostReceiptHandler()} {
		rrM := httptest.NewRecorder()
		fn(rrM, httptest.NewRequest(http.MethodGet, "/", nil))
		if rrM.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405, got %d", rrM.Code)
		}
		rrJ := httptest.NewRecorder()
		fn(rrJ, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{bad`)))
		if rrJ.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rrJ.Code)
		}
	}
	rrBadImp := httptest.NewRecorder()
	ImportConfigHandler()(rrBadImp, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"filename":"unknown.yaml","content":"x"}`)))
	if rrBadImp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 unknown import file, got %d", rrBadImp.Code)
	}
}

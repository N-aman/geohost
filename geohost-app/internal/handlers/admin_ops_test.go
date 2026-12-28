package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"geohost/internal/db"
)

func TestAdminIncidentsOpsEventsAlertHistoryAndFilteredAudit(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Create, list, update incident
	post := httptest.NewRecorder()
	AdminIncidentsHandler(d)(post, httptest.NewRequest(http.MethodPost, "/admin/incidents", strings.NewReader(`{"title":"Edge restart","body":"Rolling","severity":"minor"}`)))
	if post.Code != http.StatusCreated {
		t.Fatalf("incident create: %d %s", post.Code, post.Body.String())
	}
	get := httptest.NewRecorder()
	AdminIncidentsHandler(d)(get, httptest.NewRequest(http.MethodGet, "/admin/incidents", nil))
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "Edge restart") {
		t.Fatalf("incident list: %d %s", get.Code, get.Body.String())
	}
	patch := httptest.NewRecorder()
	AdminIncidentsHandler(d)(patch, httptest.NewRequest(http.MethodPatch, "/admin/incidents", strings.NewReader(`{"id":1,"status":"resolved","body":"Done"}`)))
	if patch.Code != http.StatusOK {
		t.Fatalf("incident update: %d %s", patch.Code, patch.Body.String())
	}

	// Ops events + alert history
	_ = d.RecordOpsEvent("drift_reconciler", nil, "warning", "1 orphan", "detail")
	rrOps := httptest.NewRecorder()
	AdminOpsEventsHandler(d)(rrOps, httptest.NewRequest(http.MethodGet, "/admin/ops-events?category=drift_reconciler&limit=10", nil))
	if rrOps.Code != http.StatusOK || !strings.Contains(rrOps.Body.String(), "1 orphan") {
		t.Fatalf("ops events: %d %s", rrOps.Code, rrOps.Body.String())
	}

	_ = d.RecordAlertHistory(db.AlertHistoryRecord{AlertKey: "disk_low", Severity: "warning", Title: "Disk low"})
	rrHist := httptest.NewRecorder()
	AdminAlertHistoryHandler(d)(rrHist, httptest.NewRequest(http.MethodGet, "/admin/alerts/history?limit=10", nil))
	if rrHist.Code != http.StatusOK || !strings.Contains(rrHist.Body.String(), "Disk low") {
		t.Fatalf("alert history: %d %s", rrHist.Code, rrHist.Body.String())
	}

	// Filtered audit logs
	pid, _ := d.CreatePendingProject("audit-api-app", nil, 100, "")
	d.RecordAuditLog(&pid, "deploy.live", nil, "sha=abc")
	rrAud := httptest.NewRecorder()
	ListAuditLogsHandler(AdminDeps{DB: d})(rrAud, httptest.NewRequest(http.MethodGet, "/admin/audit-logs?q=audit-api&action=deploy.&limit=10&offset=0", nil))
	if rrAud.Code != http.StatusOK || !strings.Contains(rrAud.Body.String(), `"total":1`) {
		t.Fatalf("filtered audit logs: %d %s", rrAud.Code, rrAud.Body.String())
	}
}

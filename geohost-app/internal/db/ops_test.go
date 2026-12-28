package db

import "testing"

func TestOpsEventsAlertHistoryAndStatusUptime(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if err := d.RecordAlertHistory(AlertHistoryRecord{
		AlertKey:  "edge_5xx_high",
		Severity:  "warning",
		Title:     "Edge 5xx spike",
		Detail:    "10/100 failed",
		Delivered: true,
	}); err != nil {
		t.Fatalf("RecordAlertHistory: %v", err)
	}
	hist, err := d.ListAlertHistory(10)
	if err != nil || len(hist) != 1 || hist[0].AlertKey != "edge_5xx_high" {
		t.Fatalf("ListAlertHistory unexpected: %+v err=%v", hist, err)
	}

	if err := d.RecordOpsEvent("flight_recorder", nil, "critical", "container oom", "cid=abc"); err != nil {
		t.Fatalf("RecordOpsEvent: %v", err)
	}
	evs, err := d.ListOpsEvents("flight_recorder", 10)
	if err != nil || len(evs) != 1 || evs[0].Summary != "container oom" {
		t.Fatalf("ListOpsEvents filtered unexpected: %+v err=%v", evs, err)
	}
	allEvs, err := d.ListOpsEvents("", 0)
	if err != nil || len(allEvs) != 1 {
		t.Fatalf("ListOpsEvents all unexpected: %+v err=%v", allEvs, err)
	}

	_ = d.RecordStatusSample("operational", true, true, 4)
	_ = d.RecordStatusSample("degraded", true, false, 15)
	daily, err := d.GetDailyUptime(30)
	if err != nil || len(daily) != 1 || daily[0].Total != 2 || daily[0].OK != 1 || daily[0].Degraded != 1 {
		t.Fatalf("GetDailyUptime unexpected: %+v err=%v", daily, err)
	}

	incID, err := d.CreateStatusIncident("Scheduled maintenance", "Kernel patch", "maintenance", "investigating")
	if err != nil || incID <= 0 {
		t.Fatalf("CreateStatusIncident: %d %v", incID, err)
	}
	if err := d.UpdateStatusIncident(incID, "resolved", "Completed cleanly"); err != nil {
		t.Fatalf("UpdateStatusIncident: %v", err)
	}
	if err := d.UpdateStatusIncident(9999, "resolved", ""); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	incs, err := d.ListStatusIncidents(10)
	if err != nil || len(incs) != 1 || incs[0].Status != "resolved" || incs[0].ResolvedAt == nil {
		t.Fatalf("ListStatusIncidents unexpected: %+v err=%v", incs, err)
	}

	pid, err := d.CreatePendingProject("audit-filter-app", nil, 100, "")
	if err != nil {
		t.Fatal(err)
	}
	d.RecordAuditLog(&pid, "deploy.dynamic_live", nil, "ok")
	d.RecordAuditLog(&pid, "breaker.tripped", nil, "rpm")
	entries, total, err := d.ListAuditLogsFiltered("audit-filter", "deploy.", 10, 0)
	if err != nil || total != 1 || len(entries) != 1 || entries[0].Subdomain != "audit-filter-app" {
		t.Fatalf("ListAuditLogsFiltered unexpected: total=%d entries=%+v err=%v", total, entries, err)
	}

	if err := d.SaveProjectSLSAProvenance(pid, `{"_type":"https://in-toto.io/Statement/v1"}`); err != nil {
		t.Fatal(err)
	}
	raw, err := d.GetProjectSLSAProvenance(pid)
	if err != nil || raw == "" {
		t.Fatalf("GetProjectSLSAProvenance unexpected: %q %v", raw, err)
	}
}

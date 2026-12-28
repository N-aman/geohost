package diag

import (
	"context"
	"errors"
	"strings"
	"testing"

	"geohost/internal/db"
)

func TestDoctorBranchesAndDriftDetection(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Healthy path
	okRep := RunDoctor(context.Background(), d, 2.0, 45.0, func(context.Context) (map[string]string, error) {
		return map[string]string{}, nil
	})
	if okRep.Status != "healthy" {
		t.Fatalf("expected healthy, got %+v", okRep)
	}

	// Degraded path (disk < 15%, backup > 30h, docker inspector error)
	warnRep := RunDoctor(context.Background(), d, 48.0, 12.0, func(context.Context) (map[string]string, error) {
		return nil, errors.New("docker down")
	})
	if warnRep.Status != "degraded" {
		t.Fatalf("expected degraded, got %+v", warnRep)
	}

	// Critical path (nil db, disk < 8%)
	critRep := RunDoctor(context.Background(), nil, -1, 4.0, func(context.Context) (map[string]string, error) {
		return map[string]string{}, nil
	})
	if critRep.Status != "critical" {
		t.Fatalf("expected critical, got %+v", critRep)
	}

	// Drift detection: missing_container and stopped_unexpectedly
	p1, _ := d.CreatePendingProject("drift-missing-app", nil, 100, "")
	p2, _ := d.CreatePendingProject("drift-stopped-app", nil, 100, "")
	_, _ = d.Conn().Exec(`UPDATE projects SET status='approved', project_type='dynamic', runtime_status='running', runtime_container_id='111111111111aaaa' WHERE id=?`, p1)
	_, _ = d.Conn().Exec(`UPDATE projects SET status='approved', project_type='dynamic', runtime_status='running', runtime_container_id='222222222222bbbb' WHERE id=?`, p2)
	repDrift := RunDoctor(context.Background(), d, 1.0, 50.0, func(context.Context) (map[string]string, error) {
		return map[string]string{"222222222222": "exited"}, nil
	})
	if repDrift.Status != "critical" || len(repDrift.Drift) != 2 {
		t.Fatalf("expected 2 drift items, got %+v", repDrift)
	}

	// Incident bundle ignores empty names and strips traversal
	zipBytes, err := BuildIncidentBundle(repDrift, map[string]string{"  ": "skip", "../logs.txt": "gh_live_abcdef0123456789ABCDEF"})
	if err != nil || len(zipBytes) == 0 || strings.Contains(string(zipBytes), "gh_live_abcdef0123456789ABCDEF") {
		t.Fatalf("BuildIncidentBundle unexpected: len=%d err=%v", len(zipBytes), err)
	}
}

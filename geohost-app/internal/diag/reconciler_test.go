package diag

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"geohost/internal/db"
)

func TestRunDoctorWarningAndErrorBranches(t *testing.T) {
	// nil DB + critical disk + stale backup + docker inspector error
	rep := RunDoctor(context.Background(), nil, 48.0, 5.0, func(context.Context) (map[string]string, error) {
		return nil, errors.New("docker down")
	})
	if rep.Status != "critical" || len(rep.Checks) < 4 {
		t.Fatalf("unexpected report: %+v", rep)
	}

	// warn disk + ok backup
	repWarn := RunDoctor(context.Background(), nil, 2.0, 10.0, func(context.Context) (map[string]string, error) {
		return map[string]string{}, nil
	})
	if repWarn.Status != "critical" { // nil db is critical
		t.Fatalf("expected critical with nil db, got %+v", repWarn)
	}

	// StartDriftReconciler with canceled context returns cleanly
	database, err := db.Open(filepath.Join(t.TempDir(), "rec.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	StartDriftReconciler(context.Background(), nil, time.Minute, nil)
	ctx, cancel := context.WithCancel(context.Background())
	StartDriftReconciler(ctx, database, time.Millisecond, func(context.Context) (map[string]string, error) {
		return map[string]string{}, nil
	})
	cancel()
	time.Sleep(10 * time.Millisecond)

	// DetectDrift stopped_unexpectedly
	uid, _ := database.CreatePasswordUser("d@example.com", "Sup3rStr0ng!Pass", "D")
	pid, _ := database.CreateProject(db.CreateProjectParams{
		OwnerID: &uid, Subdomain: "driftapp", ProjectType: "dynamic", SourceType: "github", Status: "approved", ScanScore: 100,
	})
	_ = database.SetProjectRuntime(pid, "aabbccddeeff", 12002, "running")
	items, err := DetectDrift(context.Background(), database, func(context.Context) (map[string]string, error) {
		return map[string]string{"aabbccddeeff": "exited"}, nil
	})
	if err != nil || len(items) != 1 || items[0].Issue != "stopped_unexpectedly" {
		t.Fatalf("expected stopped_unexpectedly drift, got items=%+v err=%v", items, err)
	}
}

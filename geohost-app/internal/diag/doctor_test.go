package diag

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"geohost/internal/db"
)

func TestDetectDriftAndDoctorBundle(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	uid, err := database.CreatePasswordUser("ops@example.com", "Sup3rStr0ng!Pass", "Ops")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := database.CreateProject(db.CreateProjectParams{
		OwnerID:     &uid,
		Subdomain:   "alpha",
		ProjectType: "dynamic",
		SourceType:  "github",
		Status:      "approved",
		ScanScore:   100,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = database.SetProjectRuntime(pid, "deadbeef1234", 12001, "sleeping")

	// Missing container triggers drift failure
	rep := RunDoctor(context.Background(), database, 2.0, 60.0, func(context.Context) (map[string]string, error) {
		return map[string]string{}, nil
	})
	if rep.Status != "critical" || len(rep.Drift) != 1 || rep.Drift[0].Issue != "missing_container" {
		t.Fatalf("expected critical missing_container drift, got %+v", rep)
	}

	// Present stopped sleeping container -> healthy
	repOK := RunDoctor(context.Background(), database, 2.0, 60.0, func(context.Context) (map[string]string, error) {
		return map[string]string{"deadbeef1234": "exited"}, nil
	})
	if repOK.Status != "healthy" || len(repOK.Drift) != 0 {
		t.Fatalf("expected healthy, got %+v", repOK)
	}

	// Bundle redacts secrets
	zbytes, err := BuildIncidentBundle(rep, map[string]string{
		"recent.log": "token=gh_live_supersecretvalue1234567890",
	})
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zbytes), int64(len(zbytes)))
	if err != nil {
		t.Fatal(err)
	}
	var logContent string
	for _, f := range zr.File {
		if f.Name == "recent.log" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			_ = rc.Close()
			logContent = string(b)
		}
	}
	if strings.Contains(logContent, "gh_live_supersecretvalue1234567890") {
		t.Fatalf("expected secret redacted in incident bundle, got %q", logContent)
	}
}

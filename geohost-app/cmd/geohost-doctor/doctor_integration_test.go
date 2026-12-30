package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"geohost/internal/db"
)

func TestDoctorBinaryAgainstTempDB(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "data", "geohost.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()

	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(backupDir, "geohost-20261230.db.enc"), []byte("bak"), 0o644)

	bin := filepath.Join(dir, "geohost-doctor")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build geohost-doctor: %v\n%s", err, out)
	}

	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "GEOHOST_DB_PATH="+dbPath, "GEOHOST_BACKUP_DIR="+backupDir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("doctor exited with error: %v\n%s", err, out)
	}
	var rep map[string]any
	if err := json.Unmarshal(out, &rep); err != nil {
		t.Fatalf("invalid doctor JSON: %v\n%s", err, out)
	}
	if _, ok := rep["status"]; !ok {
		t.Fatalf("missing status field in doctor output: %s", out)
	}
}

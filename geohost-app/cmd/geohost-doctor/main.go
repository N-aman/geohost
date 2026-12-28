// Command geohost-doctor runs self-diagnostics (SQLite, disk, backups, DB-vs-Docker drift).
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"geohost/internal/alerts"
	"geohost/internal/db"
	"geohost/internal/diag"
)

func main() {
	dbPath := os.Getenv("GEOHOST_DB_PATH")
	if dbPath == "" {
		dbPath = "/srv/geohost/data/geohost.db"
	}
	backupDir := os.Getenv("GEOHOST_BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join(filepath.Dir(filepath.Dir(dbPath)), "backups")
	}
	database, err := db.Open(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: failed opening db %s: %v\n", dbPath, err)
		os.Exit(1)
	}
	defer database.Close()

	ageHrs, _ := alerts.LatestBackupAgeHours(backupDir)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rep := diag.RunDoctor(ctx, database, ageHrs, -1, nil)
	out, _ := json.MarshalIndent(rep, "", "  ")
	fmt.Println(string(out))
	if rep.Status == "critical" {
		os.Exit(2)
	}
}

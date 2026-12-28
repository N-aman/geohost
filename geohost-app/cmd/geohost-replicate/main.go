// Command geohost-replicate encrypts the latest verified GeoHost SQLite backup
// with AES-256-GCM (GHBK1) and uploads it to any S3-compatible off-site store
// (Backblaze B2, Cloudflare R2, OCI Object Storage, MinIO, AWS S3).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"geohost/internal/backup"
)

func main() {
	s3 := backup.LoadS3ConfigFromEnv()
	if !s3.Configured() {
		slog.Info("geohost-replicate skipping off-site upload: GEOHOST_S3_* not configured")
		return
	}
	backupDir := strings.TrimSpace(os.Getenv("GEOHOST_BACKUP_DIR"))
	if backupDir == "" {
		backupDir = "/srv/geohost/backups"
	}
	secret := strings.TrimSpace(os.Getenv("GEOHOST_BACKUP_KEY"))
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("ENCRYPTION_KEY"))
	}
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("GEOHOST_ENCRYPTION_KEY"))
	}
	if secret == "" {
		slog.Error("missing GEOHOST_BACKUP_KEY / ENCRYPTION_KEY")
		os.Exit(1)
	}

	targetFile := ""
	if len(os.Args) > 1 && strings.TrimSpace(os.Args[1]) != "" {
		targetFile = os.Args[1]
		name := filepath.Base(targetFile)
		if !backup.IsValidBackupName(name) {
			slog.Error("invalid backup filename", "name", name)
			os.Exit(1)
		}
	} else {
		list, err := backup.ListBackups(backupDir)
		if err != nil || len(list) == 0 {
			slog.Error("no verified backups found", "dir", backupDir, "err", err)
			os.Exit(1)
		}
		targetFile = filepath.Join(backupDir, list[0].Name)
	}

	plain, err := os.ReadFile(targetFile)
	if err != nil {
		slog.Error("read backup failed", "file", targetFile, "err", err)
		os.Exit(1)
	}
	enc, err := backup.EncryptBytes(plain, backup.DeriveBackupKey(secret))
	if err != nil {
		slog.Error("encrypt backup failed", "err", err)
		os.Exit(1)
	}

	objKey := "geohost/" + filepath.Base(targetFile) + ".enc"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := backup.UploadS3(ctx, s3, objKey, enc, time.Now().UTC()); err != nil {
		slog.Error("off-site upload failed", "err", err)
		os.Exit(1)
	}
	fmt.Printf("Off-site encrypted backup uploaded: s3://%s/%s (%d bytes)\n", s3.Bucket, objKey, len(enc))
}

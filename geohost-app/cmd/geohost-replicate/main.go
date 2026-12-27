// Command geohost-replicate encrypts the latest verified GeoHost SQLite backup
// with AES-256-GCM (GHBK1) and uploads it to any S3-compatible off-site store
// (Backblaze B2, Cloudflare R2, OCI Object Storage, MinIO, AWS S3).
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"geohost/internal/backup"
)

func main() {
	s3 := backup.LoadS3ConfigFromEnv()
	if !s3.Configured() {
		log.Println("geohost-replicate: GEOHOST_S3_* not configured; skipping off-site upload")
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
		log.Fatal("geohost-replicate: missing GEOHOST_BACKUP_KEY / ENCRYPTION_KEY")
	}

	targetFile := ""
	if len(os.Args) > 1 && strings.TrimSpace(os.Args[1]) != "" {
		targetFile = os.Args[1]
		name := filepath.Base(targetFile)
		if !backup.IsValidBackupName(name) {
			log.Fatalf("geohost-replicate: invalid backup filename %q", name)
		}
	} else {
		list, err := backup.ListBackups(backupDir)
		if err != nil || len(list) == 0 {
			log.Fatalf("geohost-replicate: no verified backups found in %s (err=%v)", backupDir, err)
		}
		targetFile = filepath.Join(backupDir, list[0].Name)
	}

	plain, err := os.ReadFile(targetFile)
	if err != nil {
		log.Fatalf("geohost-replicate: read %s: %v", targetFile, err)
	}
	enc, err := backup.EncryptBytes(plain, backup.DeriveBackupKey(secret))
	if err != nil {
		log.Fatalf("geohost-replicate: encrypt: %v", err)
	}

	objKey := "geohost/" + filepath.Base(targetFile) + ".enc"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := backup.UploadS3(ctx, s3, objKey, enc, time.Now().UTC()); err != nil {
		log.Fatalf("geohost-replicate: upload failed: %v", err)
	}
	fmt.Printf("Off-site encrypted backup uploaded: s3://%s/%s (%d bytes)\n", s3.Bucket, objKey, len(enc))
}

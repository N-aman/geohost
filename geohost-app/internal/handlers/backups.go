package handlers

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"geohost/internal/backup"
)

type BackupDeps struct {
	BackupDir    string
	BackupSecret string
	S3           backup.S3Config
}

// AdminBackupsListHandler serves GET /admin/backups listing verified SQLite archives & S3 state.
func AdminBackupsListHandler(deps BackupDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		list, err := backup.ListBackups(deps.BackupDir)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed listing backups")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"s3_replication_configured": deps.S3.Configured(),
			"encryption":                "AES-256-GCM (GHBK1)",
			"backups":                   list,
		})
	}
}

// AdminBackupDownloadHandler serves GET /admin/backups/download?name=latest|<filename>
// returning an AES-256-GCM encrypted backup stream for zero-cost off-site pulls.
func AdminBackupDownloadHandler(deps BackupDeps) http.HandlerFunc {
	key := backup.DeriveBackupKey(deps.BackupSecret)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if name == "" || name == "latest" {
			list, err := backup.ListBackups(deps.BackupDir)
			if err != nil || len(list) == 0 {
				WriteJSONError(w, http.StatusNotFound, "no backups available")
				return
			}
			name = list[0].Name
		}
		if !backup.IsValidBackupName(name) {
			WriteJSONError(w, http.StatusBadRequest, "invalid backup filename")
			return
		}
		raw, err := os.ReadFile(filepath.Join(deps.BackupDir, name))
		if err != nil {
			WriteJSONError(w, http.StatusNotFound, "backup not found")
			return
		}
		enc, err := backup.EncryptBytes(raw, key)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "encryption failed")
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.enc"`, name))
		w.Header().Set("X-GeoHost-Backup-Encryption", "AES-256-GCM-GHBK1")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(enc)
	}
}

// AdminBackupReplicateHandler handles POST /admin/backups/replicate to push the latest
// verified SQLite backup (AES-256-GCM encrypted) to configured S3/R2/B2/OCI object storage.
func AdminBackupReplicateHandler(deps BackupDeps) http.HandlerFunc {
	key := backup.DeriveBackupKey(deps.BackupSecret)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !deps.S3.Configured() {
			WriteJSONError(w, http.StatusServiceUnavailable, "off-site S3 storage not configured (set GEOHOST_S3_ENDPOINT/BUCKET/ACCESS_KEY/SECRET_KEY)")
			return
		}
		list, err := backup.ListBackups(deps.BackupDir)
		if err != nil || len(list) == 0 {
			WriteJSONError(w, http.StatusNotFound, "no verified backups found")
			return
		}
		latest := list[0]
		raw, err := os.ReadFile(filepath.Join(deps.BackupDir, latest.Name))
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed reading backup")
			return
		}
		enc, err := backup.EncryptBytes(raw, key)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed encrypting backup")
			return
		}
		objKey := "geohost/" + latest.Name + ".enc"
		if err := backup.UploadS3(r.Context(), deps.S3, objKey, enc, time.Now().UTC()); err != nil {
			WriteJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"status":          "replicated",
			"object_key":      objKey,
			"encrypted_bytes": len(enc),
			"source_backup":   latest.Name,
		})
	}
}

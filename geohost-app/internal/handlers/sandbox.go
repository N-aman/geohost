package handlers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/scanner"
)

const sandboxTTL = 2 * time.Hour

type sandboxClaimPayload struct {
	ProjectID int64  `json:"pid"`
	Subdomain string `json:"sub"`
	ExpiresAt int64  `json:"exp"`
}

// SandboxCreateHandler handles POST /api/v1/sandbox — Zero-Signup 10s Live Sandbox.
// Accepts a single HTML payload (max 256 KB), scans it with the SafetyScanner,
// writes it under approved/<id>/, and marks it is_sandbox=1 with a 2h expiry.
func SandboxCreateHandler(database *db.DB, box *gecrypto.SecretBox, dataDir, baseDomain, publicURL string, sc *scanner.SafetyScanner) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			HTML string `json:"html"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON (max 256 KB)")
			return
		}
		html := strings.TrimSpace(req.HTML)
		if html == "" {
			WriteJSONError(w, http.StatusBadRequest, "html content required")
			return
		}

		randBytes := make([]byte, 4)
		if _, err := rand.Read(randBytes); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not generate sandbox id")
			return
		}
		sub := "sb-" + hex.EncodeToString(randBytes)

		pid, err := database.CreatePendingProject(sub, nil, 100, "")
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not create sandbox project")
			return
		}
		outDir := filepath.Join(dataDir, "approved", fmt.Sprintf("%d", pid))
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			_ = database.DeleteProjectForce(pid)
			WriteJSONError(w, http.StatusInternalServerError, "could not allocate sandbox storage")
			return
		}
		if err := os.WriteFile(filepath.Join(outDir, "index.html"), []byte(html), 0o644); err != nil {
			_ = os.RemoveAll(outDir)
			_ = database.DeleteProjectForce(pid)
			WriteJSONError(w, http.StatusInternalServerError, "could not write sandbox file")
			return
		}

		if sc != nil {
			rep, sErr := sc.ScanDirectory(outDir)
			if sErr != nil || rep.Decision == "AUTO_REJECT" || rep.Score < 70 {
				_ = os.RemoveAll(outDir)
				_ = database.DeleteProjectForce(pid)
				WriteJSONError(w, http.StatusUnprocessableEntity, "sandbox failed safety audit")
				return
			}
		}

		exp := time.Now().UTC().Add(sandboxTTL)
		_, _ = database.Conn().Exec(
			`UPDATE projects SET status='approved', project_type='static', source_type='sandbox', storage_path=?, file_size_bytes=?, is_sandbox=1, sandbox_expires_at=?, is_public=0 WHERE id=?`,
			fmt.Sprintf("%d", pid), len(html), exp, pid,
		)
		var claimTok string
		if box != nil {
			rawClaim, _ := json.Marshal(sandboxClaimPayload{ProjectID: pid, Subdomain: sub, ExpiresAt: exp.Unix()})
			claimTok, _ = box.Encrypt(string(rawClaim))
		}
		database.RecordAuditLog(&pid, "sandbox.created", nil, "ttl=2h")
		WriteJSON(w, http.StatusCreated, map[string]any{
			"project_id":  pid,
			"subdomain":   sub,
			"url":         "https://" + sub + "." + baseDomain,
			"claim_token": claimTok,
			"expires_at":  exp.Format(time.RFC3339),
			"claim_hint":  publicURL + "/login",
		})
	}
}

// SandboxClaimHandler handles POST /api/v1/sandbox/claim (authenticated).
// Transfers ownership of an unexpired anonymous sandbox to the signed-in user.
func SandboxClaimHandler(database *db.DB, box *gecrypto.SecretBox) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		if uid <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		var req struct {
			ClaimToken string `json:"claim_token"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil || strings.TrimSpace(req.ClaimToken) == "" {
			WriteJSONError(w, http.StatusBadRequest, "claim_token required")
			return
		}
		if box == nil {
			WriteJSONError(w, http.StatusServiceUnavailable, "claim verification unavailable")
			return
		}
		plain, err := box.Decrypt(strings.TrimSpace(req.ClaimToken))
		if err != nil {
			WriteJSONError(w, http.StatusUnauthorized, "invalid claim token")
			return
		}
		var p sandboxClaimPayload
		if err := json.Unmarshal([]byte(plain), &p); err != nil || p.ProjectID <= 0 {
			WriteJSONError(w, http.StatusUnauthorized, "invalid claim payload")
			return
		}
		if time.Now().UTC().Unix() > p.ExpiresAt {
			WriteJSONError(w, http.StatusGone, "sandbox claim token expired")
			return
		}
		res, err := database.Conn().Exec(
			`UPDATE projects SET owner_id = ?, is_sandbox = 0, sandbox_expires_at = NULL WHERE id = ? AND is_sandbox = 1`,
			uid, p.ProjectID,
		)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not claim sandbox")
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			WriteJSONError(w, http.StatusConflict, "sandbox already claimed or removed")
			return
		}
		database.RecordAuditLog(&p.ProjectID, "sandbox.claimed", &uid, p.Subdomain)
		WriteJSON(w, http.StatusOK, map[string]any{"claimed": true, "project_id": p.ProjectID, "subdomain": p.Subdomain})
	}
}

// ReapExpiredSandboxes removes anonymous sandboxes whose 2h TTL has elapsed.
func ReapExpiredSandboxes(database *db.DB, dataDir string) int {
	if database == nil {
		return 0
	}
	rows, err := database.Conn().Query(
		`SELECT id, subdomain FROM projects WHERE is_sandbox = 1 AND sandbox_expires_at IS NOT NULL AND sandbox_expires_at < CURRENT_TIMESTAMP`,
	)
	if err != nil {
		return 0
	}
	type item struct {
		id  int64
		sub string
	}
	var expired []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.sub) == nil {
			expired = append(expired, it)
		}
	}
	_ = rows.Close()
	for _, it := range expired {
		_ = os.RemoveAll(filepath.Join(dataDir, "approved", fmt.Sprintf("%d", it.id)))
		_ = database.DeleteProjectForce(it.id)
		slog.Info("sandbox reaped", "project_id", it.id, "subdomain", it.sub)
	}
	return len(expired)
}

// StartSandboxReaper runs ReapExpiredSandboxes every 10 minutes until ctx is canceled.
func StartSandboxReaper(ctx context.Context, database *db.DB, dataDir string) {
	go func() {
		tk := time.NewTicker(10 * time.Minute)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				ReapExpiredSandboxes(database, dataDir)
			}
		}
	}()
}

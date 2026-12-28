package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/redact"
)

// CreateBugShareHandler mints an encrypted, redacted, expiring Time-Travel bug-share link.
func CreateBugShareHandler(deps APIv1Deps, uid int64, p *db.ProjectDetail) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			TTLHours int    `json:"ttl_hours"`
			Summary  string `json:"summary"`
			Payload  any    `json:"payload"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if req.TTLHours <= 0 || req.TTLHours > 168 {
			req.TTLHours = 24
		}
		rawPayload, _ := json.Marshal(map[string]any{
			"subdomain":  p.Subdomain,
			"summary":    req.Summary,
			"payload":    req.Payload,
			"created_at": time.Now().UTC().Format(time.RFC3339),
		})
		// Scrub any accidental secrets before encrypting & storing.
		scrubber := redact.New(nil)
		clean := scrubber.Scrub(string(rawPayload))
		enc, err := deps.Box.Encrypt(clean)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not encrypt share payload")
			return
		}
		tokBytes := make([]byte, 18)
		if _, err := rand.Read(tokBytes); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "token generation failed")
			return
		}
		token := "ghs_" + hex.EncodeToString(tokBytes)
		h := sha256.Sum256([]byte(token))
		exp := time.Now().UTC().Add(time.Duration(req.TTLHours) * time.Hour)
		if _, err := deps.DB.Conn().Exec(
			`INSERT INTO bug_share_links (project_id, token_hash, payload_enc, created_by, expires_at) VALUES (?, ?, ?, ?, ?)`,
			p.ID, hex.EncodeToString(h[:]), enc, uid, exp,
		); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not save share link")
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "bug_share.created", &uid, "ttl_h="+time.Now().UTC().Format(time.RFC3339))
		WriteJSON(w, http.StatusCreated, map[string]any{
			"token":      token,
			"url":        deps.Cfg.PublicURL + "/api/v1/bug-share/" + token,
			"expires_at": exp.Format(time.RFC3339),
		})
	}
}

// PublicBugShareHandler serves GET /api/v1/bug-share/{token} returning the redacted snapshot.
func PublicBugShareHandler(database *db.DB, box *gecrypto.SecretBox) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		tok := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/v1/bug-share/"))
		if !strings.HasPrefix(tok, "ghs_") || len(tok) < 16 {
			WriteJSONError(w, http.StatusNotFound, "invalid share token")
			return
		}
		h := sha256.Sum256([]byte(tok))
		hashHex := hex.EncodeToString(h[:])
		var id int64
		var enc string
		var exp time.Time
		var views int
		err := database.Conn().QueryRow(
			`SELECT id, payload_enc, expires_at, view_count FROM bug_share_links WHERE token_hash = ?`, hashHex,
		).Scan(&id, &enc, &exp, &views)
		if err != nil {
			WriteJSONError(w, http.StatusNotFound, "share link not found")
			return
		}
		if time.Now().UTC().After(exp) {
			WriteJSONError(w, http.StatusGone, "share link expired")
			return
		}
		plain, err := box.Decrypt(enc)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not decrypt share payload")
			return
		}
		_, _ = database.Conn().Exec(`UPDATE bug_share_links SET view_count = view_count + 1 WHERE id = ?`, id)
		var decoded any
		if json.Unmarshal([]byte(plain), &decoded) != nil {
			decoded = plain
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"redacted":   true,
			"expires_at": exp.Format(time.RFC3339),
			"views":      views + 1,
			"snapshot":   decoded,
		})
	}
}

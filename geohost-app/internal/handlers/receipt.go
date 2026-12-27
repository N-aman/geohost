package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
)

// PublicReceiptHandler serves GET /api/v1/receipt/{subdomain} returning the
// project's Ed25519-signed SLSA-lite build receipt along with a live self-check.
func PublicReceiptHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		sub := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/v1/receipt/")), ".json"))
		if !db.ValidSubdomain(sub) {
			WriteJSONError(w, http.StatusNotFound, "invalid subdomain")
			return
		}
		p, err := database.GetProjectBySubdomain(sub)
		if err != nil || p == nil {
			WriteJSONError(w, http.StatusNotFound, "project not found")
			return
		}
		raw, err := database.GetProjectReceipt(p.ID)
		if err != nil || raw == "" {
			WriteJSONError(w, http.StatusNotFound, "no signed build receipt recorded yet (redeploy to mint one)")
			return
		}
		var receipt gecrypto.BuildReceipt
		if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "corrupt receipt record")
			return
		}
		verified, _ := gecrypto.VerifyBuildReceipt(receipt)
		w.Header().Set("Cache-Control", "public, max-age=60")
		WriteJSON(w, http.StatusOK, map[string]any{
			"verified": verified,
			"receipt":  receipt,
		})
	}
}

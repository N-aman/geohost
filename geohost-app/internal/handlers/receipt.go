package handlers

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/deploy"
)

// PublicReceiptHandler serves GET /api/v1/receipt/{subdomain} returning the
// project's Ed25519-signed SLSA-lite build receipt + SLSA v1.2 in-toto provenance.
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
		resp := map[string]any{
			"verified": verified,
			"receipt":  receipt,
		}
		if rawProv, _ := database.GetProjectSLSAProvenance(p.ID); rawProv != "" {
			var stmt deploy.InTotoStatement
			if json.Unmarshal([]byte(rawProv), &stmt) == nil {
				slsaVerified := false
				if pubBytes, err := base64.StdEncoding.DecodeString(receipt.SignerPublicKey); err == nil && len(pubBytes) == ed25519.PublicKeySize {
					slsaVerified = deploy.VerifySLSAProvenance(stmt, ed25519.PublicKey(pubBytes))
				}
				resp["slsa_provenance"] = stmt
				resp["slsa_verified"] = slsaVerified
			}
		}
		w.Header().Set("Cache-Control", "public, max-age=60")
		WriteJSON(w, http.StatusOK, resp)
	}
}

package handlers

import (
	"encoding/json"
	"io"
	"net/http"

	"geohost/internal/edgeproxy"
	"geohost/internal/importer"
	"geohost/internal/scanner"
)

// ImportConfigHandler translates vercel.json, netlify.toml, or railway.toml into geohost.toml.
func ImportConfigHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Filename string `json:"filename"`
			Content  string `json:"content"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		res, err := importer.ImportAuto(req.Filename, req.Content)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

// VibeAuditHandler scans submitted source files for classic AI-builder security footguns.
func VibeAuditHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Files map[string]string `json:"files"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		findings := scanner.AuditVibeCode(req.Files)
		WriteJSON(w, http.StatusOK, map[string]any{
			"count":    len(findings),
			"findings": findings,
		})
	}
}

// CostReceiptHandler returns an illustrative monthly cost comparison vs typical PaaS rates.
func CostReceiptHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Requests    int64 `json:"requests"`
			EgressBytes int64 `json:"egress_bytes"`
			HardCapOn   bool  `json:"hard_cap_on"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		WriteJSON(w, http.StatusOK, edgeproxy.EstimateMonthlyCost(req.Requests, req.EgressBytes, req.HardCapOn))
	}
}

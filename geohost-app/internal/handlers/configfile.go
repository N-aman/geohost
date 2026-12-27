package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"geohost/internal/db"
	"geohost/internal/deploy"
)

// handleProjectConfig manages GET/PUT /api/v1/projects/{id}/config for geohost.toml
// config-as-code with instant hot-reload into the in-memory edge RoutingStore.
func handleProjectConfig(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail) {
	switch r.Method {
	case http.MethodGet:
		raw := deps.DB.GetProjectConfigTOML(p.ID)
		var parsed *deploy.GeoHostConfig
		if raw != "" {
			parsed, _ = deploy.ParseGeoHostTOML(raw)
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"project_id": p.ID,
			"raw":        raw,
			"parsed":     parsed,
		})

	case http.MethodPut, http.MethodPost:
		var raw string
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		body, err := io.ReadAll(io.LimitReader(r.Body, deploy.MaxConfigBytes+4096))
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, "failed reading request body")
			return
		}
		if strings.Contains(ct, "application/json") {
			var req struct {
				Raw string `json:"raw"`
			}
			if err := json.Unmarshal(body, &req); err != nil {
				WriteJSONError(w, http.StatusBadRequest, "invalid JSON payload")
				return
			}
			raw = req.Raw
		} else {
			raw = string(body)
		}

		if strings.TrimSpace(raw) == "" {
			if err := deps.DB.SetProjectConfigTOML(p.ID, ""); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed clearing config")
				return
			}
			if deps.EdgeRouting != nil {
				deps.EdgeRouting.Set(p.ID, nil)
			}
			deps.DB.RecordAuditLog(&p.ID, "config.cleared", &uid, "geohost.toml cleared")
			WriteJSON(w, http.StatusOK, map[string]any{"status": "cleared", "raw": "", "parsed": nil})
			return
		}

		parsed, err := deploy.ParseGeoHostTOML(raw)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid geohost.toml: "+err.Error())
			return
		}
		if err := deps.DB.SetProjectConfigTOML(p.ID, raw); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed saving config")
			return
		}
		if deps.EdgeRouting != nil {
			deps.EdgeRouting.Set(p.ID, parsed)
		}
		deps.DB.RecordAuditLog(&p.ID, "config.updated", &uid, "geohost.toml validated and hot-reloaded")
		WriteJSON(w, http.StatusOK, map[string]any{
			"status": "applied",
			"raw":    raw,
			"parsed": parsed,
		})

	default:
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

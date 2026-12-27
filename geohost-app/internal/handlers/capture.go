package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"geohost/internal/db"
	"geohost/internal/edgeproxy"
)

func handleProjectCaptures(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, sub string) {
	if deps.EdgeCapture == nil {
		WriteJSONError(w, http.StatusServiceUnavailable, "request capture store unavailable")
		return
	}
	sub = strings.Trim(sub, "/")

	// POST /api/v1/projects/{id}/captures/toggle
	if sub == "toggle" {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if err := deps.DB.SetProjectCaptureEnabled(p.ID, req.Enabled); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed persisting capture setting")
			return
		}
		deps.EdgeCapture.SetEnabled(p.ID, req.Enabled)
		action := "capture.disabled"
		if req.Enabled {
			action = "capture.enabled"
		}
		deps.DB.RecordAuditLog(&p.ID, action, &uid, "")
		WriteJSON(w, http.StatusOK, map[string]any{"enabled": req.Enabled})
		return
	}

	// POST /api/v1/projects/{id}/captures/{capId}/replay
	if strings.HasSuffix(sub, "/replay") {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		idPart := strings.TrimSuffix(sub, "/replay")
		capID, err := strconv.ParseInt(idPart, 10, 64)
		if err != nil || capID <= 0 {
			WriteJSONError(w, http.StatusBadRequest, "invalid capture id")
			return
		}
		orig, ok := deps.EdgeCapture.Get(p.ID, capID)
		if !ok {
			WriteJSONError(w, http.StatusNotFound, "captured request not found (ring buffer holds newest 60)")
			return
		}
		var ov edgeproxy.ReplayOverride
		if r.Body != nil {
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&ov)
		}
		canaryPort := 0
		if sysCfg, _ := deps.DB.GetSystemsConfig(p.ID); sysCfg != nil {
			canaryPort = sysCfg.CanaryPort
		}
		var tunnelFn func(rw http.ResponseWriter, req *http.Request) bool
		if deps.Tunnels != nil {
			tunnelFn = func(rw http.ResponseWriter, req *http.Request) bool {
				return deps.Tunnels.Forward(p.Subdomain, rw, req, 20*time.Second)
			}
		}
		res, err := edgeproxy.ReplayCapture(r.Context(), orig, ov, p.RuntimePort, canaryPort, tunnelFn)
		if err != nil {
			WriteJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "capture.replayed", &uid, "target="+res.Target+" status="+strconv.Itoa(res.ReplayStatus))
		WriteJSON(w, http.StatusOK, res)
		return
	}

	// GET / DELETE /api/v1/projects/{id}/captures
	switch r.Method {
	case http.MethodGet:
		tunnelOnline := false
		if deps.Tunnels != nil {
			_, tunnelOnline = deps.Tunnels.Get(p.Subdomain)
		}
		canaryActive := false
		if sysCfg, _ := deps.DB.GetSystemsConfig(p.ID); sysCfg != nil && sysCfg.CanaryPort > 0 && sysCfg.CanaryWeight > 0 {
			canaryActive = true
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"enabled":       deps.EdgeCapture.IsEnabled(p.ID),
			"tunnel_online": tunnelOnline,
			"canary_active": canaryActive,
			"captures":      deps.EdgeCapture.List(p.ID),
		})
	case http.MethodDelete:
		deps.EdgeCapture.Clear(p.ID)
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

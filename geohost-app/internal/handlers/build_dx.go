package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"geohost/internal/db"
)

// BuildCanceler tracks active deployment contexts so users can cancel in-flight builds.
type BuildCanceler struct {
	mu      sync.Mutex
	cancels map[int64]context.CancelFunc
}

func NewBuildCanceler() *BuildCanceler {
	return &BuildCanceler{cancels: make(map[int64]context.CancelFunc)}
}

func (bc *BuildCanceler) Register(deployID int64, cancel context.CancelFunc) {
	if bc == nil || cancel == nil {
		return
	}
	bc.mu.Lock()
	bc.cancels[deployID] = cancel
	bc.mu.Unlock()
}

func (bc *BuildCanceler) Unregister(deployID int64) {
	if bc == nil {
		return
	}
	bc.mu.Lock()
	delete(bc.cancels, deployID)
	bc.mu.Unlock()
}

func (bc *BuildCanceler) Cancel(deployID int64) bool {
	if bc == nil {
		return false
	}
	bc.mu.Lock()
	fn, ok := bc.cancels[deployID]
	if ok {
		delete(bc.cancels, deployID)
	}
	bc.mu.Unlock()
	if ok {
		fn()
	}
	return ok
}

// ProjectCDSettingsHandler handles GET/PUT /api/v1/projects/{id}/cd-settings.
func ProjectCDSettingsHandler(deps APIv1Deps, uid int64, p *db.ProjectDetail) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s, err := deps.DB.GetProjectCDSettings(p.ID)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "could not load CD settings")
				return
			}
			WriteJSON(w, http.StatusOK, s)
		case http.MethodPut, http.MethodPatch, http.MethodPost:
			var req struct {
				AlertWebhookURL  *string `json:"alert_webhook_url"`
				PreDeployCommand *string `json:"pre_deploy_command"`
				WaitForCI        *bool   `json:"wait_for_ci"`
				RuntimeVersion   *string `json:"runtime_version"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
				return
			}
			var encHook *string
			if req.AlertWebhookURL != nil {
				raw := strings.TrimSpace(*req.AlertWebhookURL)
				if raw == "" {
					empty := ""
					encHook = &empty
				} else if !strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://") {
					WriteJSONError(w, http.StatusBadRequest, "alert_webhook_url must start with https:// or http://")
					return
				} else {
					enc, err := deps.Box.Encrypt(raw)
					if err != nil {
						WriteJSONError(w, http.StatusInternalServerError, "could not encrypt webhook url")
						return
					}
					encHook = &enc
				}
			}
			if err := deps.DB.UpdateProjectCDSettings(p.ID, encHook, req.PreDeployCommand, req.WaitForCI, req.RuntimeVersion); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "could not save CD settings")
				return
			}
			deps.DB.RecordAuditLog(&p.ID, "project.cd_settings_updated", &uid, "")
			s, _ := deps.DB.GetProjectCDSettings(p.ID)
			WriteJSON(w, http.StatusOK, s)
		default:
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

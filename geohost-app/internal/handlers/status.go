package handlers

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"geohost/internal/db"
)

// StatusHandler serves GET /status/{id}.
// SECURITY: Unauthenticated callers receive only minimal public status fields
// (no owner_id, scan_report, or internal rejection_reason leak). Authenticated
// owners and admins receive the full summary.
func StatusHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		idStr := strings.TrimPrefix(r.URL.Path, "/status/")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil || id <= 0 {
			WriteJSONError(w, http.StatusBadRequest, "invalid project id")
			return
		}

		project, err := database.GetProjectByID(id)
		if err != nil {
			slog.Error("status lookup failed", "project_id", id, "err", err)
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if project == nil {
			WriteJSONError(w, http.StatusNotFound, "project not found")
			return
		}

		if uid, _, _, ok := AuthenticateRequest(database, r); ok {
			if allowed, err := database.IsProjectOwnerOrAdmin(id, uid); err == nil && allowed {
				WriteJSON(w, http.StatusOK, project)
				return
			}
		}

		// Redacted public view
		WriteJSON(w, http.StatusOK, map[string]any{
			"id":         project.ID,
			"subdomain":  project.Subdomain,
			"status":     project.Status,
			"created_at": project.CreatedAt,
		})
	}
}

package handlers

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"geohost/internal/db"
)

func envKeyExists(database *db.DB, projectID int64, key string) bool {
	vars, err := database.ListEnvVarMeta(projectID)
	if err != nil {
		return false
	}
	for _, v := range vars {
		if v.Key == key {
			return true
		}
	}
	return false
}

// ClientErrorHandler ingests sanitized frontend ErrorBoundary / unhandledrejection
// reports as structured JSON logs correlated with X-Request-Id.
func ClientErrorHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Message   string `json:"message"`
			Stack     string `json:"stack"`
			Component string `json:"component"`
			Path      string `json:"path"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		msg := strings.TrimSpace(req.Message)
		if msg == "" {
			WriteJSONError(w, http.StatusBadRequest, "message required")
			return
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		path := strings.TrimSpace(req.Path)
		if len(path) > 200 {
			path = path[:200]
		}
		slog.Error("frontend_error",
			slog.String("request_id", r.Header.Get("X-Request-Id")),
			slog.String("path", path),
			slog.String("message", msg),
			slog.String("ua", truncateStr(r.UserAgent(), 120)),
		)
		WriteJSON(w, http.StatusAccepted, map[string]any{"ok": true})
	}
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

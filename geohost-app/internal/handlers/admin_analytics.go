package handlers

import (
	"log/slog"
	"net/http"

	"geohost/internal/db"
)

// AdminAnalyticsHandler serves GET /admin/analytics?range=7d|30d|90d with
// platform-wide traffic, user growth, deployment health, top projects, and security stats.
func AdminAnalyticsHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		days := 30
		switch r.URL.Query().Get("range") {
		case "1d", "24h":
			days = 1
		case "7d":
			days = 7
		case "30d":
			days = 30
		case "90d":
			days = 90
		}
		humansOnly := r.URL.Query().Get("humans_only") == "1" || r.URL.Query().Get("humans_only") == "true"
		res, err := database.GetPlatformAnalytics(days, humansOnly)
		if err != nil {
			slog.Error("admin analytics query failed", "err", err)
			WriteJSONError(w, http.StatusInternalServerError, "failed computing platform analytics")
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

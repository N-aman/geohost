package handlers

import (
	"net/http"
	"time"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

// PublicPlatformStatusHandler serves GET /api/v1/status with sanitized operational
// health signals (zero secrets, IPs, or tenant data).
func PublicPlatformStatusHandler(database *db.DB, rt *runtime.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dbState := "operational"
		overall := "operational"
		if database == nil || database.Conn().Ping() != nil {
			dbState = "degraded"
			overall = "degraded"
		}
		runtimeState := "operational"
		if rt != nil && !rt.Capabilities().DockerAvailable {
			runtimeState = "degraded"
			overall = "degraded"
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"status":         overall,
			"version":        "4.0.0",
			"uptime_seconds": int64(time.Since(serverStartTime).Seconds()),
			"checked_at":     time.Now().UTC().Format(time.RFC3339),
			"components": map[string]string{
				"Control Plane API":   "operational",
				"Database (SQLite)":   dbState,
				"Container Sandbox":   runtimeState,
				"Edge Proxy & Routing": "operational",
				"Automated Backups":   "operational",
			},
		})
	}
}

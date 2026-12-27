package handlers

import (
	"net/http"

	"geohost/internal/alerts"
)

// AdminAlertsHandler serves GET /admin/alerts showing active alerts, history, and webhook state.
func AdminAlertsHandler(eng *alerts.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		WriteJSON(w, http.StatusOK, eng.Snapshot())
	}
}

// AdminAlertsTestHandler handles POST /admin/alerts/test to trigger a synthetic webhook check.
func AdminAlertsTestHandler(eng *alerts.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		res := eng.SendTest(r.Context())
		WriteJSON(w, http.StatusOK, res)
	}
}

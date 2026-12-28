package handlers

import (
	"encoding/json"
	"encoding/xml"
	"net/http"
	"strconv"
	"time"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

// PublicPlatformStatusHandler serves GET /api/v1/status with sanitized operational
// health signals, 30/90-day uptime bars, and incident history (zero secrets or tenant data).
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
		var daily []db.DailyUptime
		var incidents []db.StatusIncident
		if database != nil {
			days := 90
			if raw := r.URL.Query().Get("days"); raw != "" {
				if n, err := strconv.Atoi(raw); err == nil && (n == 30 || n == 90) {
					days = n
				}
			}
			daily, _ = database.GetDailyUptime(days)
			incidents, _ = database.ListStatusIncidents(20)
		}
		if daily == nil {
			daily = []db.DailyUptime{}
		}
		if incidents == nil {
			incidents = []db.StatusIncident{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"status":         overall,
			"version":        "4.0.0",
			"uptime_seconds": int64(time.Since(serverStartTime).Seconds()),
			"checked_at":     time.Now().UTC().Format(time.RFC3339),
			"components": map[string]string{
				"Control Plane API":    "operational",
				"Database (SQLite)":    dbState,
				"Container Sandbox":    runtimeState,
				"Edge Proxy & Routing": "operational",
				"Automated Backups":    "operational",
			},
			"daily_uptime": daily,
			"incidents":    incidents,
		})
	}
}

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	Items       []rssItem `xml:"item"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`
	GUID        string `xml:"guid"`
}

// PublicStatusRSSHandler serves GET /api/v1/status.xml for incident feed subscribers.
func PublicStatusRSSHandler(database *db.DB, baseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		incidents, _ := database.ListStatusIncidents(30)
		items := make([]rssItem, 0, len(incidents))
		for _, inc := range incidents {
			items = append(items, rssItem{
				Title:       "[" + inc.Status + "] " + inc.Title,
				Description: inc.Body,
				PubDate:     inc.StartedAt.UTC().Format(time.RFC1123Z),
				GUID:        "geohost-incident-" + strconv.FormatInt(inc.ID, 10),
			})
		}
		feed := rssFeed{
			Version: "2.0",
			Channel: rssChannel{
				Title:       "GeoHost Status & Incidents",
				Link:        baseURL + "/platform-status",
				Description: "Operational incidents and maintenance updates for GeoHost.",
				Items:       items,
			},
		}
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=60")
		_, _ = w.Write([]byte(xml.Header))
		_ = xml.NewEncoder(w).Encode(feed)
	}
}

// AdminIncidentsHandler handles GET/POST/PATCH /admin/incidents.
func AdminIncidentsHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			list, err := database.ListStatusIncidents(50)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "could not list incidents")
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{"incidents": list})
		case http.MethodPost:
			var req struct {
				Title    string `json:"title"`
				Body     string `json:"body"`
				Severity string `json:"severity"`
				Status   string `json:"status"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
				return
			}
			id, err := database.CreateStatusIncident(req.Title, req.Body, req.Severity, req.Status)
			if err != nil {
				WriteJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			WriteJSON(w, http.StatusCreated, map[string]any{"id": id})
		case http.MethodPatch:
			var req struct {
				ID     int64  `json:"id"`
				Status string `json:"status"`
				Body   string `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID <= 0 {
				WriteJSONError(w, http.StatusBadRequest, "valid id required")
				return
			}
			if err := database.UpdateStatusIncident(req.ID, req.Status, req.Body); err != nil {
				WriteJSONError(w, http.StatusNotFound, "incident not found")
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{"updated": req.ID})
		default:
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// AdminOpsEventsHandler serves GET /admin/ops-events (persisted flight-recorder/drift events).
func AdminOpsEventsHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		category := r.URL.Query().Get("category")
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		list, err := database.ListOpsEvents(category, limit)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not list ops events")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"events": list})
	}
}

// AdminAlertHistoryHandler serves GET /admin/alerts/history (persisted across restarts).
func AdminAlertHistoryHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		list, err := database.ListAlertHistory(limit)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "could not list alert history")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"history": list})
	}
}

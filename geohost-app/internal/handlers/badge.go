package handlers

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

// RenderTrustBadgeSVG builds a self-contained shields.io-style SVG badge
// displaying live hosting status, synthetic probe latency, and security score.
func RenderTrustBadgeSVG(label, value, colorHex string) string {
	safeLabel := html.EscapeString(label)
	safeValue := html.EscapeString(value)
	labelW := len(label)*7 + 16
	if labelW < 62 {
		labelW = 62
	}
	valW := len(value)*7 + 18
	if valW < 54 {
		valW = 54
	}
	totalW := labelW + valW
	labelX := labelW / 2
	valX := labelW + valW/2

	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img" aria-label="%s: %s">
  <linearGradient id="s" x2="0" y2="100%%"><stop offset="0" stop-color="#bbb" stop-opacity=".1"/><stop offset="1" stop-opacity=".1"/></linearGradient>
  <clipPath id="r"><rect width="%d" height="20" rx="3" fill="#fff"/></clipPath>
  <g clip-path="url(#r)">
    <rect width="%d" height="20" fill="#181918"/>
    <rect x="%d" width="%d" height="20" fill="%s"/>
    <rect width="%d" height="20" fill="url(#s)"/>
  </g>
  <g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" text-rendering="geometricPrecision" font-size="11">
    <text x="%d" y="14">%s</text>
    <text x="%d" y="14" font-weight="bold">%s</text>
  </g>
</svg>`, totalW, safeLabel, safeValue, totalW, labelW, labelW, valW, colorHex, totalW, labelX, safeLabel, valX, safeValue)
}

// PublicBadgeHandler serves GET /api/v1/badge/{subdomain}.svg backed directly
// by GeoHost's live approval state, synthetic probe telemetry, and audit score.
func PublicBadgeHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		raw := strings.TrimPrefix(r.URL.Path, "/api/v1/badge/")
		sub := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), ".svg"))
		if !db.ValidSubdomain(sub) {
			w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(RenderTrustBadgeSVG("GeoHost", "NOT FOUND", "#6b7280")))
			return
		}

		p, err := database.GetProjectBySubdomain(sub)
		if err != nil || p == nil {
			w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(RenderTrustBadgeSVG("GeoHost", "UNKNOWN", "#6b7280")))
			return
		}

		scanScore := 0
		if summary, err := database.GetProjectByID(p.ID); err == nil && summary != nil {
			scanScore = summary.ScanScore
		}

		value := strings.ToUpper(p.Status)
		color := "#f59e0b"
		switch p.Status {
		case "approved":
			value = fmt.Sprintf("LIVE · %d/100", scanScore)
			color = "#16a34a"
			if rawProbe, _ := database.GetProjectProbe(p.ID); rawProbe != "" {
				var rep runtime.SyntheticProbeReport
				if json.Unmarshal([]byte(rawProbe), &rep) == nil && len(rep.Routes) > 0 {
					if rep.OK {
						value = fmt.Sprintf("LIVE · %dms · %d/100", rep.Routes[0].LatencyMS, scanScore)
					} else {
						value = fmt.Sprintf("DEGRADED · %d/100", scanScore)
						color = "#d97706"
					}
				}
			}
		case "suspended", "rejected":
			value = "OFFLINE"
			color = "#dc2626"
		case "pending":
			value = "REVIEW"
			color = "#f59e0b"
		}

		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=60")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(RenderTrustBadgeSVG("GeoHost", value, color)))
	}
}

package handlers

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"geohost/internal/db"
	"geohost/internal/edgeproxy"
)

const beaconScriptJS = `(function(){
  try {
    var s = document.currentScript || document.querySelector('script[data-project]');
    if (!s) return;
    var proj = s.getAttribute('data-project');
    if (!proj) return;
    var start = Date.now(), maxScroll = 0, sent = false;
    function calcScroll(){
      var h = document.documentElement, b = document.body;
      var sh = Math.max(h.scrollHeight, b ? b.scrollHeight : 0) - window.innerHeight;
      var pct = sh > 0 ? Math.min(100, Math.round((window.scrollY / sh) * 100)) : 100;
      if (pct > maxScroll) maxScroll = pct;
    }
    window.addEventListener('scroll', calcScroll, { passive: true });
    calcScroll();
    function viewport(){
      var w = window.innerWidth || 1280;
      if (w < 640) return 'mobile';
      if (w < 1024) return 'tablet';
      if (w < 1440) return 'desktop';
      return 'wide';
    }
    function flush(){
      if (sent) return; sent = true;
      var dur = Math.min(3600, Math.max(1, Math.round((Date.now() - start) / 1000)));
      var payload = JSON.stringify({
        project: proj,
        path: location.pathname || '/',
        duration_sec: dur,
        scroll_pct: maxScroll,
        viewport: viewport(),
        locale: (navigator.language || 'Unknown').slice(0, 16)
      });
      var url = 'https://geohost.site/api/v1/beacon';
      if (navigator.sendBeacon) {
        navigator.sendBeacon(url, new Blob([payload], { type: 'application/json' }));
      } else {
        fetch(url, { method: 'POST', body: payload, headers: { 'Content-Type': 'application/json' }, keepalive: true }).catch(function(){});
      }
    }
    document.addEventListener('visibilitychange', function(){ if (document.visibilityState === 'hidden') flush(); });
    window.addEventListener('pagehide', flush);
  } catch (e) {}
})();`

// BeaconScriptHandler serves the lightweight, cookieless ~1.2 KB behavioral script.
func BeaconScriptHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(beaconScriptJS))
	}
}

// BeaconIngestHandler records cookieless engagement telemetry (dwell time, scroll depth,
// viewport class, JS-verified human signal) via POST /api/v1/beacon.
func BeaconIngestHandler(database *db.DB, secret string) http.HandlerFunc {
	key := []byte(secret)
	if len(key) == 0 {
		key = []byte("geohost-default-analytics-salt-2026")
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Project     string `json:"project"`
			Path        string `json:"path"`
			DurationSec int    `json:"duration_sec"`
			ScrollPct   int    `json:"scroll_pct"`
			Viewport    string `json:"viewport"`
			Locale      string `json:"locale"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		sub := strings.ToLower(strings.TrimSpace(req.Project))
		if !db.ValidSubdomain(sub) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		p, err := database.GetProjectBySubdomain(sub)
		if err != nil || p == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if req.DurationSec < 0 {
			req.DurationSec = 0
		}
		if req.DurationSec > 3600 {
			req.DurationSec = 3600
		}
		if req.ScrollPct < 0 {
			req.ScrollPct = 0
		}
		if req.ScrollPct > 100 {
			req.ScrollPct = 100
		}
		path := strings.TrimSpace(req.Path)
		if path == "" {
			path = "/"
		}
		if len(path) > 100 {
			path = path[:100]
		}
		vp := strings.ToLower(strings.TrimSpace(req.Viewport))
		switch vp {
		case "mobile", "tablet", "desktop", "wide":
		default:
			vp = "desktop"
		}
		loc := strings.TrimSpace(req.Locale)
		if loc == "" || len(loc) > 16 {
			loc = "Unknown"
		}
		ip := r.Header.Get("CF-Connecting-IP")
		if ip == "" {
			ip = r.RemoteAddr
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(fmt.Sprintf("%s:%s:%s:%d", ip, r.UserAgent(), time.Now().UTC().Format("2006-01-02"), p.ID)))
		vh := hex.EncodeToString(mac.Sum(nil))[:16]

		_ = database.RecordEngagementEvent(db.EngagementEvent{
			ProjectID:   p.ID,
			VisitorHash: vh,
			Path:        path,
			DurationSec: req.DurationSec,
			ScrollPct:   req.ScrollPct,
			Viewport:    vp,
			Locale:      loc,
			JSVerified:  true,
		})
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleProjectAutoBeacon lets project owners enable/disable automatic injection
// of GeoHost's cookieless behavioral beacon in a single click (dynamic apps via
// Edge Proxy HTML rewrite; static sites via safe idempotent index.html patch).
func handleProjectAutoBeacon(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail) {
	if r.Method == http.MethodGet {
		WriteJSON(w, http.StatusOK, map[string]any{
			"enabled":      deps.DB.GetProjectAutoBeacon(p.ID),
			"project_type": p.ProjectType,
		})
		return
	}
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
	if err := deps.DB.SetProjectAutoBeacon(p.ID, req.Enabled); err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "failed saving auto-beacon setting")
		return
	}
	if deps.AutoBeacon != nil {
		deps.AutoBeacon.SetEnabled(p.ID, req.Enabled)
	}
	if deps.EdgeAssets != nil {
		deps.EdgeAssets.InvalidateProject(fmt.Sprintf("%d:", p.ID))
	}

	staticPatched := false
	if p.ProjectType == "static" && p.StoragePath != "" {
		idxPath := filepath.Join(deps.Cfg.DataDir, "approved", p.StoragePath, "index.html")
		if raw, err := os.ReadFile(idxPath); err == nil {
			var updated []byte
			var changed bool
			if req.Enabled {
				updated, changed = edgeproxy.InjectBeaconHTML(raw, p.Subdomain)
			} else {
				updated, changed = edgeproxy.RemoveBeaconHTML(raw, p.Subdomain)
			}
			if changed {
				_ = os.WriteFile(idxPath, updated, 0o644)
				staticPatched = true
			}
		}
	}

	act := "analytics.auto_beacon_disabled"
	if req.Enabled {
		act = "analytics.auto_beacon_enabled"
	}
	deps.DB.RecordAuditLog(&p.ID, act, &uid, "type="+p.ProjectType)
	WriteJSON(w, http.StatusOK, map[string]any{
		"enabled":        req.Enabled,
		"static_patched": staticPatched,
	})
}

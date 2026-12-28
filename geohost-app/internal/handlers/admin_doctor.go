package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"strings"
	"time"

	"geohost/internal/alerts"
	"geohost/internal/diag"
)

// AdminDoctorHandler runs platform self-diagnostics including DB-vs-Docker drift detection.
func AdminDoctorHandler(deps AdminDeps, backupDir string, diskFreeFn func() float64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		ageHrs, _ := alerts.LatestBackupAgeHours(backupDir)
		diskFree := -1.0
		if diskFreeFn != nil {
			diskFree = diskFreeFn()
		}
		rep := diag.RunDoctor(ctx, deps.DB, ageHrs, diskFree, nil)
		WriteJSON(w, http.StatusOK, rep)
	}
}

// AdminIncidentBundleHandler exports a redacted diagnostic zip (doctor report + recent audit logs).
func AdminIncidentBundleHandler(deps AdminDeps, backupDir string, diskFreeFn func() float64) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		ageHrs, _ := alerts.LatestBackupAgeHours(backupDir)
		diskFree := -1.0
		if diskFreeFn != nil {
			diskFree = diskFreeFn()
		}
		rep := diag.RunDoctor(ctx, deps.DB, ageHrs, diskFree, nil)
		extra := map[string]string{}
		if deps.DB != nil {
			if logs, err := deps.DB.ListAuditLogs(100); err == nil {
				raw, _ := json.MarshalIndent(logs, "", "  ")
				extra["audit-recent.json"] = string(raw)
			}
		}
		zbytes, err := diag.BuildIncidentBundle(rep, extra)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed building incident bundle")
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="geohost-incident-%s.zip"`, time.Now().UTC().Format("20060102-150405")))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(zbytes)
	}
}

// AdminLogLevelHandler reads or updates the live slog.LevelVar without restarting geohost.
func AdminLogLevelHandler(levelVar *slog.LevelVar) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if levelVar == nil {
			WriteJSONError(w, http.StatusServiceUnavailable, "dynamic log level not configured")
			return
		}
		if r.Method == http.MethodGet {
			WriteJSON(w, http.StatusOK, map[string]string{"level": levelVar.Level().String()})
			return
		}
		if r.Method != http.MethodPost && r.Method != http.MethodPut {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Level string `json:"level"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		switch strings.ToLower(strings.TrimSpace(req.Level)) {
		case "debug":
			levelVar.Set(slog.LevelDebug)
		case "info":
			levelVar.Set(slog.LevelInfo)
		case "warn", "warning":
			levelVar.Set(slog.LevelWarn)
		case "error":
			levelVar.Set(slog.LevelError)
		default:
			WriteJSONError(w, http.StatusBadRequest, "level must be debug, info, warn, or error")
			return
		}
		slog.Info("log_level_changed", slog.String("level", levelVar.Level().String()))
		WriteJSON(w, http.StatusOK, map[string]string{"level": levelVar.Level().String()})
	}
}

// AdminPprofHandler exposes Go runtime pprof profiles behind RequireAdmin.
func AdminPprofHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sub := strings.TrimPrefix(r.URL.Path, "/admin/debug/pprof")
		switch sub {
		case "/cmdline":
			pprof.Cmdline(w, r)
		case "/profile":
			pprof.Profile(w, r)
		case "/symbol":
			pprof.Symbol(w, r)
		case "/trace":
			pprof.Trace(w, r)
		default:
			pprof.Index(w, r)
		}
	}
}

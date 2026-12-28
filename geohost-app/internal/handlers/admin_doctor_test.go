package handlers

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"geohost/internal/db"
)

func TestAdminDoctorLogLevelAndBundleHandlers(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	deps := AdminDeps{DB: database}
	rec := httptest.NewRecorder()
	AdminDoctorHandler(deps, t.TempDir(), func() float64 { return 55.0 }).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/doctor", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"checks"`) {
		t.Fatalf("doctor failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	AdminIncidentBundleHandler(deps, t.TempDir(), func() float64 { return 55.0 }).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/incident-bundle", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("bundle failed: code=%d ct=%s", rec.Code, rec.Header().Get("Content-Type"))
	}

	lv := new(slog.LevelVar)
	lv.Set(slog.LevelInfo)
	h := AdminLogLevelHandler(lv)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/log-level", strings.NewReader(`{"level":"debug"}`)))
	if rec.Code != http.StatusOK || lv.Level() != slog.LevelDebug {
		t.Fatalf("expected debug level, got code=%d level=%s", rec.Code, lv.Level())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/log-level", strings.NewReader(`{"level":"bogus"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bogus level, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/log-level", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "DEBUG") {
		t.Fatalf("expected DEBUG in GET response, got %s", rec.Body.String())
	}
}

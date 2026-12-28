// Package diag implements self-diagnostics (geohost doctor), DB-vs-Docker
// container drift detection, and redacted incident bundle export.
package diag

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"geohost/internal/db"
	"geohost/internal/redact"
)

// Check represents a single diagnostic probe inside DoctorReport.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail"`
}

// DriftItem flags a project whose DB container pointer does not match live Docker state.
type DriftItem struct {
	ProjectID   int64  `json:"project_id"`
	Subdomain   string `json:"subdomain"`
	DBStatus    string `json:"db_status"`
	ContainerID string `json:"container_id"`
	ImageTag    string `json:"image_tag,omitempty"`
	Issue       string `json:"issue"` // missing_container | stopped_unexpectedly
}

// Report is returned by RunDoctor / GET /admin/doctor.
type Report struct {
	GeneratedAt string      `json:"generated_at"`
	Status      string      `json:"status"` // healthy | degraded | critical
	Checks      []Check     `json:"checks"`
	Drift       []DriftItem `json:"drift"`
}

// ContainerInspector returns live container IDs -> state map (injectable for tests).
type ContainerInspector func(ctx context.Context) (map[string]string, error)

// DefaultDockerInspector queries `docker ps -a` and maps 12-char IDs to state.
func DefaultDockerInspector(ctx context.Context) (map[string]string, error) {
	out, err := exec.CommandContext(ctx, "docker", "ps", "-a", "--no-trunc", "--format", "{{.ID}}\t{{.State}}").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("docker ps failed: %s: %w", strings.TrimSpace(string(out)), err)
	}
	res := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "\t", 2)
		if len(parts) != 2 {
			continue
		}
		id := parts[0]
		if len(id) > 12 {
			id = id[:12]
		}
		res[id] = strings.ToLower(strings.TrimSpace(parts[1]))
	}
	return res, nil
}

// DetectDrift compares approved dynamic projects in SQLite against live Docker containers.
func DetectDrift(ctx context.Context, database *db.DB, inspect ContainerInspector) ([]DriftItem, error) {
	if database == nil {
		return nil, nil
	}
	if inspect == nil {
		inspect = DefaultDockerInspector
	}
	live, err := inspect(ctx)
	if err != nil {
		return nil, err
	}
	projects, err := database.ListProjectsByStatus("approved")
	if err != nil {
		return nil, err
	}
	var drift []DriftItem
	for _, p := range projects {
		if p.ProjectType != "dynamic" || p.RuntimeContainerID == "" {
			continue
		}
		cid := p.RuntimeContainerID
		if len(cid) > 12 {
			cid = cid[:12]
		}
		state, exists := live[cid]
		if !exists {
			drift = append(drift, DriftItem{
				ProjectID:   p.ID,
				Subdomain:   p.Subdomain,
				DBStatus:    p.RuntimeStatus,
				ContainerID: cid,
				ImageTag:    p.StoragePath,
				Issue:       "missing_container",
			})
			continue
		}
		if p.RuntimeStatus == "running" && state != "running" {
			drift = append(drift, DriftItem{
				ProjectID:   p.ID,
				Subdomain:   p.Subdomain,
				DBStatus:    p.RuntimeStatus,
				ContainerID: cid,
				ImageTag:    p.StoragePath,
				Issue:       "stopped_unexpectedly",
			})
		}
	}
	return drift, nil
}

// RunDoctor executes platform self-checks and returns a structured report.
func RunDoctor(ctx context.Context, database *db.DB, backupAgeHours float64, diskFreePct float64, inspect ContainerInspector) Report {
	rep := Report{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Status:      "healthy",
		Checks:      []Check{},
		Drift:       []DriftItem{},
	}
	worst := func(s string) {
		if s == "fail" {
			rep.Status = "critical"
		} else if s == "warn" && rep.Status == "healthy" {
			rep.Status = "degraded"
		}
	}

	if database != nil {
		rep.Checks = append(rep.Checks, Check{Name: "sqlite", Status: "ok", Detail: "connected"})
	} else {
		rep.Checks = append(rep.Checks, Check{Name: "sqlite", Status: "fail", Detail: "nil database handle"})
		worst("fail")
	}

	if diskFreePct >= 0 {
		switch {
		case diskFreePct < 8:
			rep.Checks = append(rep.Checks, Check{Name: "disk_free", Status: "fail", Detail: fmt.Sprintf("%.1f%% free (<8%%)", diskFreePct)})
			worst("fail")
		case diskFreePct < 15:
			rep.Checks = append(rep.Checks, Check{Name: "disk_free", Status: "warn", Detail: fmt.Sprintf("%.1f%% free (<15%%)", diskFreePct)})
			worst("warn")
		default:
			rep.Checks = append(rep.Checks, Check{Name: "disk_free", Status: "ok", Detail: fmt.Sprintf("%.1f%% free", diskFreePct)})
		}
	}

	if backupAgeHours >= 0 {
		if backupAgeHours > 30 {
			rep.Checks = append(rep.Checks, Check{Name: "backup_freshness", Status: "warn", Detail: fmt.Sprintf("latest backup %.1fh old (>30h)", backupAgeHours)})
			worst("warn")
		} else {
			rep.Checks = append(rep.Checks, Check{Name: "backup_freshness", Status: "ok", Detail: fmt.Sprintf("latest backup %.1fh old", backupAgeHours)})
		}
	}

	drift, err := DetectDrift(ctx, database, inspect)
	if err != nil {
		rep.Checks = append(rep.Checks, Check{Name: "docker_drift", Status: "warn", Detail: "unable to inspect docker: " + err.Error()})
		worst("warn")
	} else if len(drift) > 0 {
		rep.Drift = drift
		rep.Checks = append(rep.Checks, Check{Name: "docker_drift", Status: "fail", Detail: fmt.Sprintf("%d project(s) have missing/stopped container drift", len(drift))})
		worst("fail")
	} else {
		rep.Checks = append(rep.Checks, Check{Name: "docker_drift", Status: "ok", Detail: "0 drifted containers"})
	}
	return rep
}

// BuildIncidentBundle packages the redacted DoctorReport and recent log lines into a zip.
func BuildIncidentBundle(rep Report, extraLogs map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	r := redact.New(nil)

	w, err := zw.Create("doctor-report.json")
	if err != nil {
		return nil, err
	}
	raw, _ := json.MarshalIndent(rep, "", "  ")
	if _, err := w.Write([]byte(r.Apply(string(raw)))); err != nil {
		return nil, err
	}
	for name, content := range extraLogs {
		cleanName := strings.ReplaceAll(strings.TrimSpace(name), "..", "")
		if cleanName == "" {
			continue
		}
		lw, err := zw.Create(cleanName)
		if err != nil {
			return nil, err
		}
		if _, err := lw.Write([]byte(r.Apply(content))); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

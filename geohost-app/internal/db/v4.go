package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SystemsConfig holds all v4.0 guardrails, routing, scale-to-zero, and egress settings.
type SystemsConfig struct {
	ProjectID          int64      `json:"project_id"`
	IdleSleepMinutes   int        `json:"idle_sleep_minutes"`
	SleepMode          string     `json:"sleep_mode"` // "stop" | "pause"
	LastRequestAt      *time.Time `json:"last_request_at,omitempty"`
	MaxRequestsPerMin  int        `json:"max_requests_per_min"`
	MaxEgressMB        int64      `json:"max_egress_mb"`
	BreakerAction      string     `json:"breaker_action"` // "throttle" | "fallback" | "suspend"
	BreakerTripped     bool       `json:"breaker_tripped"`
	BreakerTripReason  string     `json:"breaker_trip_reason,omitempty"`
	EgressBytesTotal   int64      `json:"egress_bytes_total"`
	CanaryDeploymentID int64      `json:"canary_deployment_id"`
	CanaryContainerID  string     `json:"canary_container_id,omitempty"`
	CanaryPort         int        `json:"canary_port"`
	CanaryWeight       int        `json:"canary_weight"`
	EgressMode         string     `json:"egress_mode"`      // "open" | "allowlist" | "deny_all"
	EgressAllowlist    string     `json:"egress_allowlist"` // comma/newline separated
	IsPreview          bool       `json:"is_preview"`
	ParentProjectID    int64      `json:"parent_project_id"`
	PRNumber           int        `json:"pr_number"`
}

func (d *DB) GetSystemsConfig(projectID int64) (*SystemsConfig, error) {
	var c SystemsConfig
	err := d.conn.QueryRow(
		`SELECT id, COALESCE(idle_sleep_minutes,10), COALESCE(sleep_mode,'stop'), last_request_at,
		        COALESCE(max_requests_per_min,0), COALESCE(max_egress_mb,0),
		        COALESCE(breaker_action,'fallback'), COALESCE(breaker_tripped,0),
		        COALESCE(breaker_trip_reason,''), COALESCE(egress_bytes_total,0),
		        COALESCE(canary_deployment_id,0), COALESCE(canary_container_id,''),
		        COALESCE(canary_port,0), COALESCE(canary_weight,0),
		        COALESCE(egress_mode,'open'), COALESCE(egress_allowlist,''),
		        COALESCE(is_preview,0), COALESCE(parent_project_id,0), COALESCE(pr_number,0)
		 FROM projects WHERE id = ?`,
		projectID,
	).Scan(
		&c.ProjectID, &c.IdleSleepMinutes, &c.SleepMode, &c.LastRequestAt,
		&c.MaxRequestsPerMin, &c.MaxEgressMB,
		&c.BreakerAction, &c.BreakerTripped,
		&c.BreakerTripReason, &c.EgressBytesTotal,
		&c.CanaryDeploymentID, &c.CanaryContainerID,
		&c.CanaryPort, &c.CanaryWeight,
		&c.EgressMode, &c.EgressAllowlist,
		&c.IsPreview, &c.ParentProjectID, &c.PRNumber,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &c, nil
}

type SystemsConfigUpdate struct {
	IdleSleepMinutes  *int
	SleepMode         *string
	MaxRequestsPerMin *int
	MaxEgressMB       *int64
	BreakerAction     *string
	CanaryWeight      *int
	EgressMode        *string
	EgressAllowlist   *string
}

func (d *DB) UpdateSystemsConfig(projectID int64, u SystemsConfigUpdate) error {
	var sets []string
	var args []any
	if u.SleepMode != nil {
		m := strings.ToLower(strings.TrimSpace(*u.SleepMode))
		if m == "stop" || m == "pause" {
			sets = append(sets, "sleep_mode = ?")
			args = append(args, m)
		}
	}
	if u.IdleSleepMinutes != nil {
		v := *u.IdleSleepMinutes
		if v < 0 {
			v = 0
		}
		if v > 120 {
			v = 120
		}
		sets = append(sets, "idle_sleep_minutes = ?")
		args = append(args, v)
	}
	if u.MaxRequestsPerMin != nil {
		v := *u.MaxRequestsPerMin
		if v < 0 {
			v = 0
		}
		sets = append(sets, "max_requests_per_min = ?")
		args = append(args, v)
	}
	if u.MaxEgressMB != nil {
		v := *u.MaxEgressMB
		if v < 0 {
			v = 0
		}
		sets = append(sets, "max_egress_mb = ?")
		args = append(args, v)
	}
	if u.BreakerAction != nil {
		a := strings.ToLower(strings.TrimSpace(*u.BreakerAction))
		if a == "throttle" || a == "fallback" || a == "suspend" {
			sets = append(sets, "breaker_action = ?")
			args = append(args, a)
		}
	}
	if u.CanaryWeight != nil {
		w := *u.CanaryWeight
		if w < 0 {
			w = 0
		}
		if w > 100 {
			w = 100
		}
		sets = append(sets, "canary_weight = ?")
		args = append(args, w)
	}
	if u.EgressMode != nil {
		m := strings.ToLower(strings.TrimSpace(*u.EgressMode))
		if m == "open" || m == "allowlist" || m == "deny_all" {
			sets = append(sets, "egress_mode = ?")
			args = append(args, m)
		}
	}
	if u.EgressAllowlist != nil {
		sets = append(sets, "egress_allowlist = ?")
		args = append(args, strings.TrimSpace(*u.EgressAllowlist))
	}
	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "updated_at = CURRENT_TIMESTAMP")
	args = append(args, projectID)
	_, err := d.conn.Exec("UPDATE projects SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...)
	return err
}

func (d *DB) TouchProjectRequest(projectID int64) {
	_, _ = d.conn.Exec(`UPDATE projects SET last_request_at = CURRENT_TIMESTAMP WHERE id = ?`, projectID)
}

func (d *DB) SaveBreakerState(projectID, egressBytes int64, tripped bool, reason string) {
	_, _ = d.conn.Exec(
		`UPDATE projects SET egress_bytes_total = ?, breaker_tripped = ?, breaker_trip_reason = ? WHERE id = ?`,
		egressBytes, boolToInt(tripped), reason, projectID,
	)
}

func (d *DB) SetCanaryTarget(projectID, deployID int64, containerID string, port, weight int) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET canary_deployment_id = ?, canary_container_id = ?, canary_port = ?, canary_weight = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		deployID, containerID, port, weight, projectID,
	)
	return err
}

func (d *DB) SetDeploymentManifest(deployID int64, manifestJSON string) error {
	_, err := d.conn.Exec(`UPDATE deployments SET build_manifest = ? WHERE id = ?`, manifestJSON, deployID)
	return err
}

func (d *DB) GetDeploymentManifest(deployID int64) (string, error) {
	var m string
	err := d.conn.QueryRow(`SELECT COALESCE(build_manifest,'') FROM deployments WHERE id = ?`, deployID).Scan(&m)
	return m, err
}

// ListIdleRunningDynamicProjects returns dynamic running containers past their idle_sleep_minutes window.
func (d *DB) ListIdleRunningDynamicProjects() ([]ProjectDetail, error) {
	rows, err := d.conn.Query(
		`SELECT id, owner_id, subdomain, status, COALESCE(project_type,'static'), COALESCE(source_type,'zip'),
		        COALESCE(storage_path,''), COALESCE(file_size_bytes,0), COALESCE(rejection_reason,''),
		        is_public, COALESCE(scan_score,100), COALESCE(scan_report,''),
		        COALESCE(repo_full_name,''), COALESCE(repo_url,''), COALESCE(repo_branch,'main'), COALESCE(root_dir,''),
		        COALESCE(build_command,''), COALESCE(install_command,''), COALESCE(start_command,''), COALESCE(output_dir,''),
		        COALESCE(container_port,3000), COALESCE(runtime_port,0), COALESCE(runtime_container_id,''),
		        COALESCE(runtime_status,'stopped'), COALESCE(auto_deploy,0),
		        CASE WHEN COALESCE(webhook_secret_enc,'') != '' THEN 1 ELSE 0 END,
		        COALESCE(webhook_id,0), COALESCE(spa_fallback,1), COALESCE(active_deployment_id,0), created_at
		 FROM projects
		 WHERE project_type = 'dynamic'
		   AND runtime_status = 'running'
		   AND runtime_container_id != ''
		   AND COALESCE(idle_sleep_minutes,10) > 0
		   AND last_request_at IS NOT NULL
		   AND (julianday('now') - julianday(last_request_at)) * 1440 >= COALESCE(idle_sleep_minutes,10)`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectDetail
	for rows.Next() {
		p, err := scanProjectDetailRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// ListActiveEgressAllowlistProjects returns running dynamic containers using domain allowlisting
// so the background reconciler can refresh resolved IPs and prevent DNS drift.
func (d *DB) ListActiveEgressAllowlistProjects() ([]SystemsConfig, []string, error) {
	rows, err := d.conn.Query(
		`SELECT id, COALESCE(egress_mode,'open'), COALESCE(egress_allowlist,''), COALESCE(runtime_container_id,'')
		 FROM projects
		 WHERE project_type = 'dynamic' AND runtime_status = 'running' AND runtime_container_id != '' AND egress_mode = 'allowlist'`,
	)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var cfgs []SystemsConfig
	var cids []string
	for rows.Next() {
		var c SystemsConfig
		var cid string
		if err := rows.Scan(&c.ProjectID, &c.EgressMode, &c.EgressAllowlist, &cid); err == nil {
			cfgs = append(cfgs, c)
			cids = append(cids, cid)
		}
	}
	return cfgs, cids, rows.Err()
}

// ListAllBreakerSeeds restores persisted egress/trip state on startup.
func (d *DB) ListAllBreakerSeeds() ([]SystemsConfig, error) {
	rows, err := d.conn.Query(
		`SELECT id, COALESCE(egress_bytes_total,0), COALESCE(breaker_tripped,0), COALESCE(breaker_trip_reason,'')
		 FROM projects WHERE egress_bytes_total > 0 OR breaker_tripped = 1`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SystemsConfig
	for rows.Next() {
		var c SystemsConfig
		if err := rows.Scan(&c.ProjectID, &c.EgressBytesTotal, &c.BreakerTripped, &c.BreakerTripReason); err == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// --- PR Previews ---

func (d *DB) MarkProjectAsPreview(projectID, parentProjectID int64, prNumber int) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET is_preview = 1, parent_project_id = ?, pr_number = ?, is_public = 0 WHERE id = ?`,
		parentProjectID, prNumber, projectID,
	)
	return err
}

func (d *DB) FindPreviewProject(parentProjectID int64, prNumber int) (*ProjectDetail, error) {
	row := d.conn.QueryRow(
		`SELECT id, owner_id, subdomain, status, COALESCE(project_type,'static'), COALESCE(source_type,'zip'),
		        COALESCE(storage_path,''), COALESCE(file_size_bytes,0), COALESCE(rejection_reason,''),
		        is_public, COALESCE(scan_score,100), COALESCE(scan_report,''),
		        COALESCE(repo_full_name,''), COALESCE(repo_url,''), COALESCE(repo_branch,'main'), COALESCE(root_dir,''),
		        COALESCE(build_command,''), COALESCE(install_command,''), COALESCE(start_command,''), COALESCE(output_dir,''),
		        COALESCE(container_port,3000), COALESCE(runtime_port,0), COALESCE(runtime_container_id,''),
		        COALESCE(runtime_status,'stopped'), COALESCE(auto_deploy,0),
		        CASE WHEN COALESCE(webhook_secret_enc,'') != '' THEN 1 ELSE 0 END,
		        COALESCE(webhook_id,0), COALESCE(spa_fallback,1), COALESCE(active_deployment_id,0), created_at
		 FROM projects WHERE parent_project_id = ? AND pr_number = ? AND is_preview = 1`,
		parentProjectID, prNumber,
	)
	return scanProjectDetail(row)
}

type PreviewSummary struct {
	ID        int64     `json:"id"`
	Subdomain string    `json:"subdomain"`
	PRNumber  int       `json:"pr_number"`
	Branch    string    `json:"repo_branch"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func (d *DB) ListPreviews(parentProjectID int64) ([]PreviewSummary, error) {
	rows, err := d.conn.Query(
		`SELECT id, subdomain, pr_number, COALESCE(repo_branch,''), status, created_at
		 FROM projects WHERE parent_project_id = ? AND is_preview = 1 ORDER BY created_at DESC`,
		parentProjectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PreviewSummary
	for rows.Next() {
		var p PreviewSummary
		if err := rows.Scan(&p.ID, &p.Subdomain, &p.PRNumber, &p.Branch, &p.Status, &p.CreatedAt); err == nil {
			out = append(out, p)
		}
	}
	if out == nil {
		out = []PreviewSummary{}
	}
	return out, rows.Err()
}

// --- Managed Stack Services & Backups ---

type ProjectService struct {
	ID            int64     `json:"id"`
	ProjectID     int64     `json:"project_id"`
	ServiceType   string    `json:"service_type"`
	ContainerID   string    `json:"container_id"`
	ContainerName string    `json:"container_name"`
	NetworkName   string    `json:"network_name"`
	DBName        string    `json:"db_name"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}

func (d *DB) UpsertProjectService(s ProjectService, urlEnc string) error {
	_, err := d.conn.Exec(
		`INSERT INTO project_services (project_id, service_type, container_id, container_name, network_name, db_name, internal_url_enc, status)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(project_id, service_type) DO UPDATE SET
		   container_id = excluded.container_id,
		   container_name = excluded.container_name,
		   network_name = excluded.network_name,
		   db_name = excluded.db_name,
		   internal_url_enc = excluded.internal_url_enc,
		   status = excluded.status`,
		s.ProjectID, s.ServiceType, s.ContainerID, s.ContainerName, s.NetworkName, s.DBName, urlEnc, s.Status,
	)
	return err
}

func (d *DB) ListProjectServices(projectID int64) ([]ProjectService, error) {
	rows, err := d.conn.Query(
		`SELECT id, project_id, service_type, container_id, container_name, network_name, db_name, status, created_at
		 FROM project_services WHERE project_id = ? ORDER BY service_type ASC`,
		projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectService
	for rows.Next() {
		var s ProjectService
		if err := rows.Scan(&s.ID, &s.ProjectID, &s.ServiceType, &s.ContainerID, &s.ContainerName, &s.NetworkName, &s.DBName, &s.Status, &s.CreatedAt); err == nil {
			out = append(out, s)
		}
	}
	if out == nil {
		out = []ProjectService{}
	}
	return out, rows.Err()
}

func (d *DB) GetProjectService(projectID int64, serviceType string) (*ProjectService, error) {
	var s ProjectService
	err := d.conn.QueryRow(
		`SELECT id, project_id, service_type, container_id, container_name, network_name, db_name, status, created_at
		 FROM project_services WHERE project_id = ? AND service_type = ?`,
		projectID, serviceType,
	).Scan(&s.ID, &s.ProjectID, &s.ServiceType, &s.ContainerID, &s.ContainerName, &s.NetworkName, &s.DBName, &s.Status, &s.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &s, nil
}

func (d *DB) DeleteProjectService(projectID int64, serviceType string) error {
	_, err := d.conn.Exec(`DELETE FROM project_services WHERE project_id = ? AND service_type = ?`, projectID, serviceType)
	return err
}

type ProjectBackup struct {
	ID           int64     `json:"id"`
	ProjectID    int64     `json:"project_id"`
	DeploymentID int64     `json:"deployment_id"`
	ServiceType  string    `json:"service_type"`
	FilePath     string    `json:"file_path"`
	SizeBytes    int64     `json:"size_bytes"`
	CreatedAt    time.Time `json:"created_at"`
}

func (d *DB) RecordProjectBackup(projectID int64, serviceType, filePath string, size int64) (*ProjectBackup, error) {
	return d.RecordProjectBackupWithDeploy(projectID, 0, serviceType, filePath, size)
}

func (d *DB) RecordProjectBackupWithDeploy(projectID, deploymentID int64, serviceType, filePath string, size int64) (*ProjectBackup, error) {
	res, err := d.conn.Exec(
		`INSERT INTO project_backups (project_id, deployment_id, service_type, file_path, size_bytes) VALUES (?, ?, ?, ?, ?)`,
		projectID, deploymentID, serviceType, filePath, size,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &ProjectBackup{
		ID: id, ProjectID: projectID, DeploymentID: deploymentID, ServiceType: serviceType, FilePath: filePath, SizeBytes: size, CreatedAt: time.Now(),
	}, nil
}

func (d *DB) GetProjectBackup(projectID, backupID int64) (*ProjectBackup, error) {
	var b ProjectBackup
	err := d.conn.QueryRow(
		`SELECT id, project_id, COALESCE(deployment_id,0), service_type, file_path, size_bytes, created_at
		 FROM project_backups WHERE id = ? AND project_id = ?`,
		backupID, projectID,
	).Scan(&b.ID, &b.ProjectID, &b.DeploymentID, &b.ServiceType, &b.FilePath, &b.SizeBytes, &b.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &b, nil
}

func (d *DB) ListProjectBackups(projectID int64) ([]ProjectBackup, error) {
	rows, err := d.conn.Query(
		`SELECT id, project_id, COALESCE(deployment_id,0), service_type, file_path, size_bytes, created_at
		 FROM project_backups WHERE project_id = ? ORDER BY created_at DESC LIMIT 20`,
		projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectBackup
	for rows.Next() {
		var b ProjectBackup
		if err := rows.Scan(&b.ID, &b.ProjectID, &b.DeploymentID, &b.ServiceType, &b.FilePath, &b.SizeBytes, &b.CreatedAt); err == nil {
			out = append(out, b)
		}
	}
	if out == nil {
		out = []ProjectBackup{}
	}
	return out, rows.Err()
}

// --- Declarative Cron Jobs ---

type ProjectCron struct {
	ID            int64      `json:"id"`
	ProjectID     int64      `json:"project_id"`
	Name          string     `json:"name"`
	Schedule      string     `json:"schedule"`
	Path          string     `json:"path"`
	Method        string     `json:"method"`
	Enabled       bool       `json:"enabled"`
	LastRunAt     *time.Time `json:"last_run_at,omitempty"`
	LastStatus    int        `json:"last_status"`
	LastLatencyMS int64      `json:"last_latency_ms"`
	CreatedAt     time.Time  `json:"created_at"`
	RuntimePort   int        `json:"-"`
}

func (d *DB) CreateProjectCron(c ProjectCron) (*ProjectCron, error) {
	method := strings.ToUpper(strings.TrimSpace(c.Method))
	if method != "POST" {
		method = "GET"
	}
	res, err := d.conn.Exec(
		`INSERT INTO project_crons (project_id, name, schedule, path, method, enabled) VALUES (?, ?, ?, ?, ?, 1)`,
		c.ProjectID, strings.TrimSpace(c.Name), strings.TrimSpace(c.Schedule), strings.TrimSpace(c.Path), method,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return d.GetProjectCron(c.ProjectID, id)
}

func (d *DB) GetProjectCron(projectID, cronID int64) (*ProjectCron, error) {
	var c ProjectCron
	err := d.conn.QueryRow(
		`SELECT c.id, c.project_id, c.name, c.schedule, c.path, c.method, c.enabled,
		        c.last_run_at, c.last_status, c.last_latency_ms, c.created_at, COALESCE(p.runtime_port, 0)
		 FROM project_crons c JOIN projects p ON p.id = c.project_id
		 WHERE c.id = ? AND c.project_id = ?`,
		cronID, projectID,
	).Scan(&c.ID, &c.ProjectID, &c.Name, &c.Schedule, &c.Path, &c.Method, &c.Enabled,
		&c.LastRunAt, &c.LastStatus, &c.LastLatencyMS, &c.CreatedAt, &c.RuntimePort)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &c, nil
}

func (d *DB) ListProjectCrons(projectID int64) ([]ProjectCron, error) {
	rows, err := d.conn.Query(
		`SELECT id, project_id, name, schedule, path, method, enabled, last_run_at, last_status, last_latency_ms, created_at
		 FROM project_crons WHERE project_id = ? ORDER BY id DESC`,
		projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProjectCron, 0)
	for rows.Next() {
		var c ProjectCron
		if err := rows.Scan(&c.ID, &c.ProjectID, &c.Name, &c.Schedule, &c.Path, &c.Method, &c.Enabled,
			&c.LastRunAt, &c.LastStatus, &c.LastLatencyMS, &c.CreatedAt); err == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

func (d *DB) ListAllEnabledCrons() ([]ProjectCron, error) {
	rows, err := d.conn.Query(
		`SELECT c.id, c.project_id, c.name, c.schedule, c.path, c.method, c.enabled,
		        c.last_run_at, c.last_status, c.last_latency_ms, c.created_at, COALESCE(p.runtime_port, 0)
		 FROM project_crons c JOIN projects p ON p.id = c.project_id
		 WHERE c.enabled = 1 AND p.status = 'approved' AND p.project_type = 'dynamic' AND p.runtime_status = 'running' AND p.runtime_port > 0`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ProjectCron, 0)
	for rows.Next() {
		var c ProjectCron
		if err := rows.Scan(&c.ID, &c.ProjectID, &c.Name, &c.Schedule, &c.Path, &c.Method, &c.Enabled,
			&c.LastRunAt, &c.LastStatus, &c.LastLatencyMS, &c.CreatedAt, &c.RuntimePort); err == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

func (d *DB) UpdateCronRun(cronID int64, status int, latencyMS int64) {
	_, _ = d.conn.Exec(
		`UPDATE project_crons SET last_run_at = CURRENT_TIMESTAMP, last_status = ?, last_latency_ms = ? WHERE id = ?`,
		status, latencyMS, cronID,
	)
}

func (d *DB) DeleteProjectCron(projectID, cronID int64) error {
	_, err := d.conn.Exec(`DELETE FROM project_crons WHERE id = ? AND project_id = ?`, cronID, projectID)
	return err
}

// --- Custom Domain SSL status ---

func (d *DB) UpdateDomainSSLStatus(domainID int64, status string, expiresAt *time.Time) error {
	_, err := d.conn.Exec(
		`UPDATE custom_domains SET ssl_status = ?, ssl_expires_at = ? WHERE id = ?`,
		status, expiresAt, domainID,
	)
	if err != nil {
		return fmt.Errorf("updating ssl status: %w", err)
	}
	return nil
}

// --- Auto-detected Environment Variables ---

func (d *DB) SaveDetectedEnvVars(projectID int64, jsonStr string) error {
	if strings.TrimSpace(jsonStr) == "" {
		jsonStr = "[]"
	}
	_, err := d.conn.Exec(
		`UPDATE projects SET detected_env_vars = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		jsonStr, projectID,
	)
	return err
}

func (d *DB) GetDetectedEnvVars(projectID int64) (string, error) {
	var raw string
	err := d.conn.QueryRow(`SELECT COALESCE(detected_env_vars, '[]') FROM projects WHERE id = ?`, projectID).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "[]", nil
		}
		return "[]", err
	}
	if strings.TrimSpace(raw) == "" {
		return "[]", nil
	}
	return raw, nil
}

// --- Post-deploy Synthetic Health Probe ---

func (d *DB) SaveProjectProbe(projectID int64, jsonStr string) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET last_probe = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		jsonStr, projectID,
	)
	return err
}

func (d *DB) GetProjectProbe(projectID int64) (string, error) {
	var raw string
	err := d.conn.QueryRow(`SELECT COALESCE(last_probe, '') FROM projects WHERE id = ?`, projectID).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return raw, nil
}

// --- Cryptographically Signed Build Receipt (SLSA-Lite / Ed25519) ---

func (d *DB) SaveProjectReceipt(projectID int64, jsonStr string) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET last_receipt = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		jsonStr, projectID,
	)
	return err
}

func (d *DB) GetProjectReceipt(projectID int64) (string, error) {
	var raw string
	err := d.conn.QueryRow(`SELECT COALESCE(last_receipt, '') FROM projects WHERE id = ?`, projectID).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return raw, nil
}

// --- Opt-in Production Request Capture & Replay Debugger ---

func (d *DB) SetProjectCaptureEnabled(projectID int64, on bool) error {
	val := 0
	if on {
		val = 1
	}
	_, err := d.conn.Exec(
		`UPDATE projects SET capture_enabled = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		val, projectID,
	)
	return err
}

func (d *DB) ListCaptureEnabledProjects() ([]int64, error) {
	rows, err := d.conn.Query(`SELECT id FROM projects WHERE capture_enabled = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// --- One-Click Automatic Behavioral Beacon Injection ---

func (d *DB) SetProjectAutoBeacon(projectID int64, on bool) error {
	val := 0
	if on {
		val = 1
	}
	_, err := d.conn.Exec(
		`UPDATE projects SET auto_beacon = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		val, projectID,
	)
	return err
}

func (d *DB) GetProjectAutoBeacon(projectID int64) bool {
	var on bool
	_ = d.conn.QueryRow(`SELECT COALESCE(auto_beacon, 0) FROM projects WHERE id = ?`, projectID).Scan(&on)
	return on
}

func (d *DB) ListAutoBeaconProjects() ([]int64, error) {
	rows, err := d.conn.Query(`SELECT id FROM projects WHERE auto_beacon = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// --- Encrypted Project Notification Webhook ---

func (d *DB) SetProjectNotifyWebhook(projectID int64, encURL string) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET notify_webhook_enc = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		encURL, projectID,
	)
	return err
}

func (d *DB) GetProjectNotifyWebhook(projectID int64) (string, error) {
	var enc string
	err := d.conn.QueryRow(`SELECT COALESCE(notify_webhook_enc, '') FROM projects WHERE id = ?`, projectID).Scan(&enc)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return enc, nil
}

// --- geohost.toml Config-as-Code Persistence ---

func (d *DB) SetProjectConfigTOML(projectID int64, raw string) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET geohost_config = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		raw, projectID,
	)
	return err
}

func (d *DB) GetProjectConfigTOML(projectID int64) string {
	var raw string
	_ = d.conn.QueryRow(`SELECT COALESCE(geohost_config, '') FROM projects WHERE id = ?`, projectID).Scan(&raw)
	return raw
}

func (d *DB) ListProjectsWithConfigTOML() (map[int64]string, error) {
	rows, err := d.conn.Query(`SELECT id, geohost_config FROM projects WHERE COALESCE(geohost_config, '') != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]string)
	for rows.Next() {
		var id int64
		var raw string
		if rows.Scan(&id, &raw) == nil && raw != "" {
			out[id] = raw
		}
	}
	return out, nil
}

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
	ID          int64     `json:"id"`
	ProjectID   int64     `json:"project_id"`
	ServiceType string    `json:"service_type"`
	FilePath    string    `json:"file_path"`
	SizeBytes   int64     `json:"size_bytes"`
	CreatedAt   time.Time `json:"created_at"`
}

func (d *DB) RecordProjectBackup(projectID int64, serviceType, filePath string, size int64) (*ProjectBackup, error) {
	res, err := d.conn.Exec(
		`INSERT INTO project_backups (project_id, service_type, file_path, size_bytes) VALUES (?, ?, ?, ?)`,
		projectID, serviceType, filePath, size,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &ProjectBackup{
		ID: id, ProjectID: projectID, ServiceType: serviceType, FilePath: filePath, SizeBytes: size, CreatedAt: time.Now(),
	}, nil
}

func (d *DB) ListProjectBackups(projectID int64) ([]ProjectBackup, error) {
	rows, err := d.conn.Query(
		`SELECT id, project_id, service_type, file_path, size_bytes, created_at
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
		if err := rows.Scan(&b.ID, &b.ProjectID, &b.ServiceType, &b.FilePath, &b.SizeBytes, &b.CreatedAt); err == nil {
			out = append(out, b)
		}
	}
	if out == nil {
		out = []ProjectBackup{}
	}
	return out, rows.Err()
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

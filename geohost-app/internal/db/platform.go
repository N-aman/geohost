package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	envKeyPattern       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	customDomainPattern = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

// ValidEnvKey reports whether key is a safe POSIX environment variable name.
func ValidEnvKey(key string) bool {
	return envKeyPattern.MatchString(key)
}

// ValidCustomDomain validates a custom hostname, rejecting IPs, localhost, and wildcards.
func ValidCustomDomain(domain string) bool {
	d := strings.ToLower(strings.TrimSpace(domain))
	if len(d) < 4 || len(d) > 253 {
		return false
	}
	if strings.HasSuffix(d, ".localhost") || strings.HasSuffix(d, ".local") || strings.HasSuffix(d, ".internal") {
		return false
	}
	return customDomainPattern.MatchString(d)
}

// ProjectDetail holds the full configuration and runtime metadata for a project.
type ProjectDetail struct {
	ID                 int64     `json:"id"`
	OwnerID            *int64    `json:"owner_id,omitempty"`
	Subdomain          string    `json:"subdomain"`
	Status             string    `json:"status"`
	ProjectType        string    `json:"project_type"` // "static" | "dynamic"
	SourceType         string    `json:"source_type"`  // "zip" | "targz" | "folder" | "inline" | "git" | "github" | "cli"
	StoragePath        string    `json:"storage_path,omitempty"`
	FileSizeBytes      int64     `json:"file_size_bytes"`
	RejectionReason    string    `json:"rejection_reason,omitempty"`
	IsPublic           bool      `json:"is_public"`
	ScanScore          int       `json:"scan_score"`
	ScanReport         string    `json:"scan_report,omitempty"`
	RepoFullName       string    `json:"repo_full_name,omitempty"`
	RepoURL            string    `json:"repo_url,omitempty"`
	RepoBranch         string    `json:"repo_branch,omitempty"`
	RootDir            string    `json:"root_dir,omitempty"`
	BuildCommand       string    `json:"build_command,omitempty"`
	InstallCommand     string    `json:"install_command,omitempty"`
	StartCommand       string    `json:"start_command,omitempty"`
	OutputDir          string    `json:"output_dir,omitempty"`
	ContainerPort      int       `json:"container_port"`
	RuntimePort        int       `json:"runtime_port"`
	RuntimeContainerID string    `json:"runtime_container_id,omitempty"`
	RuntimeStatus      string    `json:"runtime_status"`
	AutoDeploy         bool      `json:"auto_deploy"`
	HasWebhookSecret   bool      `json:"has_webhook_secret"`
	WebhookID          int64     `json:"webhook_id,omitempty"`
	SPAFallback        bool      `json:"spa_fallback"`
	ActiveDeploymentID int64     `json:"active_deployment_id"`
	CreatedAt          time.Time `json:"created_at"`
}

// CreateProjectParams contains fields to create a new v3 project record.
type CreateProjectParams struct {
	OwnerID        *int64
	Subdomain      string
	ProjectType    string // "static" | "dynamic"
	SourceType     string
	IsPublic       bool
	RepoFullName   string
	RepoURL        string
	RepoBranch     string
	RootDir        string
	BuildCommand   string
	InstallCommand string
	StartCommand   string
	OutputDir      string
	ContainerPort  int
	AutoDeploy     bool
	SPAFallback    bool
	Status         string
	ScanScore      int
	ScanReport     string
}

// CreateProject inserts a new project with full v3 fields.
func (d *DB) CreateProject(p CreateProjectParams) (int64, error) {
	if !ValidSubdomain(p.Subdomain) {
		return 0, fmt.Errorf("invalid subdomain format: %q", p.Subdomain)
	}
	if p.ProjectType != "dynamic" {
		p.ProjectType = "static"
	}
	if p.SourceType == "" {
		p.SourceType = "zip"
	}
	if p.Status == "" {
		p.Status = "pending"
	}
	if p.ContainerPort <= 0 || p.ContainerPort > 65535 {
		p.ContainerPort = 3000
	}
	if p.RepoBranch == "" {
		p.RepoBranch = "main"
	}

	res, err := d.conn.Exec(
		`INSERT INTO projects (
			owner_id, subdomain, status, storage_path, is_public, scan_score, scan_report,
			project_type, source_type, repo_full_name, repo_url, repo_branch, root_dir,
			build_command, install_command, start_command, output_dir, container_port,
			auto_deploy, spa_fallback, updated_at
		) VALUES (?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		p.OwnerID, p.Subdomain, p.Status, boolToInt(p.IsPublic), p.ScanScore, p.ScanReport,
		p.ProjectType, p.SourceType, p.RepoFullName, p.RepoURL, p.RepoBranch, p.RootDir,
		p.BuildCommand, p.InstallCommand, p.StartCommand, p.OutputDir, p.ContainerPort,
		boolToInt(p.AutoDeploy), boolToInt(p.SPAFallback),
	)
	if err != nil {
		return 0, fmt.Errorf("inserting project: %w", err)
	}
	return res.LastInsertId()
}

// ResolvedRoute contains everything Nginx needs from /resolve to serve static OR dynamic traffic.
type ResolvedRoute struct {
	ID          int64
	Subdomain   string
	Status      string
	ProjectType string
	StoragePath string
	RuntimePort int
	SPAFallback bool
}

// ResolveBySubdomain fetches route metadata for a subdomain.
func (d *DB) ResolveBySubdomain(subdomain string) (*ResolvedRoute, error) {
	if !ValidSubdomain(subdomain) {
		return nil, fmt.Errorf("invalid subdomain format: %q", subdomain)
	}
	row := d.conn.QueryRow(
		`SELECT id, subdomain, status, COALESCE(project_type,'static'), COALESCE(storage_path,''),
		        COALESCE(runtime_port,0), COALESCE(spa_fallback,1)
		 FROM projects WHERE subdomain = ?`,
		subdomain,
	)
	return scanResolvedRoute(row)
}

// ResolveByCustomDomain fetches route metadata for a verified custom domain.
func (d *DB) ResolveByCustomDomain(domain string) (*ResolvedRoute, error) {
	clean := strings.ToLower(strings.TrimSpace(domain))
	if !ValidCustomDomain(clean) {
		return nil, nil
	}
	row := d.conn.QueryRow(
		`SELECT p.id, p.subdomain, p.status, COALESCE(p.project_type,'static'), COALESCE(p.storage_path,''),
		        COALESCE(p.runtime_port,0), COALESCE(p.spa_fallback,1)
		 FROM custom_domains cd
		 JOIN projects p ON p.id = cd.project_id
		 WHERE cd.domain = ? AND cd.status = 'verified'`,
		clean,
	)
	return scanResolvedRoute(row)
}

func scanResolvedRoute(row *sql.Row) (*ResolvedRoute, error) {
	var r ResolvedRoute
	if err := row.Scan(&r.ID, &r.Subdomain, &r.Status, &r.ProjectType, &r.StoragePath, &r.RuntimePort, &r.SPAFallback); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("resolving route: %w", err)
	}
	return &r, nil
}

// GetProjectDetail fetches full v3 metadata for a project.
func (d *DB) GetProjectDetail(projectID int64) (*ProjectDetail, error) {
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
		 FROM projects WHERE id = ?`,
		projectID,
	)
	return scanProjectDetail(row)
}

// ListProjectDetailsByOwner returns full v3 details for all projects owned by userID.
func (d *DB) ListProjectDetailsByOwner(ownerID int64) ([]ProjectDetail, error) {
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
		 FROM projects WHERE owner_id = ? ORDER BY created_at DESC`,
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("listing project details: %w", err)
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
	if out == nil {
		out = []ProjectDetail{}
	}
	return out, rows.Err()
}

// ListProjectsByRepo returns all projects connected to a GitHub repository full name (owner/repo).
func (d *DB) ListProjectsByRepo(repoFullName string) ([]ProjectDetail, error) {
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
		 FROM projects WHERE LOWER(repo_full_name) = LOWER(?) AND auto_deploy = 1`,
		repoFullName,
	)
	if err != nil {
		return nil, fmt.Errorf("listing projects by repo: %w", err)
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

func scanProjectDetail(row *sql.Row) (*ProjectDetail, error) {
	var p ProjectDetail
	err := row.Scan(
		&p.ID, &p.OwnerID, &p.Subdomain, &p.Status, &p.ProjectType, &p.SourceType,
		&p.StoragePath, &p.FileSizeBytes, &p.RejectionReason,
		&p.IsPublic, &p.ScanScore, &p.ScanReport,
		&p.RepoFullName, &p.RepoURL, &p.RepoBranch, &p.RootDir,
		&p.BuildCommand, &p.InstallCommand, &p.StartCommand, &p.OutputDir,
		&p.ContainerPort, &p.RuntimePort, &p.RuntimeContainerID,
		&p.RuntimeStatus, &p.AutoDeploy, &p.HasWebhookSecret,
		&p.WebhookID, &p.SPAFallback, &p.ActiveDeploymentID, &p.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scanning project detail: %w", err)
	}
	return &p, nil
}

func scanProjectDetailRows(rows *sql.Rows) (*ProjectDetail, error) {
	var p ProjectDetail
	err := rows.Scan(
		&p.ID, &p.OwnerID, &p.Subdomain, &p.Status, &p.ProjectType, &p.SourceType,
		&p.StoragePath, &p.FileSizeBytes, &p.RejectionReason,
		&p.IsPublic, &p.ScanScore, &p.ScanReport,
		&p.RepoFullName, &p.RepoURL, &p.RepoBranch, &p.RootDir,
		&p.BuildCommand, &p.InstallCommand, &p.StartCommand, &p.OutputDir,
		&p.ContainerPort, &p.RuntimePort, &p.RuntimeContainerID,
		&p.RuntimeStatus, &p.AutoDeploy, &p.HasWebhookSecret,
		&p.WebhookID, &p.SPAFallback, &p.ActiveDeploymentID, &p.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("scanning project detail row: %w", err)
	}
	return &p, nil
}

// CountProjectsByOwner counts active/existing projects belonging to a user for quota checks.
func (d *DB) CountProjectsByOwner(ownerID int64) (int, error) {
	var count int
	err := d.conn.QueryRow(`SELECT COUNT(*) FROM projects WHERE owner_id = ?`, ownerID).Scan(&count)
	return count, err
}

// UpdateProjectSettings updates mutable project configuration fields.
type ProjectSettingsUpdate struct {
	IsPublic       *bool
	RepoBranch     *string
	RootDir        *string
	BuildCommand   *string
	InstallCommand *string
	StartCommand   *string
	OutputDir      *string
	ContainerPort  *int
	AutoDeploy     *bool
	SPAFallback    *bool
}

func (d *DB) UpdateProjectSettings(projectID int64, u ProjectSettingsUpdate) error {
	var sets []string
	var args []any

	if u.IsPublic != nil {
		sets = append(sets, "is_public = ?")
		args = append(args, boolToInt(*u.IsPublic))
	}
	if u.RepoBranch != nil {
		sets = append(sets, "repo_branch = ?")
		args = append(args, strings.TrimSpace(*u.RepoBranch))
	}
	if u.RootDir != nil {
		sets = append(sets, "root_dir = ?")
		args = append(args, strings.TrimSpace(*u.RootDir))
	}
	if u.BuildCommand != nil {
		sets = append(sets, "build_command = ?")
		args = append(args, strings.TrimSpace(*u.BuildCommand))
	}
	if u.InstallCommand != nil {
		sets = append(sets, "install_command = ?")
		args = append(args, strings.TrimSpace(*u.InstallCommand))
	}
	if u.StartCommand != nil {
		sets = append(sets, "start_command = ?")
		args = append(args, strings.TrimSpace(*u.StartCommand))
	}
	if u.OutputDir != nil {
		sets = append(sets, "output_dir = ?")
		args = append(args, strings.TrimSpace(*u.OutputDir))
	}
	if u.ContainerPort != nil && *u.ContainerPort > 0 && *u.ContainerPort <= 65535 {
		sets = append(sets, "container_port = ?")
		args = append(args, *u.ContainerPort)
	}
	if u.AutoDeploy != nil {
		sets = append(sets, "auto_deploy = ?")
		args = append(args, boolToInt(*u.AutoDeploy))
	}
	if u.SPAFallback != nil {
		sets = append(sets, "spa_fallback = ?")
		args = append(args, boolToInt(*u.SPAFallback))
	}

	if len(sets) == 0 {
		return nil
	}
	sets = append(sets, "updated_at = CURRENT_TIMESTAMP")
	args = append(args, projectID)

	query := "UPDATE projects SET " + strings.Join(sets, ", ") + " WHERE id = ?"
	_, err := d.conn.Exec(query, args...)
	return err
}

// SetProjectWebhook stores the encrypted webhook secret and GitHub webhook ID.
func (d *DB) SetProjectWebhook(projectID int64, secretEnc string, webhookID int64) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET webhook_secret_enc = ?, webhook_id = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		secretEnc, webhookID, projectID,
	)
	return err
}

// GetProjectWebhookSecretEnc retrieves the encrypted webhook secret for verification.
func (d *DB) GetProjectWebhookSecretEnc(projectID int64) (string, error) {
	var s string
	err := d.conn.QueryRow(`SELECT COALESCE(webhook_secret_enc,'') FROM projects WHERE id = ?`, projectID).Scan(&s)
	return s, err
}

// SetProjectRuntime updates active container metadata and loopback port.
func (d *DB) SetProjectRuntime(projectID int64, containerID string, hostPort int, status string) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET runtime_container_id = ?, runtime_port = ?, runtime_status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		containerID, hostPort, status, projectID,
	)
	return err
}

// SetProjectActiveRelease atomically points a project at an active deployment & storage path.
func (d *DB) SetProjectActiveRelease(projectID, deploymentID int64, releasePath, status string, fileSize int64, scanScore int, scanReport string) error {
	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE deployments SET is_active = 0 WHERE project_id = ?`, projectID); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`UPDATE deployments SET is_active = 1, status = 'live',
		 release_path = COALESCE(NULLIF(?,''), release_path),
		 file_size_bytes = CASE WHEN ? > 0 THEN ? ELSE file_size_bytes END,
		 scan_score = CASE WHEN ? > 0 THEN ? ELSE scan_score END,
		 scan_report = COALESCE(NULLIF(?,''), scan_report),
		 finished_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND project_id = ?`,
		releasePath, fileSize, fileSize, scanScore, scanScore, scanReport, deploymentID, projectID,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`UPDATE projects SET active_deployment_id = ?, storage_path = ?, status = ?, file_size_bytes = ?, scan_score = ?, scan_report = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		deploymentID, releasePath, status, fileSize, scanScore, scanReport, projectID,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteProjectByOwner allows an owner (or admin) to permanently delete their project regardless of status
// while preserving audit_log rows (setting project_id = NULL) and cleaning dependent tables.
func (d *DB) DeleteProjectForce(projectID int64) error {
	tx, err := d.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE audit_log SET project_id = NULL WHERE project_id = ?`, projectID); err != nil {
		return err
	}
	for _, q := range []string{
		`DELETE FROM pageviews WHERE project_id = ?`,
		`DELETE FROM daily_stats WHERE project_id = ?`,
		`DELETE FROM deployments WHERE project_id = ?`,
		`DELETE FROM project_env_vars WHERE project_id = ?`,
		`DELETE FROM custom_domains WHERE project_id = ?`,
		`DELETE FROM project_services WHERE project_id = ?`,
		`DELETE FROM project_backups WHERE project_id = ?`,
	} {
		_, _ = tx.Exec(q, projectID)
	}
	if _, err := tx.Exec(`DELETE FROM projects WHERE id = ?`, projectID); err != nil {
		return err
	}
	return tx.Commit()
}

var portAllocMu sync.Mutex

// AllocateFreePort chooses the next unused loopback port inside [start, end],
// excluding both live runtime_port and canary_port allocations under a mutex.
func (d *DB) AllocateFreePort(start, end int, exclude int) (int, error) {
	portAllocMu.Lock()
	defer portAllocMu.Unlock()

	used := make(map[int]bool)
	if exclude > 0 {
		used[exclude] = true
	}
	if rows, err := d.conn.Query(`SELECT runtime_port, COALESCE(canary_port, 0) FROM projects WHERE runtime_port > 0 OR COALESCE(canary_port, 0) > 0`); err == nil {
		for rows.Next() {
			var rp, cp int
			if err := rows.Scan(&rp, &cp); err == nil {
				if rp > 0 {
					used[rp] = true
				}
				if cp > 0 {
					used[cp] = true
				}
			}
		}
		rows.Close()
	}
	for port := start; port <= end; port++ {
		if !used[port] {
			return port, nil
		}
	}
	return 0, fmt.Errorf("no free runtime ports available in range %d-%d", start, end)
}

// --- Deployments ---

type Deployment struct {
	ID            int64      `json:"id"`
	ProjectID     int64      `json:"project_id"`
	Source        string     `json:"source"`
	Status        string     `json:"status"`
	CommitSHA     string     `json:"commit_sha,omitempty"`
	CommitMsg     string     `json:"commit_msg,omitempty"`
	Branch        string     `json:"branch,omitempty"`
	ReleasePath   string     `json:"release_path,omitempty"`
	BuildLogs     string     `json:"build_logs,omitempty"`
	ScanScore     int        `json:"scan_score"`
	ScanReport    string     `json:"scan_report,omitempty"`
	FileSizeBytes int64      `json:"file_size_bytes"`
	ErrorMessage  string     `json:"error_message,omitempty"`
	IsActive      bool       `json:"is_active"`
	TriggeredBy   *int64     `json:"triggered_by,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

func (d *DB) CreateDeployment(dep Deployment) (int64, error) {
	res, err := d.conn.Exec(
		`INSERT INTO deployments (project_id, source, status, commit_sha, commit_msg, branch, triggered_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		dep.ProjectID, dep.Source, dep.Status, dep.CommitSHA, dep.CommitMsg, dep.Branch, dep.TriggeredBy,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) UpdateDeploymentStatus(id int64, status, releasePath, errorMsg string, scanScore int, scanReport string, fileSize int64, finish bool) error {
	if finish {
		_, err := d.conn.Exec(
			`UPDATE deployments SET status = ?, release_path = COALESCE(NULLIF(?,''), release_path),
			 error_message = ?, scan_score = ?, scan_report = ?, file_size_bytes = ?, finished_at = CURRENT_TIMESTAMP
			 WHERE id = ?`,
			status, releasePath, errorMsg, scanScore, scanReport, fileSize, id,
		)
		return err
	}
	_, err := d.conn.Exec(
		`UPDATE deployments SET status = ?, release_path = COALESCE(NULLIF(?,''), release_path),
		 error_message = ?, scan_score = ?, scan_report = ?, file_size_bytes = ?
		 WHERE id = ?`,
		status, releasePath, errorMsg, scanScore, scanReport, fileSize, id,
	)
	return err
}

func (d *DB) SetDeploymentLogs(id int64, logs string) error {
	const maxLogBytes = 256 * 1024
	if len(logs) > maxLogBytes {
		logs = logs[len(logs)-maxLogBytes:]
	}
	_, err := d.conn.Exec(`UPDATE deployments SET build_logs = ? WHERE id = ?`, logs, id)
	return err
}

func (d *DB) GetDeployment(id int64) (*Deployment, error) {
	row := d.conn.QueryRow(
		`SELECT id, project_id, source, status, commit_sha, commit_msg, branch, release_path,
		        build_logs, scan_score, scan_report, file_size_bytes, error_message, is_active,
		        triggered_by, created_at, finished_at
		 FROM deployments WHERE id = ?`,
		id,
	)
	var dep Deployment
	err := row.Scan(
		&dep.ID, &dep.ProjectID, &dep.Source, &dep.Status, &dep.CommitSHA, &dep.CommitMsg, &dep.Branch,
		&dep.ReleasePath, &dep.BuildLogs, &dep.ScanScore, &dep.ScanReport, &dep.FileSizeBytes,
		&dep.ErrorMessage, &dep.IsActive, &dep.TriggeredBy, &dep.CreatedAt, &dep.FinishedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &dep, nil
}

func (d *DB) ListDeployments(projectID int64, limit int) ([]Deployment, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := d.conn.Query(
		`SELECT id, project_id, source, status, commit_sha, commit_msg, branch, release_path,
		        '', scan_score, scan_report, file_size_bytes, error_message, is_active,
		        triggered_by, created_at, finished_at
		 FROM deployments WHERE project_id = ? ORDER BY created_at DESC LIMIT ?`,
		projectID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Deployment
	for rows.Next() {
		var dep Deployment
		if err := rows.Scan(
			&dep.ID, &dep.ProjectID, &dep.Source, &dep.Status, &dep.CommitSHA, &dep.CommitMsg, &dep.Branch,
			&dep.ReleasePath, &dep.BuildLogs, &dep.ScanScore, &dep.ScanReport, &dep.FileSizeBytes,
			&dep.ErrorMessage, &dep.IsActive, &dep.TriggeredBy, &dep.CreatedAt, &dep.FinishedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, dep)
	}
	if out == nil {
		out = []Deployment{}
	}
	return out, rows.Err()
}

// --- Environment Variables (Encrypted at Rest) ---

type EnvVarMeta struct {
	ID        int64     `json:"id"`
	Key       string    `json:"key"`
	IsSecret  bool      `json:"is_secret"`
	Scope     string    `json:"scope"`
	UpdatedAt time.Time `json:"updated_at"`
}

type EnvVarEncrypted struct {
	Key      string
	ValueEnc string
	Scope    string
}

// NormalizeEnvScope returns a valid env var scope: "build", "runtime", or "both".
func NormalizeEnvScope(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "build":
		return "build"
	case "runtime":
		return "runtime"
	default:
		return "both"
	}
}

func (d *DB) UpsertEnvVar(projectID int64, key, valueEnc string, isSecret bool) error {
	return d.UpsertEnvVarScoped(projectID, key, valueEnc, isSecret, "both")
}

func (d *DB) UpsertEnvVarScoped(projectID int64, key, valueEnc string, isSecret bool, scope string) error {
	if !ValidEnvKey(key) {
		return fmt.Errorf("invalid environment variable key %q", key)
	}
	normScope := NormalizeEnvScope(scope)
	_, err := d.conn.Exec(
		`INSERT INTO project_env_vars (project_id, key, value_enc, is_secret, scope, updated_at)
		 VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(project_id, key) DO UPDATE SET
		   value_enc = excluded.value_enc,
		   is_secret = excluded.is_secret,
		   scope = excluded.scope,
		   updated_at = CURRENT_TIMESTAMP`,
		projectID, key, valueEnc, boolToInt(isSecret), normScope,
	)
	return err
}

func (d *DB) UpdateEnvVarScope(projectID int64, key, scope string) error {
	if !ValidEnvKey(key) {
		return fmt.Errorf("invalid environment variable key %q", key)
	}
	normScope := NormalizeEnvScope(scope)
	res, err := d.conn.Exec(
		`UPDATE project_env_vars SET scope = ?, updated_at = CURRENT_TIMESTAMP WHERE project_id = ? AND key = ?`,
		normScope, projectID, key,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("env var %q not found", key)
	}
	return nil
}

func (d *DB) ListEnvVarMeta(projectID int64) ([]EnvVarMeta, error) {
	rows, err := d.conn.Query(
		`SELECT id, key, is_secret, COALESCE(scope, 'both'), updated_at FROM project_env_vars WHERE project_id = ? ORDER BY key ASC`,
		projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []EnvVarMeta
	for rows.Next() {
		var e EnvVarMeta
		if err := rows.Scan(&e.ID, &e.Key, &e.IsSecret, &e.Scope, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if out == nil {
		out = []EnvVarMeta{}
	}
	return out, rows.Err()
}

func (d *DB) GetAllEnvVarsEncrypted(projectID int64) ([]EnvVarEncrypted, error) {
	rows, err := d.conn.Query(
		`SELECT key, value_enc, COALESCE(scope, 'both') FROM project_env_vars WHERE project_id = ? ORDER BY key ASC`,
		projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []EnvVarEncrypted
	for rows.Next() {
		var e EnvVarEncrypted
		if err := rows.Scan(&e.Key, &e.ValueEnc, &e.Scope); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (d *DB) DeleteEnvVar(projectID int64, key string) error {
	_, err := d.conn.Exec(`DELETE FROM project_env_vars WHERE project_id = ? AND key = ?`, projectID, key)
	return err
}

func (d *DB) CountEnvVars(projectID int64) (int, error) {
	var n int
	err := d.conn.QueryRow(`SELECT COUNT(*) FROM project_env_vars WHERE project_id = ?`, projectID).Scan(&n)
	return n, err
}

// --- Custom Domains ---

type CustomDomain struct {
	ID                int64      `json:"id"`
	ProjectID         int64      `json:"project_id"`
	Domain            string     `json:"domain"`
	VerificationToken string     `json:"verification_token"`
	Status            string     `json:"status"` // "pending" | "verified"
	VerifiedAt        *time.Time `json:"verified_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
}

func (d *DB) AddCustomDomain(projectID int64, domain string) (*CustomDomain, error) {
	clean := strings.ToLower(strings.TrimSpace(domain))
	if !ValidCustomDomain(clean) {
		return nil, fmt.Errorf("invalid domain hostname: %q", domain)
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(b)

	res, err := d.conn.Exec(
		`INSERT INTO custom_domains (project_id, domain, verification_token, status) VALUES (?, ?, ?, 'pending')`,
		projectID, clean, token,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &CustomDomain{
		ID:                id,
		ProjectID:         projectID,
		Domain:            clean,
		VerificationToken: token,
		Status:            "pending",
		CreatedAt:         time.Now(),
	}, nil
}

func (d *DB) ListCustomDomains(projectID int64) ([]CustomDomain, error) {
	rows, err := d.conn.Query(
		`SELECT id, project_id, domain, verification_token, status, verified_at, created_at
		 FROM custom_domains WHERE project_id = ? ORDER BY created_at DESC`,
		projectID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []CustomDomain
	for rows.Next() {
		var cd CustomDomain
		if err := rows.Scan(&cd.ID, &cd.ProjectID, &cd.Domain, &cd.VerificationToken, &cd.Status, &cd.VerifiedAt, &cd.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, cd)
	}
	if out == nil {
		out = []CustomDomain{}
	}
	return out, rows.Err()
}

func (d *DB) GetCustomDomain(id int64) (*CustomDomain, error) {
	var cd CustomDomain
	err := d.conn.QueryRow(
		`SELECT id, project_id, domain, verification_token, status, verified_at, created_at FROM custom_domains WHERE id = ?`,
		id,
	).Scan(&cd.ID, &cd.ProjectID, &cd.Domain, &cd.VerificationToken, &cd.Status, &cd.VerifiedAt, &cd.CreatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &cd, nil
}

func (d *DB) MarkCustomDomainVerified(id int64) error {
	_, err := d.conn.Exec(`UPDATE custom_domains SET status = 'verified', verified_at = CURRENT_TIMESTAMP WHERE id = ?`, id)
	return err
}

func (d *DB) DeleteCustomDomain(projectID, domainID int64) (string, error) {
	var domain string
	err := d.conn.QueryRow(`SELECT domain FROM custom_domains WHERE id = ? AND project_id = ?`, domainID, projectID).Scan(&domain)
	if err != nil {
		return "", err
	}
	if _, err := d.conn.Exec(`DELETE FROM custom_domains WHERE id = ? AND project_id = ?`, domainID, projectID); err != nil {
		return "", err
	}
	return domain, nil
}

// --- API Tokens ---

type APIToken struct {
	ID          int64      `json:"id"`
	UserID      int64      `json:"user_id"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"token_prefix"`
	Scopes      string     `json:"scopes"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// CreateAPIToken generates a cryptographically random scoped token (returned once in plaintext)
// and stores only its SHA-256 hash.
func (d *DB) CreateAPIToken(userID int64, name, scopes string, ttl time.Duration) (string, *APIToken, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	rawToken := "gh_live_" + hex.EncodeToString(b)
	prefix := rawToken[:14]
	hash := hashToken(rawToken)

	if strings.TrimSpace(scopes) == "" {
		scopes = "deploy,read"
	}
	var expiresAt *time.Time
	if ttl > 0 {
		t := time.Now().Add(ttl)
		expiresAt = &t
	}
	res, err := d.conn.Exec(
		`INSERT INTO api_tokens (user_id, name, token_prefix, token_hash, scopes, expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
		userID, strings.TrimSpace(name), prefix, hash, scopes, expiresAt,
	)
	if err != nil {
		return "", nil, err
	}
	id, _ := res.LastInsertId()
	return rawToken, &APIToken{
		ID:          id,
		UserID:      userID,
		Name:        strings.TrimSpace(name),
		TokenPrefix: prefix,
		Scopes:      scopes,
		ExpiresAt:   expiresAt,
		CreatedAt:   time.Now(),
	}, nil
}

func (d *DB) ValidateAPIToken(rawToken string) (int64, string, error) {
	if !strings.HasPrefix(rawToken, "gh_live_") {
		return 0, "", ErrInvalidSession
	}
	hash := hashToken(rawToken)
	var userID, tokenID int64
	var scopes string
	var expiresAt sql.NullTime
	err := d.conn.QueryRow(
		`SELECT id, user_id, scopes, expires_at FROM api_tokens WHERE token_hash = ?`,
		hash,
	).Scan(&tokenID, &userID, &scopes, &expiresAt)
	if err != nil {
		return 0, "", ErrInvalidSession
	}
	if expiresAt.Valid && time.Now().After(expiresAt.Time) {
		return 0, "", ErrInvalidSession
	}
	_, _ = d.conn.Exec(`UPDATE api_tokens SET last_used_at = CURRENT_TIMESTAMP WHERE id = ?`, tokenID)
	return userID, scopes, nil
}

func (d *DB) ListAPITokens(userID int64) ([]APIToken, error) {
	rows, err := d.conn.Query(
		`SELECT id, user_id, name, token_prefix, scopes, last_used_at, expires_at, created_at
		 FROM api_tokens WHERE user_id = ? ORDER BY created_at DESC`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []APIToken
	for rows.Next() {
		var t APIToken
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.TokenPrefix, &t.Scopes, &t.LastUsedAt, &t.ExpiresAt, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if out == nil {
		out = []APIToken{}
	}
	return out, rows.Err()
}

func (d *DB) DeleteAPIToken(userID, tokenID int64) error {
	_, err := d.conn.Exec(`DELETE FROM api_tokens WHERE id = ? AND user_id = ?`, tokenID, userID)
	return err
}

// --- GitHub User Connections ---

type GitHubConnection struct {
	Connected bool   `json:"connected"`
	GitHubID  string `json:"github_id,omitempty"`
	Username  string `json:"username,omitempty"`
}

func (d *DB) FindOrCreateGitHubUser(email, githubID, username, displayName, tokenEnc string) (int64, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	if cleanEmail == "" {
		cleanEmail = fmt.Sprintf("%s@users.noreply.github.com", strings.ToLower(username))
	}

	var id int64
	err := d.conn.QueryRow(`SELECT id FROM users WHERE github_id = ?`, githubID).Scan(&id)
	if err == nil {
		_, _ = d.conn.Exec(
			`UPDATE users SET github_username = ?, github_access_token_enc = ? WHERE id = ?`,
			username, tokenEnc, id,
		)
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}

	var existingIsAdmin bool
	var existingGHID sql.NullString
	err = d.conn.QueryRow(`SELECT id, is_admin, github_id FROM users WHERE LOWER(email) = ?`, cleanEmail).Scan(&id, &existingIsAdmin, &existingGHID)
	if err == nil {
		if existingIsAdmin {
			return 0, fmt.Errorf("cannot auto-link GitHub account to privileged admin account")
		}
		if existingGHID.Valid && existingGHID.String != "" && existingGHID.String != githubID {
			return 0, fmt.Errorf("email is already linked to a different GitHub account")
		}
		_, _ = d.conn.Exec(
			`UPDATE users SET github_id = ?, github_username = ?, github_access_token_enc = ?,
			 display_name = CASE WHEN display_name = '' THEN ? ELSE display_name END WHERE id = ?`,
			githubID, username, tokenEnc, displayName, id,
		)
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}

	res, err := d.conn.Exec(
		`INSERT INTO users (email, password_hash, github_id, github_username, github_access_token_enc, display_name, is_admin)
		 VALUES (?, '', ?, ?, ?, ?, 0)`,
		cleanEmail, githubID, username, tokenEnc, displayName,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) LinkGitHubAccount(userID int64, githubID, username, tokenEnc string) error {
	_, err := d.conn.Exec(
		`UPDATE users SET github_id = ?, github_username = ?, github_access_token_enc = ? WHERE id = ?`,
		githubID, username, tokenEnc, userID,
	)
	return err
}

func (d *DB) UnlinkGitHubAccount(userID int64) error {
	_, err := d.conn.Exec(
		`UPDATE users SET github_id = NULL, github_username = '', github_access_token_enc = '' WHERE id = ?`,
		userID,
	)
	return err
}

func (d *DB) GetGitHubConnection(userID int64) (*GitHubConnection, error) {
	var gid sql.NullString
	var username, tok string
	err := d.conn.QueryRow(
		`SELECT github_id, COALESCE(github_username,''), COALESCE(github_access_token_enc,'') FROM users WHERE id = ?`,
		userID,
	).Scan(&gid, &username, &tok)
	if err != nil {
		return nil, err
	}
	return &GitHubConnection{
		Connected: gid.Valid && gid.String != "" && tok != "",
		GitHubID:  gid.String,
		Username:  username,
	}, nil
}

func (d *DB) GetGitHubTokenEnc(userID int64) (string, error) {
	var tok string
	err := d.conn.QueryRow(`SELECT COALESCE(github_access_token_enc,'') FROM users WHERE id = ?`, userID).Scan(&tok)
	return tok, err
}

// --- Audit Logging ---

type AuditLogEntry struct {
	ID        int64     `json:"id"`
	ProjectID *int64    `json:"project_id,omitempty"`
	Action    string    `json:"action"`
	ActorID   *int64    `json:"actor_id,omitempty"`
	Metadata  string    `json:"metadata,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (d *DB) RecordAuditLog(projectID *int64, action string, actorID *int64, metadata string) {
	_, _ = d.conn.Exec(
		`INSERT INTO audit_log (project_id, action, actor_id, metadata) VALUES (?, ?, ?, ?)`,
		projectID, action, actorID, metadata,
	)
}

func (d *DB) ListAuditLogs(limit int) ([]AuditLogEntry, error) {
	if limit <= 0 || limit > 250 {
		limit = 100
	}
	rows, err := d.conn.Query(
		`SELECT id, project_id, action, actor_id, COALESCE(metadata,''), created_at
		 FROM audit_log ORDER BY created_at DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AuditLogEntry
	for rows.Next() {
		var e AuditLogEntry
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.Action, &e.ActorID, &e.Metadata, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if out == nil {
		out = []AuditLogEntry{}
	}
	return out, rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

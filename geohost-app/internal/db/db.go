// Package db provides the data access layer for geohost. Every query
// in this package uses parameterized statements — string concatenation
// into SQL is never acceptable here, even for values that look "safe"
// (like an integer ID), because that discipline is what prevents SQL
// injection bugs from ever being introduced later during refactors.
package db

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	_ "github.com/mattn/go-sqlite3"
)

// subdomainPattern defines the only characters ever allowed in a
// subdomain: lowercase letters, digits, and hyphens, 3-63 characters.
// This mirrors DNS label rules and is enforced BEFORE any subdomain
// value is used in a query or, later, a filesystem path. Reject
// anything that doesn't match — never attempt to sanitize/escape it.
var subdomainPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

var ErrProjectNotPending = fmt.Errorf("project is not in pending status")
var ErrInvalidCredentials = fmt.Errorf("invalid email or password")
var ErrEmailExists = fmt.Errorf("an account with this email already exists")
var ErrInvalidSession = fmt.Errorf("invalid or expired session")
var ErrUnauthorized = fmt.Errorf("unauthorized action")
var ErrNotFound = fmt.Errorf("resource not found")

type DB struct {
	conn *sql.DB
}

// Conn returns the underlying database connection for external modules (e.g. analytics).
func (d *DB) Conn() *sql.DB {
	return d.conn
}

// Open opens the SQLite database at path, enables foreign keys and WAL mode,
// and automatically migrates schema and tables to the latest version.
func Open(path string) (*DB, error) {
	dsn := path + "?_foreign_keys=on&_busy_timeout=5000&_synchronous=NORMAL&_txlock=immediate"
	if !strings.Contains(path, ":memory:") {
		dsn += "&_journal_mode=WAL"
	}
	conn, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	if err := conn.Ping(); err != nil {
		return nil, fmt.Errorf("connecting to database: %w", err)
	}

	// Keep pool bounded so concurrent requests never stampede SQLite's single writer lock
	conn.SetMaxOpenConns(4)
	conn.SetMaxIdleConns(4)
	conn.SetConnMaxLifetime(30 * time.Minute)

	d := &DB{conn: conn}
	if err := d.migrate(); err != nil {
		return nil, fmt.Errorf("running migrations: %w", err)
	}
	return d, nil
}

func (d *DB) Close() error {
	return d.conn.Close()
}

// migrate ensures all tables, columns, and indexes exist.
func (d *DB) migrate() error {
	baseTables := `
	CREATE TABLE IF NOT EXISTS users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		email TEXT UNIQUE NOT NULL,
		password_hash TEXT NOT NULL DEFAULT '',
		google_id TEXT,
		display_name TEXT NOT NULL DEFAULT '',
		is_admin BOOLEAN NOT NULL DEFAULT 0,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS projects (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		owner_id INTEGER REFERENCES users(id),
		subdomain TEXT UNIQUE NOT NULL,
		status TEXT NOT NULL DEFAULT 'pending',
		storage_path TEXT NOT NULL DEFAULT '',
		file_size_bytes INTEGER DEFAULT 0,
		rejection_reason TEXT DEFAULT '',
		reviewed_by INTEGER REFERENCES users(id),
		reviewed_at TIMESTAMP,
		is_public BOOLEAN NOT NULL DEFAULT 1,
		scan_score INTEGER DEFAULT 100,
		scan_report TEXT DEFAULT '',
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS audit_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER REFERENCES projects(id),
		action TEXT NOT NULL,
		actor_id INTEGER REFERENCES users(id),
		metadata TEXT,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS sessions (
		token_hash TEXT PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		expires_at TIMESTAMP NOT NULL
	);

	CREATE TABLE IF NOT EXISTS pageviews (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		visitor_hash TEXT NOT NULL,
		path TEXT NOT NULL DEFAULT '/',
		referrer TEXT NOT NULL DEFAULT '',
		country TEXT NOT NULL DEFAULT 'XX',
		device TEXT NOT NULL DEFAULT 'desktop',
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS daily_stats (
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		date TEXT NOT NULL,
		pageviews INTEGER NOT NULL DEFAULT 0,
		unique_visitors INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (project_id, date)
	);
	`
	if _, err := d.conn.Exec(baseTables); err != nil {
		return fmt.Errorf("executing base schema: %w", err)
	}

	// Incremental column migrations for existing databases
	if err := d.ensureColumn("users", "google_id", "TEXT"); err != nil {
		return err
	}
	if err := d.ensureColumn("users", "display_name", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := d.ensureColumn("users", "github_id", "TEXT"); err != nil {
		return err
	}
	if err := d.ensureColumn("users", "github_username", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := d.ensureColumn("users", "github_access_token_enc", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}

	if err := d.ensureColumn("projects", "is_public", "BOOLEAN NOT NULL DEFAULT 1"); err != nil {
		return err
	}
	if err := d.ensureColumn("projects", "scan_score", "INTEGER DEFAULT 100"); err != nil {
		return err
	}
	if err := d.ensureColumn("projects", "scan_report", "TEXT DEFAULT ''"); err != nil {
		return err
	}
	// v3.0 Platform Columns
	v3ProjectCols := [][2]string{
		{"project_type", "TEXT NOT NULL DEFAULT 'static'"},
		{"source_type", "TEXT NOT NULL DEFAULT 'zip'"},
		{"repo_full_name", "TEXT NOT NULL DEFAULT ''"},
		{"repo_url", "TEXT NOT NULL DEFAULT ''"},
		{"repo_branch", "TEXT NOT NULL DEFAULT 'main'"},
		{"root_dir", "TEXT NOT NULL DEFAULT ''"},
		{"build_command", "TEXT NOT NULL DEFAULT ''"},
		{"install_command", "TEXT NOT NULL DEFAULT ''"},
		{"start_command", "TEXT NOT NULL DEFAULT ''"},
		{"output_dir", "TEXT NOT NULL DEFAULT ''"},
		{"container_port", "INTEGER NOT NULL DEFAULT 3000"},
		{"runtime_port", "INTEGER NOT NULL DEFAULT 0"},
		{"runtime_container_id", "TEXT NOT NULL DEFAULT ''"},
		{"runtime_status", "TEXT NOT NULL DEFAULT 'stopped'"},
		{"auto_deploy", "BOOLEAN NOT NULL DEFAULT 0"},
		{"webhook_secret_enc", "TEXT NOT NULL DEFAULT ''"},
		{"webhook_id", "INTEGER NOT NULL DEFAULT 0"},
		{"spa_fallback", "BOOLEAN NOT NULL DEFAULT 1"},
		{"active_deployment_id", "INTEGER NOT NULL DEFAULT 0"},
		{"updated_at", "TIMESTAMP"},
	}
	for _, col := range v3ProjectCols {
		if err := d.ensureColumn("projects", col[0], col[1]); err != nil {
			return err
		}
	}

	v3Tables := `
	CREATE TABLE IF NOT EXISTS deployments (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		source TEXT NOT NULL DEFAULT 'zip',
		status TEXT NOT NULL DEFAULT 'queued',
		commit_sha TEXT NOT NULL DEFAULT '',
		commit_msg TEXT NOT NULL DEFAULT '',
		branch TEXT NOT NULL DEFAULT '',
		release_path TEXT NOT NULL DEFAULT '',
		build_logs TEXT NOT NULL DEFAULT '',
		scan_score INTEGER NOT NULL DEFAULT 100,
		scan_report TEXT NOT NULL DEFAULT '',
		file_size_bytes INTEGER NOT NULL DEFAULT 0,
		error_message TEXT NOT NULL DEFAULT '',
		is_active BOOLEAN NOT NULL DEFAULT 0,
		triggered_by INTEGER REFERENCES users(id),
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		finished_at TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS project_env_vars (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		key TEXT NOT NULL,
		value_enc TEXT NOT NULL,
		is_secret BOOLEAN NOT NULL DEFAULT 1,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(project_id, key)
	);

	CREATE TABLE IF NOT EXISTS custom_domains (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		domain TEXT UNIQUE NOT NULL,
		verification_token TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'pending',
		verified_at TIMESTAMP,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS api_tokens (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		token_prefix TEXT NOT NULL,
		token_hash TEXT UNIQUE NOT NULL,
		scopes TEXT NOT NULL DEFAULT 'deploy,read',
		last_used_at TIMESTAMP,
		expires_at TIMESTAMP,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	`
	if _, err := d.conn.Exec(v3Tables); err != nil {
		return fmt.Errorf("executing v3 schema: %w", err)
	}

	// v4.0 Systems Edition columns & tables
	v4ProjectCols := [][2]string{
		{"idle_sleep_minutes", "INTEGER NOT NULL DEFAULT 10"},
		{"sleep_mode", "TEXT NOT NULL DEFAULT 'stop'"},
		{"last_request_at", "TIMESTAMP"},
		{"max_requests_per_min", "INTEGER NOT NULL DEFAULT 0"},
		{"max_egress_mb", "INTEGER NOT NULL DEFAULT 0"},
		{"breaker_action", "TEXT NOT NULL DEFAULT 'fallback'"},
		{"breaker_tripped", "BOOLEAN NOT NULL DEFAULT 0"},
		{"breaker_trip_reason", "TEXT NOT NULL DEFAULT ''"},
		{"egress_bytes_total", "INTEGER NOT NULL DEFAULT 0"},
		{"canary_deployment_id", "INTEGER NOT NULL DEFAULT 0"},
		{"canary_container_id", "TEXT NOT NULL DEFAULT ''"},
		{"canary_port", "INTEGER NOT NULL DEFAULT 0"},
		{"canary_weight", "INTEGER NOT NULL DEFAULT 0"},
		{"egress_mode", "TEXT NOT NULL DEFAULT 'open'"},
		{"egress_allowlist", "TEXT NOT NULL DEFAULT ''"},
		{"is_preview", "BOOLEAN NOT NULL DEFAULT 0"},
		{"parent_project_id", "INTEGER NOT NULL DEFAULT 0"},
		{"pr_number", "INTEGER NOT NULL DEFAULT 0"},
		{"detected_env_vars", "TEXT NOT NULL DEFAULT '[]'"},
		{"last_probe", "TEXT NOT NULL DEFAULT ''"},
		{"notify_webhook_enc", "TEXT NOT NULL DEFAULT ''"},
		{"last_receipt", "TEXT NOT NULL DEFAULT ''"},
		{"capture_enabled", "BOOLEAN NOT NULL DEFAULT 0"},
		{"auto_beacon", "BOOLEAN NOT NULL DEFAULT 0"},
		{"geohost_config", "TEXT NOT NULL DEFAULT ''"},
	}
	for _, col := range v4ProjectCols {
		if err := d.ensureColumn("projects", col[0], col[1]); err != nil {
			return err
		}
	}
	if err := d.ensureColumn("project_env_vars", "scope", "TEXT NOT NULL DEFAULT 'both'"); err != nil {
		return err
	}
	if err := d.ensureColumn("deployments", "build_manifest", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := d.ensureColumn("custom_domains", "ssl_status", "TEXT NOT NULL DEFAULT 'none'"); err != nil {
		return err
	}
	if err := d.ensureColumn("custom_domains", "ssl_expires_at", "TIMESTAMP"); err != nil {
		return err
	}
	if err := d.ensureColumn("pageviews", "browser", "TEXT NOT NULL DEFAULT 'Unknown'"); err != nil {
		return err
	}
	if err := d.ensureColumn("pageviews", "os", "TEXT NOT NULL DEFAULT 'Unknown'"); err != nil {
		return err
	}
	v9AnalyticsCols := [][2]string{
		{"traffic_class", "TEXT NOT NULL DEFAULT 'human'"},
		{"bot_name", "TEXT NOT NULL DEFAULT ''"},
		{"bot_score", "INTEGER NOT NULL DEFAULT 0"},
		{"channel", "TEXT NOT NULL DEFAULT 'Direct'"},
		{"utm_source", "TEXT NOT NULL DEFAULT ''"},
		{"utm_medium", "TEXT NOT NULL DEFAULT ''"},
		{"utm_campaign", "TEXT NOT NULL DEFAULT ''"},
		{"locale", "TEXT NOT NULL DEFAULT 'Unknown'"},
	}
	for _, col := range v9AnalyticsCols {
		if err := d.ensureColumn("pageviews", col[0], col[1]); err != nil {
			return err
		}
	}
	if _, err := d.conn.Exec(`
		CREATE TABLE IF NOT EXISTS engagement_events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
			visitor_hash TEXT NOT NULL,
			path TEXT NOT NULL DEFAULT '/',
			duration_sec INTEGER NOT NULL DEFAULT 0,
			scroll_pct INTEGER NOT NULL DEFAULT 0,
			viewport TEXT NOT NULL DEFAULT 'desktop',
			locale TEXT NOT NULL DEFAULT 'Unknown',
			js_verified BOOLEAN NOT NULL DEFAULT 1,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		);
		CREATE INDEX IF NOT EXISTS idx_engagement_proj_time ON engagement_events(project_id, created_at);
		CREATE INDEX IF NOT EXISTS idx_pageviews_class_time ON pageviews(traffic_class, created_at);
	`); err != nil {
		return fmt.Errorf("creating v9 analytics schema: %w", err)
	}

	v4Tables := `
	CREATE TABLE IF NOT EXISTS project_services (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		service_type TEXT NOT NULL,
		container_id TEXT NOT NULL DEFAULT '',
		container_name TEXT NOT NULL DEFAULT '',
		network_name TEXT NOT NULL DEFAULT '',
		db_name TEXT NOT NULL DEFAULT 'app',
		internal_url_enc TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'running',
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(project_id, service_type)
	);

	CREATE TABLE IF NOT EXISTS project_backups (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		deployment_id INTEGER NOT NULL DEFAULT 0,
		service_type TEXT NOT NULL DEFAULT 'postgres',
		file_path TEXT NOT NULL,
		size_bytes INTEGER NOT NULL DEFAULT 0,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS project_crons (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		schedule TEXT NOT NULL,
		path TEXT NOT NULL,
		method TEXT NOT NULL DEFAULT 'GET',
		enabled BOOLEAN NOT NULL DEFAULT 1,
		last_run_at TIMESTAMP,
		last_status INTEGER NOT NULL DEFAULT 0,
		last_latency_ms INTEGER NOT NULL DEFAULT 0,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	`
	if _, err := d.conn.Exec(v4Tables); err != nil {
		return fmt.Errorf("executing v4 schema: %w", err)
	}
	if err := d.ensureColumn("project_backups", "deployment_id", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}

	indexes := `
	CREATE UNIQUE INDEX IF NOT EXISTS idx_users_google_id ON users(google_id) WHERE google_id IS NOT NULL AND google_id != '';
	CREATE UNIQUE INDEX IF NOT EXISTS idx_users_github_id ON users(github_id) WHERE github_id IS NOT NULL AND github_id != '';
	CREATE INDEX IF NOT EXISTS idx_projects_owner ON projects(owner_id);
	CREATE INDEX IF NOT EXISTS idx_projects_status ON projects(status);
	CREATE INDEX IF NOT EXISTS idx_projects_is_public ON projects(is_public);
	CREATE INDEX IF NOT EXISTS idx_projects_repo ON projects(repo_full_name) WHERE repo_full_name != '';
	CREATE INDEX IF NOT EXISTS idx_deployments_project ON deployments(project_id, created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_custom_domains_project ON custom_domains(project_id);
	CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON api_tokens(user_id);
	CREATE INDEX IF NOT EXISTS idx_audit_log_time ON audit_log(created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_pv_proj_time ON pageviews(project_id, created_at);
	`
	if _, err := d.conn.Exec(indexes); err != nil {
		return fmt.Errorf("executing indexes: %w", err)
	}

	if _, err := d.ApplyMigrations(AllMigrations()); err != nil {
		return fmt.Errorf("applying versioned migrations: %w", err)
	}

	return nil
}

func (d *DB) ensureColumn(table, column, colType string) error {
	rows, err := d.conn.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return fmt.Errorf("querying pragma table_info for %s: %w", table, err)
	}
	defer rows.Close()

	hasCol := false
	for rows.Next() {
		var cid int
		var name, cType string
		var notNull, pk int
		var dfltValue sql.NullString
		if err := rows.Scan(&cid, &name, &cType, &notNull, &dfltValue, &pk); err != nil {
			return err
		}
		if strings.EqualFold(name, column) {
			hasCol = true
			break
		}
	}
	if !hasCol {
		alter := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s;", table, column, colType)
		if _, err := d.conn.Exec(alter); err != nil {
			return fmt.Errorf("adding column %s to %s: %w", column, table, err)
		}
	}
	return nil
}

// ValidSubdomain reports whether s is a syntactically valid subdomain.
func ValidSubdomain(s string) bool {
	return subdomainPattern.MatchString(s)
}

type ResolvedProject struct {
	ID     int64
	Status string
}

// GetProjectBySubdomain looks up a project by its subdomain.
func (d *DB) GetProjectBySubdomain(subdomain string) (*ResolvedProject, error) {
	if !ValidSubdomain(subdomain) {
		return nil, fmt.Errorf("invalid subdomain format: %q", subdomain)
	}

	row := d.conn.QueryRow(`SELECT id, status FROM projects WHERE subdomain = ?`, subdomain)
	var p ResolvedProject
	if err := row.Scan(&p.ID, &p.Status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("querying project by subdomain: %w", err)
	}
	return &p, nil
}

// CreatePendingProject inserts a new project row with status 'pending'.
func (d *DB) CreatePendingProject(subdomain string, ownerID *int64, scanScore int, scanReport string) (int64, error) {
	if !ValidSubdomain(subdomain) {
		return 0, fmt.Errorf("invalid subdomain format: %q", subdomain)
	}
	res, err := d.conn.Exec(
		`INSERT INTO projects (owner_id, subdomain, status, storage_path, scan_score, scan_report, is_public) 
		 VALUES (?, ?, 'pending', '', ?, ?, 1)`,
		ownerID, subdomain, scanScore, scanReport,
	)
	if err != nil {
		return 0, fmt.Errorf("inserting project: %w", err)
	}
	return res.LastInsertId()
}

// AutoApproveProject sets a project's status to 'approved' if it was pending.
func (d *DB) AutoApproveProject(projectID int64) error {
	res, err := d.conn.Exec(
		`UPDATE projects SET status = 'approved', reviewed_at = CURRENT_TIMESTAMP WHERE id = ? AND status = 'pending'`,
		projectID,
	)
	if err != nil {
		return fmt.Errorf("auto-approving project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return ErrProjectNotPending
	}
	return nil
}

// MarkProjectRejected sets a project's status to 'rejected' with reason.
func (d *DB) MarkProjectRejected(projectID int64, reason string) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET status = 'rejected', rejection_reason = ?, reviewed_at = CURRENT_TIMESTAMP WHERE id = ?`,
		reason, projectID,
	)
	if err != nil {
		return fmt.Errorf("marking project rejected: %w", err)
	}
	return nil
}

// ApproveProject transitions status from 'pending' to 'approved'.
func (d *DB) ApproveProject(projectID int64) error {
	res, err := d.conn.Exec(
		`UPDATE projects SET status = 'approved', reviewed_at = CURRENT_TIMESTAMP WHERE id = ? AND status = 'pending'`,
		projectID,
	)
	if err != nil {
		return fmt.Errorf("approving project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking approve result: %w", err)
	}
	if n == 0 {
		return ErrProjectNotPending
	}
	return nil
}

// RejectProject sets a pending project's status to 'rejected'.
func (d *DB) RejectProject(projectID int64, reason string) error {
	res, err := d.conn.Exec(
		`UPDATE projects SET status = 'rejected', rejection_reason = ?, reviewed_at = CURRENT_TIMESTAMP WHERE id = ? AND status = 'pending'`,
		reason, projectID,
	)
	if err != nil {
		return fmt.Errorf("rejecting project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking reject result: %w", err)
	}
	if n == 0 {
		return ErrProjectNotPending
	}
	return nil
}

// SuspendProject transitions an approved project to 'suspended'.
func (d *DB) SuspendProject(projectID int64) error {
	res, err := d.conn.Exec(
		`UPDATE projects SET status = 'suspended', reviewed_at = CURRENT_TIMESTAMP WHERE id = ? AND status = 'approved'`,
		projectID,
	)
	if err != nil {
		return fmt.Errorf("suspending project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return fmt.Errorf("project is not in approved status")
	}
	return nil
}

// UnsuspendProject transitions a suspended project back to 'approved'.
func (d *DB) UnsuspendProject(projectID int64) error {
	res, err := d.conn.Exec(
		`UPDATE projects SET status = 'approved', reviewed_at = CURRENT_TIMESTAMP WHERE id = ? AND status = 'suspended'`,
		projectID,
	)
	if err != nil {
		return fmt.Errorf("unsuspending project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return fmt.Errorf("project is not in suspended status")
	}
	return nil
}

// RejectApprovedProject allows an admin to reject a project that was previously approved or suspended.
func (d *DB) RejectApprovedProject(projectID int64, reason string) error {
	res, err := d.conn.Exec(
		`UPDATE projects SET status = 'rejected', rejection_reason = ?, reviewed_at = CURRENT_TIMESTAMP WHERE id = ? AND status IN ('approved', 'suspended')`,
		reason, projectID,
	)
	if err != nil {
		return fmt.Errorf("rejecting approved project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return fmt.Errorf("project is not approved or suspended")
	}
	return nil
}

// DeleteProject permanently removes a rejected or suspended project from the database
// while detaching (preserving) its security audit_log entries so FK constraints never fail.
func (d *DB) DeleteProject(projectID int64) error {
	tx, err := d.conn.Begin()
	if err != nil {
		return fmt.Errorf("starting delete transaction: %w", err)
	}
	defer tx.Rollback()

	var status string
	if err := tx.QueryRow(`SELECT status FROM projects WHERE id = ?`, projectID).Scan(&status); err != nil {
		return fmt.Errorf("only rejected or suspended projects can be deleted")
	}
	if status != "rejected" && status != "suspended" {
		return fmt.Errorf("only rejected or suspended projects can be deleted")
	}

	// Preserve audit trail while releasing FK reference before deleting project
	if _, err := tx.Exec(`UPDATE audit_log SET project_id = NULL WHERE project_id = ?`, projectID); err != nil {
		return fmt.Errorf("detaching audit log rows: %w", err)
	}

	// Remove dependent records explicitly in case legacy DB tables lacked ON DELETE CASCADE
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

	res, err := tx.Exec(`DELETE FROM projects WHERE id = ? AND status IN ('rejected', 'suspended')`, projectID)
	if err != nil {
		return fmt.Errorf("deleting project: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return fmt.Errorf("only rejected or suspended projects can be deleted")
	}
	return tx.Commit()
}

// GetProject fetches a project by ID regardless of status.
func (d *DB) GetProject(projectID int64) (*ResolvedProject, error) {
	row := d.conn.QueryRow(`SELECT id, status FROM projects WHERE id = ?`, projectID)
	var p ResolvedProject
	if err := row.Scan(&p.ID, &p.Status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("querying project by id: %w", err)
	}
	return &p, nil
}

// ProjectSummary represents a project record for views and dashboards.
type ProjectSummary struct {
	ID                 int64     `json:"id"`
	OwnerID            *int64    `json:"owner_id,omitempty"`
	Subdomain          string    `json:"subdomain"`
	Status             string    `json:"status"`
	CreatedAt          time.Time `json:"created_at"`
	RejectionReason    string    `json:"rejection_reason,omitempty"`
	IsPublic           bool      `json:"is_public"`
	ScanScore          int       `json:"scan_score"`
	ScanReport         string    `json:"scan_report,omitempty"`
	ProjectType        string    `json:"project_type"`
	StoragePath        string    `json:"storage_path,omitempty"`
	RuntimeContainerID string    `json:"runtime_container_id,omitempty"`
	RuntimePort        int       `json:"runtime_port"`
	ContainerPort      int       `json:"container_port"`
	RuntimeStatus      string    `json:"runtime_status,omitempty"`
}

// GetProjectByID fetches a single project's summary by ID.
func (d *DB) GetProjectByID(projectID int64) (*ProjectSummary, error) {
	row := d.conn.QueryRow(
		`SELECT id, owner_id, subdomain, status, created_at, COALESCE(rejection_reason, ''), is_public, scan_score, COALESCE(scan_report, ''),
		        COALESCE(project_type, 'static'), COALESCE(storage_path, ''), COALESCE(runtime_container_id, ''),
		        COALESCE(runtime_port, 0), COALESCE(container_port, 3000), COALESCE(runtime_status, '')
		 FROM projects WHERE id = ?`,
		projectID,
	)
	var p ProjectSummary
	if err := row.Scan(&p.ID, &p.OwnerID, &p.Subdomain, &p.Status, &p.CreatedAt, &p.RejectionReason, &p.IsPublic, &p.ScanScore, &p.ScanReport,
		&p.ProjectType, &p.StoragePath, &p.RuntimeContainerID, &p.RuntimePort, &p.ContainerPort, &p.RuntimeStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("querying project by id: %w", err)
	}
	return &p, nil
}

// ListProjectsByStatus returns projects with the given status.
func (d *DB) ListProjectsByStatus(status string) ([]ProjectSummary, error) {
	switch status {
	case "pending", "approved", "rejected", "suspended":
		// allowed
	default:
		return nil, fmt.Errorf("invalid status filter: %q", status)
	}

	rows, err := d.conn.Query(
		`SELECT id, owner_id, subdomain, status, created_at, COALESCE(rejection_reason, ''), is_public, scan_score, COALESCE(scan_report, ''),
		        COALESCE(project_type, 'static'), COALESCE(storage_path, ''), COALESCE(runtime_container_id, ''),
		        COALESCE(runtime_port, 0), COALESCE(container_port, 3000), COALESCE(runtime_status, '')
		 FROM projects WHERE status = ? ORDER BY created_at ASC`,
		status,
	)
	if err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	defer rows.Close()

	var out []ProjectSummary
	for rows.Next() {
		var p ProjectSummary
		if err := rows.Scan(&p.ID, &p.OwnerID, &p.Subdomain, &p.Status, &p.CreatedAt, &p.RejectionReason, &p.IsPublic, &p.ScanScore, &p.ScanReport,
			&p.ProjectType, &p.StoragePath, &p.RuntimeContainerID, &p.RuntimePort, &p.ContainerPort, &p.RuntimeStatus); err != nil {
			return nil, fmt.Errorf("scanning project row: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating project rows: %w", err)
	}
	if out == nil {
		out = []ProjectSummary{}
	}
	return out, nil
}

// GetProjectsByOwner returns all projects owned by a specific user.
func (d *DB) GetProjectsByOwner(ownerID int64) ([]ProjectSummary, error) {
	rows, err := d.conn.Query(
		`SELECT id, owner_id, subdomain, status, created_at, COALESCE(rejection_reason, ''), is_public, scan_score, COALESCE(scan_report, '') 
		 FROM projects WHERE owner_id = ? ORDER BY created_at DESC`,
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("querying user projects: %w", err)
	}
	defer rows.Close()

	var out []ProjectSummary
	for rows.Next() {
		var p ProjectSummary
		if err := rows.Scan(&p.ID, &p.OwnerID, &p.Subdomain, &p.Status, &p.CreatedAt, &p.RejectionReason, &p.IsPublic, &p.ScanScore, &p.ScanReport); err != nil {
			return nil, fmt.Errorf("scanning user project: %w", err)
		}
		out = append(out, p)
	}
	if out == nil {
		out = []ProjectSummary{}
	}
	return out, nil
}

// ListPublicProjects returns all approved projects that have is_public = 1.
func (d *DB) ListPublicProjects() ([]ProjectSummary, error) {
	rows, err := d.conn.Query(
		`SELECT id, owner_id, subdomain, status, created_at, COALESCE(rejection_reason, ''), is_public, scan_score, COALESCE(scan_report, '') 
		 FROM projects WHERE status = 'approved' AND is_public = 1 ORDER BY created_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("querying public projects: %w", err)
	}
	defer rows.Close()

	var out []ProjectSummary
	for rows.Next() {
		var p ProjectSummary
		if err := rows.Scan(&p.ID, &p.OwnerID, &p.Subdomain, &p.Status, &p.CreatedAt, &p.RejectionReason, &p.IsPublic, &p.ScanScore, &p.ScanReport); err != nil {
			return nil, fmt.Errorf("scanning public project: %w", err)
		}
		out = append(out, p)
	}
	if out == nil {
		out = []ProjectSummary{}
	}
	return out, nil
}

// SetProjectVisibility toggles the is_public flag for a project owned by ownerID.
func (d *DB) SetProjectVisibility(projectID int64, ownerID int64, isPublic bool) error {
	pubVal := 0
	if isPublic {
		pubVal = 1
	}
	res, err := d.conn.Exec(
		`UPDATE projects SET is_public = ? WHERE id = ? AND owner_id = ?`,
		pubVal, projectID, ownerID,
	)
	if err != nil {
		return fmt.Errorf("updating visibility: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return fmt.Errorf("project not found or not owned by user")
	}
	return nil
}

// IsProjectOwnerOrAdmin checks if a user is the owner of a project or an administrator.
func (d *DB) IsProjectOwnerOrAdmin(projectID int64, userID int64) (bool, error) {
	// First check if user is admin
	var isAdmin bool
	err := d.conn.QueryRow(`SELECT is_admin FROM users WHERE id = ?`, userID).Scan(&isAdmin)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrUnauthorized
		}
		return false, err
	}
	if isAdmin {
		return true, nil
	}

	// Check if user is owner
	var ownerID sql.NullInt64
	err = d.conn.QueryRow(`SELECT owner_id FROM projects WHERE id = ?`, projectID).Scan(&ownerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	if ownerID.Valid && ownerID.Int64 == userID {
		return true, nil
	}

	return false, nil
}

// User represents an authenticated platform user.
type User struct {
	ID          int64     `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	GoogleID    string    `json:"google_id,omitempty"`
	IsAdmin     bool      `json:"is_admin"`
	CreatedAt   time.Time `json:"created_at"`
}

// GetUserByID fetches user details by ID.
func (d *DB) GetUserByID(id int64) (*User, error) {
	row := d.conn.QueryRow(
		`SELECT id, email, display_name, COALESCE(google_id, ''), is_admin, created_at FROM users WHERE id = ?`,
		id,
	)
	var u User
	if err := row.Scan(&u.ID, &u.Email, &u.DisplayName, &u.GoogleID, &u.IsAdmin, &u.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("querying user by id: %w", err)
	}
	return &u, nil
}

// FindOrCreateGoogleUser finds a user by google_id or email, or creates a new one.
func (d *DB) FindOrCreateGoogleUser(email, googleID, displayName string) (int64, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))

	// 1. Check if user with this google_id exists
	var id int64
	err := d.conn.QueryRow(`SELECT id FROM users WHERE google_id = ?`, googleID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("querying user by google_id: %w", err)
	}

	// 2. Check if user with this email exists (refuse silent auto-link onto admin or already-linked accounts)
	var existingIsAdmin bool
	var existingGoogleID sql.NullString
	err = d.conn.QueryRow(`SELECT id, is_admin, google_id FROM users WHERE LOWER(email) = ?`, cleanEmail).Scan(&id, &existingIsAdmin, &existingGoogleID)
	if err == nil {
		if existingIsAdmin {
			return 0, fmt.Errorf("cannot auto-link Google account to privileged admin account")
		}
		if existingGoogleID.Valid && existingGoogleID.String != "" && existingGoogleID.String != googleID {
			return 0, fmt.Errorf("email is already linked to a different Google account")
		}
		_, _ = d.conn.Exec(`UPDATE users SET google_id = ?, display_name = CASE WHEN display_name = '' THEN ? ELSE display_name END WHERE id = ?`, googleID, displayName, id)
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("querying user by email: %w", err)
	}

	// 3. Auto-register new user
	res, err := d.conn.Exec(
		`INSERT INTO users (email, password_hash, google_id, display_name, is_admin) VALUES (?, '', ?, ?, 0)`,
		cleanEmail, googleID, displayName,
	)
	if err != nil {
		return 0, fmt.Errorf("inserting new google user: %w", err)
	}
	return res.LastInsertId()
}

// CreatePasswordUser registers a new standard (non-admin) user with a bcrypt-hashed password.
func (d *DB) CreatePasswordUser(email, password, displayName string) (int64, error) {
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(cleanEmail, "@") || !strings.Contains(cleanEmail, ".") || len(cleanEmail) < 5 {
		return 0, fmt.Errorf("please enter a valid email address")
	}
	if len(password) < 8 {
		return 0, fmt.Errorf("password must be at least 8 characters long")
	}
	var existing int64
	err := d.conn.QueryRow(`SELECT id FROM users WHERE LOWER(email) = ?`, cleanEmail).Scan(&existing)
	if err == nil {
		return 0, ErrEmailExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("checking existing user: %w", err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return 0, fmt.Errorf("hashing password: %w", err)
	}
	name := strings.TrimSpace(displayName)
	if name == "" {
		if at := strings.Index(cleanEmail, "@"); at > 0 {
			name = cleanEmail[:at]
		}
	}
	res, err := d.conn.Exec(
		`INSERT INTO users (email, password_hash, display_name, is_admin) VALUES (?, ?, ?, 0)`,
		cleanEmail, string(hash), name,
	)
	if err != nil {
		return 0, fmt.Errorf("creating user: %w", err)
	}
	return res.LastInsertId()
}

// AuthUser verifies email+password against the stored bcrypt hash for any user
// (standard users and admins). Use AuthAdmin for admin-only login gates.
func (d *DB) AuthUser(email, password string) (int64, error) {
	return d.authUserInternal(email, password, false)
}

// AuthAdmin verifies email+password and requires is_admin = 1.
func (d *DB) AuthAdmin(email, password string) (int64, error) {
	return d.authUserInternal(email, password, true)
}

func (d *DB) authUserInternal(email, password string, adminOnly bool) (int64, error) {
	query := `SELECT id, password_hash FROM users WHERE LOWER(email) = LOWER(?)`
	if adminOnly {
		query += ` AND is_admin = 1`
	}
	row := d.conn.QueryRow(query, email)
	var id int64
	var hash string
	if err := row.Scan(&id, &hash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrInvalidCredentials
		}
		return 0, fmt.Errorf("querying user: %w", err)
	}
	if hash == "" {
		// OAuth-only account without password
		return 0, ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return 0, ErrInvalidCredentials
	}
	return id, nil
}

// CreateSession generates a new random session token.
func (d *DB) CreateSession(userID int64, ttl time.Duration) (string, error) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("generating session token: %w", err)
	}
	token := hex.EncodeToString(tokenBytes)
	tokenHash := hashToken(token)

	_, err := d.conn.Exec(
		`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, time.Now().Add(ttl),
	)
	if err != nil {
		return "", fmt.Errorf("storing session: %w", err)
	}
	return token, nil
}

// ValidateSession checks a raw token from a client cookie against stored sessions.
func (d *DB) ValidateSession(token string) (int64, error) {
	tokenHash := hashToken(token)
	row := d.conn.QueryRow(
		`SELECT user_id, expires_at FROM sessions WHERE token_hash = ?`,
		tokenHash,
	)
	var userID int64
	var expiresAt time.Time
	if err := row.Scan(&userID, &expiresAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrInvalidSession
		}
		return 0, fmt.Errorf("querying session: %w", err)
	}
	if time.Now().After(expiresAt) {
		return 0, ErrInvalidSession
	}
	return userID, nil
}

// DeleteSession removes a session (logout).
func (d *DB) DeleteSession(token string) error {
	_, err := d.conn.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hashToken(token))
	return err
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

package db

import (
	"database/sql"
	"fmt"
	"time"
)

// AlertHistoryRecord persists fired/resolved alert events across restarts.
type AlertHistoryRecord struct {
	ID        int64     `json:"id"`
	AlertKey  string    `json:"key"`
	Severity  string    `json:"severity"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail"`
	Delivered bool      `json:"delivered"`
	LastError string    `json:"last_error,omitempty"`
	Resolved  bool      `json:"resolved"`
	CreatedAt time.Time `json:"created_at"`
}

// OpsEventRecord stores operational diagnostics (flight recorder, drift reconciler, doctor).
type OpsEventRecord struct {
	ID        int64     `json:"id"`
	Category  string    `json:"category"`
	ProjectID *int64    `json:"project_id,omitempty"`
	Severity  string    `json:"severity"`
	Summary   string    `json:"summary"`
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

// StatusSample stores a periodic platform health sample for 30/90-day uptime bars.
type StatusSample struct {
	ID        int64     `json:"id"`
	Status    string    `json:"status"`
	DBOK      bool      `json:"db_ok"`
	DockerOK  bool      `json:"docker_ok"`
	LatencyMS int64     `json:"latency_ms"`
	CheckedAt time.Time `json:"checked_at"`
}

// DailyUptime aggregates status_samples into one bar per UTC calendar day.
type DailyUptime struct {
	Date      string  `json:"date"`
	Total     int     `json:"total"`
	OK        int     `json:"ok"`
	Degraded  int     `json:"degraded"`
	UptimePct float64 `json:"uptime_pct"`
}

// StatusIncident represents an admin-published incident or maintenance notice.
type StatusIncident struct {
	ID         int64      `json:"id"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	Severity   string     `json:"severity"`
	Status     string     `json:"status"`
	StartedAt  time.Time  `json:"started_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

func (d *DB) RecordAlertHistory(r AlertHistoryRecord) error {
	_, err := d.conn.Exec(
		`INSERT INTO alert_history (alert_key, severity, title, detail, delivered, last_error, resolved)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		r.AlertKey, r.Severity, r.Title, r.Detail, r.Delivered, r.LastError, r.Resolved,
	)
	return err
}

func (d *DB) ListAlertHistory(limit int) ([]AlertHistoryRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.conn.Query(
		`SELECT id, alert_key, severity, title, detail, delivered, last_error, resolved, created_at
		 FROM alert_history ORDER BY id DESC LIMIT ?`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AlertHistoryRecord, 0)
	for rows.Next() {
		var r AlertHistoryRecord
		if err := rows.Scan(&r.ID, &r.AlertKey, &r.Severity, &r.Title, &r.Detail, &r.Delivered, &r.LastError, &r.Resolved, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) RecordOpsEvent(category string, projectID *int64, severity, summary, detail string) error {
	if severity == "" {
		severity = "info"
	}
	_, err := d.conn.Exec(
		`INSERT INTO ops_events (category, project_id, severity, summary, detail) VALUES (?, ?, ?, ?, ?)`,
		category, projectID, severity, summary, detail,
	)
	return err
}

func (d *DB) ListOpsEvents(category string, limit int) ([]OpsEventRecord, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var rows *sql.Rows
	var err error
	if category != "" {
		rows, err = d.conn.Query(
			`SELECT id, category, project_id, severity, summary, detail, created_at
			 FROM ops_events WHERE category = ? ORDER BY id DESC LIMIT ?`, category, limit,
		)
	} else {
		rows, err = d.conn.Query(
			`SELECT id, category, project_id, severity, summary, detail, created_at
			 FROM ops_events ORDER BY id DESC LIMIT ?`, limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]OpsEventRecord, 0)
	for rows.Next() {
		var r OpsEventRecord
		var pid sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Category, &pid, &r.Severity, &r.Summary, &r.Detail, &r.CreatedAt); err != nil {
			return nil, err
		}
		if pid.Valid {
			v := pid.Int64
			r.ProjectID = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) RecordStatusSample(status string, dbOK, dockerOK bool, latencyMS int64) error {
	_, err := d.conn.Exec(
		`INSERT INTO status_samples (status, db_ok, docker_ok, latency_ms) VALUES (?, ?, ?, ?)`,
		status, dbOK, dockerOK, latencyMS,
	)
	return err
}

// GetDailyUptime returns up to `days` daily rollup bars (oldest to newest).
func (d *DB) GetDailyUptime(days int) ([]DailyUptime, error) {
	if days <= 0 || days > 180 {
		days = 90
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02 00:00:00")
	rows, err := d.conn.Query(
		`SELECT strftime('%Y-%m-%d', checked_at) AS d,
		        COUNT(*),
		        SUM(CASE WHEN status = 'operational' THEN 1 ELSE 0 END),
		        SUM(CASE WHEN status != 'operational' THEN 1 ELSE 0 END)
		 FROM status_samples
		 WHERE checked_at >= ?
		 GROUP BY d
		 ORDER BY d ASC`, cutoff,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DailyUptime, 0)
	for rows.Next() {
		var item DailyUptime
		if err := rows.Scan(&item.Date, &item.Total, &item.OK, &item.Degraded); err != nil {
			return nil, err
		}
		if item.Total > 0 {
			item.UptimePct = float64(item.OK) * 100.0 / float64(item.Total)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (d *DB) CreateStatusIncident(title, body, severity, status string) (int64, error) {
	if title == "" {
		return 0, fmt.Errorf("incident title required")
	}
	if severity == "" {
		severity = "minor"
	}
	if status == "" {
		status = "investigating"
	}
	res, err := d.conn.Exec(
		`INSERT INTO status_incidents (title, body, severity, status) VALUES (?, ?, ?, ?)`,
		title, body, severity, status,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) UpdateStatusIncident(id int64, status, body string) error {
	var resolvedAt any
	if status == "resolved" || status == "completed" {
		resolvedAt = time.Now().UTC()
	}
	res, err := d.conn.Exec(
		`UPDATE status_incidents SET status = ?, body = CASE WHEN ? != '' THEN ? ELSE body END,
		 resolved_at = COALESCE(?, resolved_at) WHERE id = ?`,
		status, body, body, resolvedAt, id,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) ListStatusIncidents(limit int) ([]StatusIncident, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := d.conn.Query(
		`SELECT id, title, body, severity, status, started_at, resolved_at, created_at
		 FROM status_incidents ORDER BY id DESC LIMIT ?`, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]StatusIncident, 0)
	for rows.Next() {
		var inc StatusIncident
		var resolved sql.NullTime
		if err := rows.Scan(&inc.ID, &inc.Title, &inc.Body, &inc.Severity, &inc.Status, &inc.StartedAt, &resolved, &inc.CreatedAt); err != nil {
			return nil, err
		}
		if resolved.Valid {
			t := resolved.Time
			inc.ResolvedAt = &t
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

func (d *DB) SaveProjectSLSAProvenance(projectID int64, jsonStr string) error {
	_, err := d.conn.Exec(
		`UPDATE projects SET slsa_provenance = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		jsonStr, projectID,
	)
	return err
}

func (d *DB) GetProjectSLSAProvenance(projectID int64) (string, error) {
	var raw string
	err := d.conn.QueryRow(`SELECT COALESCE(slsa_provenance, '') FROM projects WHERE id = ?`, projectID).Scan(&raw)
	return raw, err
}

// AuditLogDetail extends AuditLogEntry with resolved subdomain & actor email for admin filtering.
type AuditLogDetail struct {
	AuditLogEntry
	Subdomain  string `json:"subdomain,omitempty"`
	ActorEmail string `json:"actor_email,omitempty"`
}

// ListAuditLogsFiltered supports search, action prefix filter, and pagination for Admin Console.
func (d *DB) ListAuditLogsFiltered(query, action string, limit, offset int) ([]AuditLogDetail, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := "WHERE 1=1"
	args := make([]any, 0, 4)
	if query != "" {
		where += " AND (a.action LIKE ? OR COALESCE(a.metadata,'') LIKE ? OR COALESCE(p.subdomain,'') LIKE ? OR COALESCE(u.email,'') LIKE ?)"
		pat := "%" + query + "%"
		args = append(args, pat, pat, pat, pat)
	}
	if action != "" {
		where += " AND a.action LIKE ?"
		args = append(args, action+"%")
	}
	var total int
	countSQL := `SELECT COUNT(*) FROM audit_log a LEFT JOIN projects p ON p.id = a.project_id LEFT JOIN users u ON u.id = a.actor_id ` + where
	if err := d.conn.QueryRow(countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	qSQL := `SELECT a.id, a.project_id, COALESCE(p.subdomain,''), a.action, a.actor_id, COALESCE(u.email,''), COALESCE(a.metadata,''), a.created_at
		FROM audit_log a
		LEFT JOIN projects p ON p.id = a.project_id
		LEFT JOIN users u ON u.id = a.actor_id ` + where + ` ORDER BY a.id DESC LIMIT ? OFFSET ?`
	qArgs := append(append([]any{}, args...), limit, offset)
	rows, err := d.conn.Query(qSQL, qArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]AuditLogDetail, 0)
	for rows.Next() {
		var e AuditLogDetail
		var pid, aid sql.NullInt64
		if err := rows.Scan(&e.ID, &pid, &e.Subdomain, &e.Action, &aid, &e.ActorEmail, &e.Metadata, &e.CreatedAt); err != nil {
			return nil, 0, err
		}
		if pid.Valid {
			v := pid.Int64
			e.ProjectID = &v
		}
		if aid.Valid {
			v := aid.Int64
			e.ActorID = &v
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

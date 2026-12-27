package db

import (
	"path/filepath"
	"testing"
)

func TestRunRetentionPrune(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer d.Close()

	// Seed a user + project directly
	uRes, err := d.conn.Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('ret@example.com', 'hash', 0)`)
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	uid, _ := uRes.LastInsertId()
	pRes, err := d.conn.Exec(`INSERT INTO projects (owner_id, subdomain, status, is_public) VALUES (?, 'retapp', 'approved', 1)`, uid)
	if err != nil {
		t.Fatalf("seed project: %v", err)
	}
	pid, _ := pRes.LastInsertId()

	// Insert 1 expired session + 1 valid session
	if _, err := d.conn.Exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('expired', ?, datetime('now', '-2 days'))`, uid); err != nil {
		t.Fatalf("seed expired session: %v", err)
	}
	if _, err := d.conn.Exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('fresh', ?, datetime('now', '+2 days'))`, uid); err != nil {
		t.Fatalf("seed fresh session: %v", err)
	}

	// Insert 1 old pageview + 1 fresh pageview
	if _, err := d.conn.Exec(`INSERT INTO pageviews (project_id, visitor_hash, path, created_at) VALUES (?, 'v1', '/', datetime('now', '-200 days'))`, pid); err != nil {
		t.Fatalf("seed old pageview: %v", err)
	}
	if _, err := d.conn.Exec(`INSERT INTO pageviews (project_id, visitor_hash, path, created_at) VALUES (?, 'v2', '/', datetime('now'))`, pid); err != nil {
		t.Fatalf("seed fresh pageview: %v", err)
	}

	// Insert 1 old engagement + 1 fresh engagement
	if _, err := d.conn.Exec(`INSERT INTO engagement_events (project_id, visitor_hash, path, duration_sec, scroll_pct, created_at) VALUES (?, 'v1', '/', 30, 80, datetime('now', '-200 days'))`, pid); err != nil {
		t.Fatalf("seed old engagement: %v", err)
	}
	if _, err := d.conn.Exec(`INSERT INTO engagement_events (project_id, visitor_hash, path, duration_sec, scroll_pct, created_at) VALUES (?, 'v2', '/', 20, 50, datetime('now'))`, pid); err != nil {
		t.Fatalf("seed fresh engagement: %v", err)
	}

	// Insert 1 old audit log + 1 fresh audit log
	if _, err := d.conn.Exec(`INSERT INTO audit_log (project_id, action, metadata, created_at) VALUES (?, 'old.evt', '', datetime('now', '-400 days'))`, pid); err != nil {
		t.Fatalf("seed old audit: %v", err)
	}
	if _, err := d.conn.Exec(`INSERT INTO audit_log (project_id, action, metadata, created_at) VALUES (?, 'new.evt', '', datetime('now'))`, pid); err != nil {
		t.Fatalf("seed fresh audit: %v", err)
	}

	rep, err := d.RunRetentionPrune(DefaultRetentionPolicy())
	if err != nil {
		t.Fatalf("prune failed: %v", err)
	}
	if rep.SessionsDeleted != 1 || rep.PageviewsDeleted != 1 || rep.EngagementDeleted != 1 || rep.AuditDeleted != 1 {
		t.Fatalf("expected 1 deleted per table, got %+v", rep)
	}

	// Confirm fresh rows remained intact
	var freshSessions, freshPV int
	_ = d.conn.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&freshSessions)
	_ = d.conn.QueryRow(`SELECT COUNT(*) FROM pageviews`).Scan(&freshPV)
	if freshSessions != 1 || freshPV != 1 {
		t.Fatalf("expected fresh rows preserved, got sessions=%d pv=%d", freshSessions, freshPV)
	}
}

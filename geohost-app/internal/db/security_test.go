package db

import (
	"path/filepath"
	"testing"
)

func TestAllocateFreePortSkipsCanaryAndNormalizeScope(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "ports.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer d.Close()

	uRes, _ := d.conn.Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('p@example.com', 'x', 0)`)
	uid, _ := uRes.LastInsertId()
	_, err = d.conn.Exec(`INSERT INTO projects (owner_id, subdomain, status, runtime_port, canary_port) VALUES (?, 'p1', 'approved', 12000, 12001)`, uid)
	if err != nil {
		t.Fatalf("seed project: %v", err)
	}

	port, err := d.AllocateFreePort(12000, 12010, 0)
	if err != nil || port != 12002 {
		t.Fatalf("expected 12002 skipping runtime=12000 and canary=12001, got %d err=%v", port, err)
	}

	if NormalizeEnvScope("BUILD") != "build" || NormalizeEnvScope("runtime") != "runtime" || NormalizeEnvScope("weird") != "both" {
		t.Fatalf("unexpected NormalizeEnvScope output")
	}
}

func TestOAuthBlocksAdminAutoLink(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "oauth.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer d.Close()

	if _, err := d.conn.Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('boss@example.com', 'hash', 1)`); err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	if _, err := d.FindOrCreateGoogleUser("boss@example.com", "g-123", "Attacker"); err == nil {
		t.Fatalf("expected Google auto-link onto admin account rejected")
	}
	if _, err := d.FindOrCreateGitHubUser("boss@example.com", "gh-123", "atk", "Attacker", "tok"); err == nil {
		t.Fatalf("expected GitHub auto-link onto admin account rejected")
	}
}

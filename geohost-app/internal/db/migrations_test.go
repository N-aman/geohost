package db

import (
	"path/filepath"
	"testing"
)

func TestApplyMigrationsIdempotent(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "mig.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	migs := []Migration{
		{Version: 101, Name: "create_test_ops_events", UpSQL: `CREATE TABLE test_ops_events (id INTEGER PRIMARY KEY, kind TEXT NOT NULL, detail TEXT NOT NULL)`},
		{Version: 102, Name: "idx_test_ops_events_kind", UpSQL: `CREATE INDEX idx_test_ops_events_kind ON test_ops_events(kind)`},
	}
	n, err := d.ApplyMigrations(migs)
	if err != nil || n != 2 {
		t.Fatalf("expected 2 applied migrations, got n=%d err=%v", n, err)
	}
	// Re-running is idempotent
	n, err = d.ApplyMigrations(migs)
	if err != nil || n != 0 {
		t.Fatalf("expected 0 on rerun, got n=%d err=%v", n, err)
	}
	// Failing migration rolls back cleanly
	if _, err := d.ApplyMigrations([]Migration{{Version: 103, Name: "bad", UpSQL: `INVALID SQL`}}); err == nil {
		t.Fatal("expected error for invalid SQL migration")
	}
}

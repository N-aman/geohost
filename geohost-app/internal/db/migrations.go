package db

import (
	"fmt"
	"time"
)

// Migration defines a versioned schema migration applied in ascending order.
type Migration struct {
	Version int
	Name    string
	UpSQL   string
}

// ApplyMigrations records applied versions in schema_migrations and executes pending
// migrations inside transactions so schema evolution is deterministic and auditable.
func (d *DB) ApplyMigrations(migs []Migration) (int, error) {
	if _, err := d.conn.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		applied_at DATETIME NOT NULL
	)`); err != nil {
		return 0, fmt.Errorf("create schema_migrations: %w", err)
	}
	applied := 0
	for _, m := range migs {
		var exists int
		if err := d.conn.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, m.Version).Scan(&exists); err != nil {
			return applied, err
		}
		if exists > 0 {
			continue
		}
		tx, err := d.conn.Begin()
		if err != nil {
			return applied, err
		}
		if _, err := tx.Exec(m.UpSQL); err != nil {
			_ = tx.Rollback()
			return applied, fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`, m.Version, m.Name, time.Now().UTC()); err != nil {
			_ = tx.Rollback()
			return applied, err
		}
		if err := tx.Commit(); err != nil {
			return applied, err
		}
		applied++
	}
	return applied, nil
}

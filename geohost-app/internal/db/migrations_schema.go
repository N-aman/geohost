package db

// AllMigrations returns GeoHost's versioned schema migrations applied transactionally
// via schema_migrations. New schema changes must always be appended with an incrementing Version.
func AllMigrations() []Migration {
	return []Migration{
		{
			Version: 1,
			Name:    "baseline_marker",
			UpSQL:   `SELECT 1;`,
		},
		{
			Version: 2,
			Name:    "ops_and_status_history",
			UpSQL: `
CREATE TABLE IF NOT EXISTS alert_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	alert_key TEXT NOT NULL,
	severity TEXT NOT NULL,
	title TEXT NOT NULL,
	detail TEXT NOT NULL DEFAULT '',
	delivered BOOLEAN NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	resolved BOOLEAN NOT NULL DEFAULT 0,
	created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_alert_history_time ON alert_history(created_at DESC);

CREATE TABLE IF NOT EXISTS ops_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	category TEXT NOT NULL,
	project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
	severity TEXT NOT NULL DEFAULT 'info',
	summary TEXT NOT NULL,
	detail TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ops_events_time ON ops_events(created_at DESC);

CREATE TABLE IF NOT EXISTS status_samples (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	status TEXT NOT NULL,
	db_ok BOOLEAN NOT NULL DEFAULT 1,
	docker_ok BOOLEAN NOT NULL DEFAULT 1,
	latency_ms INTEGER NOT NULL DEFAULT 0,
	checked_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_status_samples_time ON status_samples(checked_at DESC);

CREATE TABLE IF NOT EXISTS status_incidents (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	title TEXT NOT NULL,
	body TEXT NOT NULL DEFAULT '',
	severity TEXT NOT NULL DEFAULT 'minor',
	status TEXT NOT NULL DEFAULT 'investigating',
	started_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
	resolved_at TIMESTAMP,
	created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_status_incidents_time ON status_incidents(created_at DESC);
`,
		},
		{
			Version: 3,
			Name:    "auth_2fa_sessions_and_tokens",
			UpSQL: `
ALTER TABLE users ADD COLUMN totp_secret_enc TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_enabled BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN totp_recovery_hashes TEXT NOT NULL DEFAULT '[]';
ALTER TABLE users ADD COLUMN email_verified BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN email_verified_at TIMESTAMP;

ALTER TABLE sessions ADD COLUMN ip_address TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN user_agent TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN last_seen_at TIMESTAMP;

CREATE TABLE IF NOT EXISTS auth_tokens (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	token_hash TEXT UNIQUE NOT NULL,
	expires_at TIMESTAMP NOT NULL,
	used_at TIMESTAMP,
	created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_auth_tokens_user_kind ON auth_tokens(user_id, kind);
`,
		},
		{
			Version: 4,
			Name:    "project_cd_provenance_sandbox_and_bug_shares",
			UpSQL: `
ALTER TABLE projects ADD COLUMN alert_webhook_enc TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN pre_deploy_command TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN wait_for_ci BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE projects ADD COLUMN runtime_version TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN slsa_provenance TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN is_sandbox BOOLEAN NOT NULL DEFAULT 0;
ALTER TABLE projects ADD COLUMN sandbox_expires_at TIMESTAMP;

CREATE TABLE IF NOT EXISTS bug_share_links (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	token_hash TEXT UNIQUE NOT NULL,
	payload_enc TEXT NOT NULL,
	created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
	expires_at TIMESTAMP NOT NULL,
	view_count INTEGER NOT NULL DEFAULT 0,
	created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_bug_share_project ON bug_share_links(project_id, created_at DESC);
`,
		},
		{
			Version: 5,
			Name:    "totp_replay_protection",
			UpSQL: `
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;
`,
		},
	}
}

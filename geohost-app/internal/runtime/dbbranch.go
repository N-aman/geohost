package runtime

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var validBranchDBRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

var reservedDBNames = map[string]bool{
	"postgres":  true,
	"template0": true,
	"template1": true,
}

// DBBranchInfo represents a live cloned PostgreSQL database branch inside a project's sidecar.
type DBBranchInfo struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	IsPrimary bool   `json:"is_primary"`
}

// SanitizeDBBranchName normalizes a user/PR label into a safe PostgreSQL identifier.
func SanitizeDBBranchName(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ReplaceAll(s, "/", "_")
	s = strings.ReplaceAll(s, " ", "_")
	if strings.HasPrefix(s, "br_") || strings.HasPrefix(s, "pr_") {
		// keep explicit prefix
	} else if s != "" {
		s = "br_" + s
	}
	if len(s) > 48 {
		s = s[:48]
	}
	if !validBranchDBRE.MatchString(s) {
		return "", fmt.Errorf("invalid database branch name %q (use letters, digits, underscores)", raw)
	}
	if reservedDBNames[s] {
		return "", fmt.Errorf("branch name %q is reserved", s)
	}
	return s, nil
}

// RewriteDatabaseURL replaces the database path segment of a postgres:// URL with branchDB.
func RewriteDatabaseURL(rawURL, branchDB string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", err
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	u.Path = "/" + branchDB
	return u.String(), nil
}

// ClonePostgresBranch creates an isolated PostgreSQL database branch inside the
// project's sidecar using an MVCC-consistent pg_dump | psql stream so active
// connections to the primary database experience ZERO downtime.
func (m *Manager) ClonePostgresBranch(ctx context.Context, containerID, sourceDB, branchDB string) (int64, error) {
	if !m.caps.DockerAvailable || containerID == "" {
		return 0, fmt.Errorf("postgres container unavailable")
	}
	if sourceDB == "" {
		sourceDB = "app"
	}
	if !validBranchDBRE.MatchString(sourceDB) {
		return 0, fmt.Errorf("invalid source database name %q", sourceDB)
	}
	if !validBranchDBRE.MatchString(branchDB) || reservedDBNames[branchDB] || branchDB == sourceDB {
		return 0, fmt.Errorf("invalid branch database name %q", branchDB)
	}

	start := time.Now()
	// Drop stale branch if re-cloning on PR synchronize, create fresh empty DB, stream MVCC dump
	script := fmt.Sprintf(
		`set -e; psql -v ON_ERROR_STOP=1 -U geohost postgres -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '%s' AND pid <> pg_backend_pid();" >/dev/null; psql -v ON_ERROR_STOP=1 -U geohost postgres -c 'DROP DATABASE IF EXISTS "%s";' >/dev/null; psql -v ON_ERROR_STOP=1 -U geohost postgres -c 'CREATE DATABASE "%s";' >/dev/null; pg_dump -U geohost --no-owner --no-acl '%s' | psql -v ON_ERROR_STOP=1 -U geohost '%s' >/dev/null`,
		branchDB, branchDB, branchDB, sourceDB, branchDB,
	)
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "exec", containerID, "sh", "-c", script)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return 0, fmt.Errorf("cloning DB branch %s failed: %s (%w)", branchDB, strings.TrimSpace(stderr.String()), err)
	}
	return time.Since(start).Milliseconds(), nil
}

// DropPostgresBranch terminates branch connections and drops the isolated branch database.
func (m *Manager) DropPostgresBranch(ctx context.Context, containerID, primaryDB, branchDB string) error {
	if !m.caps.DockerAvailable || containerID == "" {
		return fmt.Errorf("postgres container unavailable")
	}
	if primaryDB == "" {
		primaryDB = "app"
	}
	if !validBranchDBRE.MatchString(branchDB) || reservedDBNames[branchDB] || branchDB == primaryDB {
		return fmt.Errorf("refusing to drop protected or invalid database %q", branchDB)
	}
	script := fmt.Sprintf(
		`set -e; psql -v ON_ERROR_STOP=1 -U geohost postgres -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '%s' AND pid <> pg_backend_pid();" >/dev/null; psql -v ON_ERROR_STOP=1 -U geohost postgres -c 'DROP DATABASE IF EXISTS "%s";' >/dev/null`,
		branchDB, branchDB,
	)
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "exec", containerID, "sh", "-c", script)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("dropping DB branch %s failed: %s (%w)", branchDB, strings.TrimSpace(stderr.String()), err)
	}
	return nil
}

// ListPostgresBranches queries live pg_database entries and disk sizes inside the sidecar.
func (m *Manager) ListPostgresBranches(ctx context.Context, containerID, primaryDB string) ([]DBBranchInfo, error) {
	if !m.caps.DockerAvailable || containerID == "" {
		return []DBBranchInfo{}, nil
	}
	if primaryDB == "" {
		primaryDB = "app"
	}
	sql := `SELECT datname, pg_database_size(datname) FROM pg_database WHERE datistemplate = false AND datname <> 'postgres' ORDER BY datname;`
	out, err := exec.CommandContext(ctx, "docker", "exec", containerID, "psql", "-U", "geohost", "-d", "postgres", "-t", "-A", "-F", "|", "-c", sql).Output()
	if err != nil {
		return nil, err
	}
	var list []DBBranchInfo
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		name, sizeStr, ok := strings.Cut(line, "|")
		if !ok {
			continue
		}
		sz, _ := strconv.ParseInt(strings.TrimSpace(sizeStr), 10, 64)
		list = append(list, DBBranchInfo{
			Name:      strings.TrimSpace(name),
			SizeBytes: sz,
			IsPrimary: strings.TrimSpace(name) == primaryDB,
		})
	}
	if list == nil {
		list = []DBBranchInfo{}
	}
	return list, nil
}

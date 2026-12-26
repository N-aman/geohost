package runtime

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ServiceSpec describes a co-located private stack service (PostgreSQL / Redis).
type ServiceSpec struct {
	ProjectID   int64
	ServiceType string // "postgres" | "redis"
	Password    string
	DBName      string
	DataDir     string
}

type ServiceResult struct {
	ContainerID   string
	ContainerName string
	NetworkName   string
	InternalURL   string
}

// EnsureProjectNetwork creates a dedicated private bridge network per project
// so its app container can reach its co-located Postgres/Redis with sub-ms
// local networking and zero exposure to other tenants or the public internet.
func (m *Manager) EnsureProjectNetwork(ctx context.Context, projectID int64) (string, error) {
	if !m.caps.DockerAvailable {
		return "", fmt.Errorf("docker unavailable")
	}
	netName := fmt.Sprintf("geohost-proj-%d", projectID)
	if err := exec.CommandContext(ctx, "docker", "network", "inspect", netName).Run(); err == nil {
		return netName, nil
	}
	cmd := exec.CommandContext(ctx, "docker", "network", "create", "--driver", "bridge", netName)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("creating private project network: %s", strings.TrimSpace(stderr.String()))
	}
	return netName, nil
}

// AttachContainerToNetwork attaches an existing app container to its project's private stack network.
func (m *Manager) AttachContainerToNetwork(ctx context.Context, containerID, netName string) {
	if !m.caps.DockerAvailable || containerID == "" || netName == "" {
		return
	}
	_ = exec.CommandContext(ctx, "docker", "network", "connect", netName, containerID).Run()
}

// GetServiceIP resolves a sidecar container's IPv4 address on a specific Docker network
// so gVisor (runsc) containers can reach co-located Postgres/Redis via --add-host while
// keeping public DNS (gvisor-resolv.conf) working without 127.0.0.11 loopback DNAT.
func (m *Manager) GetServiceIP(ctx context.Context, containerName, netName string) string {
	if !m.caps.DockerAvailable || containerName == "" || netName == "" {
		return ""
	}
	tmpl := fmt.Sprintf("{{with index .NetworkSettings.Networks %q}}{{.IPAddress}}{{end}}", netName)
	out, err := exec.CommandContext(ctx, "docker", "inspect", "-f", tmpl, containerName).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ProvisionService spins up a private PostgreSQL 16 or Redis 7 sidecar container
// on the project's isolated Docker bridge network with ZERO published host ports.
func (m *Manager) ProvisionService(ctx context.Context, spec ServiceSpec) (*ServiceResult, error) {
	if !m.caps.DockerAvailable {
		return nil, fmt.Errorf("docker unavailable on host")
	}
	netName, err := m.EnsureProjectNetwork(ctx, spec.ProjectID)
	if err != nil {
		return nil, err
	}

	var name, alias, internalURL string
	var args []string
	switch spec.ServiceType {
	case "postgres":
		dbName := spec.DBName
		if dbName == "" {
			dbName = "app"
		}
		name = fmt.Sprintf("geohost-pg-%d", spec.ProjectID)
		alias = "postgres"
		volDir := filepath.Join(spec.DataDir, "stacks", fmt.Sprintf("%d", spec.ProjectID), "postgres")
		_ = os.MkdirAll(volDir, 0o700)
		args = []string{
			"run", "-d",
			"--name", name,
			"--restart", "unless-stopped",
			"--network", netName,
			"--network-alias", alias,
			"--memory", "256m",
			"--cpus", "0.5",
			"--pids-limit", "128",
			"--security-opt", "no-new-privileges:true",
			"-e", "POSTGRES_DB=" + dbName,
			"-e", "POSTGRES_USER=geohost",
			"-e", "POSTGRES_PASSWORD=" + spec.Password,
			"-v", volDir + ":/var/lib/postgresql/data",
			"postgres:16-alpine",
		}
		internalURL = fmt.Sprintf("postgres://geohost:%s@postgres:5432/%s?sslmode=disable", spec.Password, dbName)

	case "redis":
		name = fmt.Sprintf("geohost-redis-%d", spec.ProjectID)
		alias = "redis"
		volDir := filepath.Join(spec.DataDir, "stacks", fmt.Sprintf("%d", spec.ProjectID), "redis")
		_ = os.MkdirAll(volDir, 0o700)
		args = []string{
			"run", "-d",
			"--name", name,
			"--restart", "unless-stopped",
			"--network", netName,
			"--network-alias", alias,
			"--memory", "128m",
			"--cpus", "0.25",
			"--pids-limit", "64",
			"--security-opt", "no-new-privileges:true",
			"-v", volDir + ":/data",
			"redis:7-alpine",
			"redis-server", "--appendonly", "yes", "--requirepass", spec.Password,
		}
		internalURL = fmt.Sprintf("redis://:%s@redis:6379/0", spec.Password)

	default:
		return nil, fmt.Errorf("unsupported service type %q (use postgres or redis)", spec.ServiceType)
	}

	// Remove stale container with same name if present
	_ = exec.CommandContext(ctx, "docker", "rm", "-f", name).Run()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("provisioning %s failed: %s (%w)", spec.ServiceType, strings.TrimSpace(stderr.String()), err)
	}
	cid := strings.TrimSpace(stdout.String())
	if len(cid) > 12 {
		cid = cid[:12]
	}
	return &ServiceResult{
		ContainerID:   cid,
		ContainerName: name,
		NetworkName:   netName,
		InternalURL:   internalURL,
	}, nil
}

// SnapshotPostgres runs pg_dump inside the sidecar container and stores the SQL backup on disk.
func (m *Manager) SnapshotPostgres(ctx context.Context, projectID int64, containerID, dbName, backupDir string) (string, int64, error) {
	if !m.caps.DockerAvailable || containerID == "" {
		return "", 0, fmt.Errorf("postgres container unavailable")
	}
	if dbName == "" {
		dbName = "app"
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", 0, err
	}
	ts := time.Now().UTC().Format("20060102-150405")
	outPath := filepath.Join(backupDir, fmt.Sprintf("pg-%d-%s.sql", projectID, ts))
	outFile, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, err
	}
	defer outFile.Close()

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "exec", containerID, "pg_dump", "-U", "geohost", dbName)
	cmd.Stdout = outFile
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(outPath)
		return "", 0, fmt.Errorf("pg_dump failed: %s (%w)", strings.TrimSpace(stderr.String()), err)
	}
	info, err := outFile.Stat()
	if err != nil {
		return outPath, 0, nil
	}
	return outPath, info.Size(), nil
}

// RestorePostgres restores a previously captured pg_dump SQL file into the project's
// private PostgreSQL sidecar container. Callers must validate sqlPath stays inside backupDir.
func (m *Manager) RestorePostgres(ctx context.Context, containerID, dbName, sqlPath string) error {
	if !m.caps.DockerAvailable || containerID == "" {
		return fmt.Errorf("postgres container unavailable")
	}
	if dbName == "" {
		dbName = "app"
	}
	inFile, err := os.Open(sqlPath)
	if err != nil {
		return fmt.Errorf("opening backup file: %w", err)
	}
	defer inFile.Close()

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", containerID, "psql", "-v", "ON_ERROR_STOP=1", "-U", "geohost", dbName)
	cmd.Stdin = inFile
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("psql restore failed: %s (%w)", strings.TrimSpace(stderr.String()), err)
	}
	return nil
}

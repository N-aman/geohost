package runtime

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"
)

func TestRuntimeFailingCLIErrorBranches(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX fake CLI shims require Unix shell")
	}
	binDir := t.TempDir()
	failDocker := "#!/bin/sh\nif [ \"$1\" = \"info\" ]; then echo '{\"runsc\":{}}'; exit 0; fi\necho 'daemon err' >&2\nexit 1\n"
	failSudo := "#!/bin/sh\necho 'sudo err' >&2\nexit 1\n"
	runsc := "#!/bin/sh\nexit 1\n"
	for name, body := range map[string]string{"docker": failDocker, "sudo": failSudo, "runsc": runsc} {
		_ = os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o755)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	m := NewManager(Config{Enabled: true, ResolvConfPath: filepath.Join(t.TempDir(), "resolv.conf")})
	ctx := context.Background()
	_ = m.BuildImage(ctx, t.TempDir(), "tag:1", func(string) {})
	_, _ = m.RunContainer(ctx, "tag:1", BuildAndRunOptions{ProjectID: 1, DeploymentID: 1, ContainerPort: 3000, HostPort: 19999})
	_ = m.StopContainer(ctx, "c1")
	_ = m.StartContainer(ctx, "c1")
	_ = m.RestartContainer(ctx, "c1")
	_ = m.PauseContainer(ctx, "c1")
	_ = m.UnpauseContainer(ctx, "c1")
	_ = m.StopAndRemove(ctx, "c1")
	_, _ = m.ContainerLogs(ctx, "c1", 20)
	_ = m.ImageDigest(ctx, "tag:1")
	_, _ = m.PruneProjectImages(ctx, 1, 2)
	_, _ = m.RunStaticBuild(ctx, t.TempDir(), "", "npm run build", "dist", "", nil, func(string) {})
	_, _ = m.ProvisionService(ctx, ServiceSpec{ProjectID: 1, ServiceType: "postgres", Password: "pw", DBName: "app", DataDir: t.TempDir()})
	_, _, _ = m.SnapshotPostgres(ctx, 1, "pg1", "app", t.TempDir())
	_ = m.RestorePostgres(ctx, "pg1", "app", filepath.Join(t.TempDir(), "missing.sql"))
	_, _ = m.ClonePostgresBranch(ctx, "pg1", "app", "pr_1")
	_ = m.DropPostgresBranch(ctx, "pg1", "app", "pr_1")
	_, _ = m.ListPostgresBranches(ctx, "pg1", "app")
	_, _ = m.ApplyEgressPolicy(ctx, "c1", "allowlist", []string{"1.1.1.1"})
	_, _ = NewSnapshotManager(t.TempDir()).RunRoundTripBenchmark(ctx, 2)

	// DebugShell Exec failing exit code + expired TTL cleanup branch
	dsm := NewDebugShellManager(m)
	ws := t.TempDir()
	dsm.sessions["s-exp"] = &DebugSession{ID: "s-exp", OwnerID: 5, ContainerID: "c-e", ExpiresAt: time.Now().UTC().Add(-time.Minute)}
	if _, _, err := dsm.Exec(ctx, "s-exp", 5, "ls"); err == nil {
		t.Fatal("expected expired session error")
	}
	dsm.sessions["s-ok"] = &DebugSession{ID: "s-ok", OwnerID: 5, ContainerID: "c-o", ExpiresAt: time.Now().UTC().Add(time.Minute)}
	_, code, _ := dsm.Exec(ctx, "s-ok", 5, "ls")
	if code == 0 {
		t.Fatal("expected non-zero exit code from failing docker shim")
	}
	_ = ws
}

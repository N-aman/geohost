package runtime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
)

func installFakeCLIs(t *testing.T) string {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX fake CLI shims run on Linux/macOS")
	}
	binDir := t.TempDir()
	dockerScript := `#!/bin/sh
if [ "$1" = "info" ]; then
  echo '{"runsc":{},"runc":{}}'
  exit 0
fi
if [ "$1" = "buildx" ]; then
  echo "buildx v0.18.0"
  exit 0
fi
if [ "$1" = "network" ] && [ "$2" = "inspect" ]; then
  if [ "$3" = "missing-net" ]; then exit 1; fi
  exit 0
fi
if [ "$1" = "network" ] && [ "$2" = "create" ]; then
  exit 0
fi
if [ "$1" = "network" ] && [ "$2" = "connect" ]; then
  exit 0
fi
if [ "$1" = "build" ]; then
  echo "Step 1/1 : FROM alpine"
  exit 0
fi
if [ "$1" = "run" ]; then
  if echo "$@" | grep -q "geohost-fail-run"; then
    echo "boom" >&2
    exit 1
  fi
  echo "abcdef1234567890"
  exit 0
fi
if [ "$1" = "rm" ] || [ "$1" = "start" ] || [ "$1" = "stop" ] || [ "$1" = "pause" ] || [ "$1" = "unpause" ] || [ "$1" = "restart" ]; then
  exit 0
fi
if [ "$1" = "logs" ]; then
  echo "2026-12-28T00:00:00Z server listening"
  exit 0
fi
if [ "$1" = "image" ] && [ "$2" = "inspect" ]; then
  echo "sha256:deadbeef123456"
  exit 0
fi
if [ "$1" = "inspect" ]; then
  if echo "$@" | grep -q "NetworkSettings.Networks"; then
    echo "172.18.0.5"
    exit 0
  fi
  if echo "$@" | grep -q "RepoDigests"; then
    echo "sha256:deadbeef123456"
    exit 0
  fi
  echo "{}"
  exit 0
fi
if [ "$1" = "images" ]; then
  printf "geohost/app-1:5\ngeohost/app-1:4\ngeohost/app-1:3\ngeohost/app-1:2\ngeohost/app-1:1\n"
  exit 0
fi
if [ "$1" = "rmi" ]; then
  exit 0
fi
if [ "$1" = "create" ]; then
  echo "fake-create-cid"
  exit 0
fi
if [ "$1" = "export" ]; then
  echo "fake-tar"
  exit 0
fi
if [ "$1" = "exec" ]; then
  if echo "$@" | grep -q "pg_database_size"; then
    printf "app|8192000\npr_7|8192000\n"
    exit 0
  fi
  if echo "$@" | grep -q "pg_dump"; then
    echo "-- SQL dump"
    exit 0
  fi
  if echo "$@" | grep -q "psql"; then
    cat >/dev/null
    exit 0
  fi
  if echo "$@" | grep -q "fail-cmd"; then
    exit 7
  fi
  if echo "$@" | grep -q "big-out"; then
    head -c 70000 /dev/zero | tr '\0' 'x'
    exit 0
  fi
  echo "exec-ok"
  exit 0
fi
exit 0
`
	sudoScript := `#!/bin/sh
shift # drop -n if present
if [ "$1" = "iptables" ] || [ "$1" = "ip6tables" ]; then
  if [ "$2" = "-S" ]; then
    echo "-P DOCKER-USER ACCEPT"
    echo "-A DOCKER-USER -s 172.18.0.5 -m comment --comment geohost-egress-cid123 -j DROP"
    exit 0
  fi
  exit 0
fi
if [ "$1" = "cat" ]; then
  echo '{"process":{"args":["sh"]},"root":{"readonly":true},"linux":{"namespaces":[{"type":"network"}]}}'
  exit 0
fi
if [ "$1" = "tee" ] || [ "$1" = "tar" ]; then
  cat >/dev/null
  exit 0
fi
if [ "$1" = "stat" ]; then
  echo "4096"
  exit 0
fi
exit 0
`
	runscScript := `#!/bin/sh
echo "runsc fake ok"
exit 0
`
	for name, body := range map[string]string{
		"docker": dockerScript,
		"sudo":   sudoScript,
		"runsc":  runscScript,
	} {
		p := filepath.Join(binDir, name)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatalf("write fake %s: %v", name, err)
		}
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	return binDir
}

func TestDockerManagerWithFakeCLI(t *testing.T) {
	installFakeCLIs(t)
	ctx := context.Background()
	tmp := t.TempDir()

	mgr := NewManager(Config{Enabled: true, Network: "missing-net", ResolvConfPath: filepath.Join(tmp, "resolv.conf")})
	caps := mgr.Capabilities()
	if !caps.DockerAvailable || !caps.GVisorAvailable || !caps.BuildKitAvailable || caps.ActiveRuntime != "runsc" {
		t.Fatalf("unexpected caps: %+v", caps)
	}
	if err := mgr.EnsureNetwork(ctx); err != nil {
		t.Fatalf("EnsureNetwork: %v", err)
	}

	// BuildImage + .dockerignore generation
	src := t.TempDir()
	var built string
	if err := mgr.BuildImage(ctx, "geohost/app-1:1", src, func(s string) { built += s }); err != nil || !strings.Contains(built, "Step 1/1") {
		t.Fatalf("BuildImage: err=%v logs=%q", err, built)
	}
	if created, err := EnsureDefaultDockerignore(src); err != nil || created {
		t.Fatalf("second EnsureDefaultDockerignore should be no-op, got created=%v err=%v", created, err)
	}

	// RunContainer with env vars, extra hosts, and gVisor resolv.conf
	cid, err := mgr.RunContainer(ctx, "geohost/app-1:1", BuildAndRunOptions{
		ProjectID: 1, DeploymentID: 2, ContainerPort: 3000, HostPort: 12000,
		EnvVars:    map[string]string{"FOO": "bar\nbaz"},
		ExtraHosts: map[string]string{"postgres": "172.19.0.2"},
	})
	if err != nil || cid != "abcdef123456" {
		t.Fatalf("RunContainer: cid=%q err=%v", cid, err)
	}
	if _, err := mgr.RunContainer(ctx, "geohost-fail-run", BuildAndRunOptions{ProjectID: 1, DeploymentID: 3}); err == nil {
		t.Fatal("expected RunContainer failure for geohost-fail-run")
	}

	// Lifecycle commands
	if err := mgr.StartContainer(ctx, cid); err != nil {
		t.Fatal(err)
	}
	if err := mgr.StopContainer(ctx, cid); err != nil {
		t.Fatal(err)
	}
	if err := mgr.PauseContainer(ctx, cid); err != nil {
		t.Fatal(err)
	}
	if err := mgr.UnpauseContainer(ctx, cid); err != nil {
		t.Fatal(err)
	}
	if err := mgr.RestartContainer(ctx, cid); err != nil {
		t.Fatal(err)
	}
	if logs, err := mgr.ContainerLogs(ctx, cid, 0); err != nil || !strings.Contains(logs, "listening") {
		t.Fatalf("ContainerLogs: %q err=%v", logs, err)
	}
	if err := mgr.StopAndRemove(ctx, cid); err != nil {
		t.Fatal(err)
	}

	// RunStaticBuild (success + missing output dir + traversal output dir)
	staticSrc := t.TempDir()
	_ = os.MkdirAll(filepath.Join(staticSrc, "dist"), 0o755)
	outDir, err := mgr.RunStaticBuild(ctx, staticSrc, "", "", "dist", t.TempDir(), map[string]string{"NODE_ENV": "production"}, func(string) {})
	if err != nil || !strings.HasSuffix(outDir, "dist") {
		t.Fatalf("RunStaticBuild: %q err=%v", outDir, err)
	}
	if _, err := mgr.RunStaticBuild(ctx, staticSrc, "", "", "../bad", "", nil, nil); err == nil {
		t.Fatal("expected traversal output dir rejected")
	}
	if _, err := mgr.RunStaticBuild(ctx, staticSrc, "", "", "missing", "", nil, nil); err == nil {
		t.Fatal("expected missing output dir error")
	}

	// DetectProject branches (astro, react, nextjs static/dynamic, express, node-static, node, python, go, html)
	checkDetect := func(files map[string]string, wantFW, wantType string) {
		t.Helper()
		d := t.TempDir()
		for k, v := range files {
			_ = os.WriteFile(filepath.Join(d, k), []byte(v), 0o644)
		}
		got := DetectProject(d)
		if got.Framework != wantFW || got.Type != wantType {
			t.Errorf("DetectProject(%v) = %s/%s, want %s/%s", files, got.Framework, got.Type, wantFW, wantType)
		}
	}
	checkDetect(map[string]string{"package.json": `{"scripts":{"build":"astro build"},"dependencies":{"astro":"4"}}`}, "astro", "static")
	checkDetect(map[string]string{"package.json": `{"scripts":{"build":"react-scripts build"},"dependencies":{"react-scripts":"5"}}`}, "react", "static")
	checkDetect(map[string]string{"package.json": `{"scripts":{"build":"next build","start":"next start"},"dependencies":{"next":"14"}}`, "next.config.mjs": `export default { output: "export" }`}, "nextjs", "static")
	checkDetect(map[string]string{"package.json": `{"scripts":{"build":"next build","start":"next start"},"dependencies":{"next":"14"}}`}, "nextjs", "dynamic")
	checkDetect(map[string]string{"package.json": `{"scripts":{"start":"node index.js"},"dependencies":{"express":"4"}}`}, "node", "dynamic")
	checkDetect(map[string]string{"package.json": `{"scripts":{"build":"tsc"}}`}, "node-static", "static")
	checkDetect(map[string]string{"package.json": `{"scripts":{"start":"node server.js"}}`}, "node", "dynamic")
	checkDetect(map[string]string{"requirements.txt": "fastapi", "main.py": ""}, "python", "dynamic")
	checkDetect(map[string]string{"requirements.txt": "flask"}, "python", "dynamic")
	checkDetect(map[string]string{"go.mod": "module x"}, "go", "dynamic")
	checkDetect(map[string]string{"index.html": "<h1>hi</h1>"}, "html", "static")

	// WaitHealthy against live httptest server
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	portStr := srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	var port int
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}
	if err := WaitHealthy(ctx, port, 2*time.Second); err != nil {
		t.Fatalf("WaitHealthy: %v", err)
	}
	if !usesInternalStackDNS(map[string]string{"DATABASE_URL": "postgres://u:p@postgres:5432/app"}) {
		t.Fatal("expected internal stack DNS detected")
	}

	// Ensure ImageDigest & PruneProjectImages
	if d := mgr.ImageDigest(ctx, "geohost/app-1:5"); d != "sha256:deadbeef123456" {
		t.Fatalf("unexpected digest: %q", d)
	}
	removed, err := mgr.PruneProjectImages(ctx, 1, 2, "geohost/app-1:1")
	if err != nil || len(removed) == 0 {
		t.Fatalf("PruneProjectImages: removed=%v err=%v", removed, err)
	}

	// Explicit runc runtime branch
	mgrRunc := NewManager(Config{Enabled: true, Runtime: "runc"})
	if mgrRunc.Capabilities().ActiveRuntime != "runc" {
		t.Fatalf("expected runc override, got %s", mgrRunc.Capabilities().ActiveRuntime)
	}
}

func TestEgressStackDBBranchAndDebugShellWithFakeCLI(t *testing.T) {
	installFakeCLIs(t)
	ctx := context.Background()
	dataDir := t.TempDir()
	mgr := NewManager(Config{Enabled: true})

	// Egress policies (open, deny_all, allowlist with public IP + blocked IP)
	if ips, err := mgr.ApplyEgressPolicy(ctx, "cid123", "allowlist", []string{"1.1.1.1", "127.0.0.1", "169.254.169.254", "  ", "1.1.1.1"}); err != nil || len(ips) != 1 || ips[0] != "1.1.1.1" {
		t.Fatalf("ApplyEgressPolicy allowlist: ips=%v err=%v", ips, err)
	}
	if _, err := mgr.ApplyEgressPolicy(ctx, "cid123", "deny_all", nil); err != nil {
		t.Fatalf("ApplyEgressPolicy deny_all: %v", err)
	}
	if _, err := mgr.ApplyEgressPolicy(ctx, "cid123", "open", nil); err != nil {
		t.Fatalf("ApplyEgressPolicy open: %v", err)
	}

	// Stack services
	if netName, err := mgr.EnsureProjectNetwork(ctx, 42); err != nil || netName != "geohost-proj-42" {
		t.Fatalf("EnsureProjectNetwork: %q err=%v", netName, err)
	}
	mgr.AttachContainerToNetwork(ctx, "cid123", "geohost-proj-42")
	if ip := mgr.GetServiceIP(ctx, "pg-1", "geohost-proj-42"); ip != "172.18.0.5" {
		t.Fatalf("GetServiceIP: %q", ip)
	}
	pg, err := mgr.ProvisionService(ctx, ServiceSpec{ProjectID: 42, ServiceType: "postgres", Password: "pw", DataDir: dataDir})
	if err != nil || !strings.Contains(pg.InternalURL, "postgres://") {
		t.Fatalf("ProvisionService postgres: %+v err=%v", pg, err)
	}
	rd, err := mgr.ProvisionService(ctx, ServiceSpec{ProjectID: 42, ServiceType: "redis", Password: "pw", DataDir: dataDir})
	if err != nil || !strings.Contains(rd.InternalURL, "redis://") {
		t.Fatalf("ProvisionService redis: %+v err=%v", rd, err)
	}
	if _, err := mgr.ProvisionService(ctx, ServiceSpec{ProjectID: 42, ServiceType: "mysql", DataDir: dataDir}); err == nil {
		t.Fatal("expected unsupported service type error")
	}
	bkDir := filepath.Join(dataDir, "backups")
	bkPath, sz, err := mgr.SnapshotPostgres(ctx, 42, pg.ContainerID, "", bkDir)
	if err != nil || sz == 0 {
		t.Fatalf("SnapshotPostgres: %q sz=%d err=%v", bkPath, sz, err)
	}
	if err := mgr.RestorePostgres(ctx, pg.ContainerID, "", bkPath); err != nil {
		t.Fatalf("RestorePostgres: %v", err)
	}

	// DB branches
	if ms, err := mgr.ClonePostgresBranch(ctx, "pg1", "", "pr_7"); err != nil || ms < 0 {
		t.Fatalf("ClonePostgresBranch: %d err=%v", ms, err)
	}
	if err := mgr.DropPostgresBranch(ctx, "pg1", "", "pr_7"); err != nil {
		t.Fatalf("DropPostgresBranch: %v", err)
	}
	if err := mgr.DropPostgresBranch(ctx, "pg1", "app", "app"); err == nil {
		t.Fatal("expected refusing to drop primary DB")
	}
	branches, err := mgr.ListPostgresBranches(ctx, "pg1", "app")
	if err != nil || len(branches) != 2 || !branches[0].IsPrimary {
		t.Fatalf("ListPostgresBranches: %+v err=%v", branches, err)
	}

	// Debug shell (Start, Get, Exec normal/empty/too-long/nonzero/truncation, replace prior session, Close, Reaper)
	ds := NewDebugShellManager(mgr)
	rctx, rcancel := context.WithCancel(ctx)
	ds.StartReaper(rctx)
	rcancel()

	sess, err := ds.Start(ctx, "s1", 10, 1, 2, dataDir)
	if err != nil || sess.ContainerID != "abcdef123456" {
		t.Fatalf("DebugShell.Start: %+v err=%v", sess, err)
	}
	if ds.Get("s1", 10) == nil || ds.Get("s1", 99) != nil {
		t.Fatal("unexpected DebugShell.Get ownership check")
	}
	if out, code, err := ds.Exec(ctx, "s1", 10, "ls"); err != nil || code != 0 || !strings.Contains(out, "exec-ok") {
		t.Fatalf("DebugShell.Exec ok: out=%q code=%d err=%v", out, code, err)
	}
	if out, code, err := ds.Exec(ctx, "s1", 10, "   "); err != nil || code != 0 || out != "" {
		t.Fatalf("DebugShell.Exec empty: out=%q code=%d err=%v", out, code, err)
	}
	if _, _, err := ds.Exec(ctx, "s1", 10, strings.Repeat("a", 1025)); err == nil {
		t.Fatal("expected command length limit error")
	}
	if _, code, err := ds.Exec(ctx, "s1", 10, "fail-cmd"); err != nil || code != 7 {
		t.Fatalf("DebugShell.Exec exit 7: code=%d err=%v", code, err)
	}
	if out, _, err := ds.Exec(ctx, "s1", 10, "big-out"); err != nil || !strings.Contains(out, "truncated") {
		t.Fatalf("DebugShell.Exec truncation: len=%d err=%v", len(out), err)
	}
	// Starting second session for same owner replaces first
	if _, err := ds.Start(ctx, "s2", 10, 1, 3, dataDir); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if err := ds.Close("s2", 10); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := ds.Close("missing", 10); err == nil {
		t.Fatal("expected Close error on missing session")
	}

	// SnapshotManager slot allocation & short-timeout RunRoundTripBenchmark path
	sm := NewSnapshotManager(dataDir)
	sctx, scancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer scancel()
	_, _ = sm.RunRoundTripBenchmark(sctx, 9)
	if _, ok := sm.LastBenchmark(9); ok {
		t.Fatal("expected no benchmark result on cancelled fake run")
	}
}

func TestTunnelHubLifecycleAndForwarding(t *testing.T) {
	hub := NewTunnelHub()
	sess, ok := hub.Register("dev-local", 1)
	if !ok || sess == nil {
		t.Fatal("expected tunnel register success")
	}
	// Different owner blocked while active
	if _, ok := hub.Register("dev-local", 2); ok {
		t.Fatal("expected competing owner rejected")
	}
	if s, ok := hub.Get("dev-local"); !ok || s == nil {
		t.Fatal("expected Get active tunnel")
	}
	if list := hub.ListByOwner(1); len(list) != 1 || list[0] != "dev-local" {
		t.Fatalf("ListByOwner: %v", list)
	}

	// Forward + PollNext + SubmitResponse round-trip
	done := make(chan struct{})
	go func() {
		defer close(done)
		req, ok := hub.PollNext("dev-local", 1)
		if !ok || req == nil || req.Path != "/hello?x=1" {
			return
		}
		payload, _ := json.Marshal(TunnelResponse{
			ID:      req.ID,
			Status:  201,
			Headers: map[string][]string{"X-Test": {"yes"}},
			BodyB64: base64.StdEncoding.EncodeToString([]byte("from-local")),
		})
		_ = hub.SubmitResponse("dev-local", 1, bytes.NewReader(payload))
	}()

	req := httptest.NewRequest(http.MethodPost, "http://dev-local.geohost.site/hello?x=1", strings.NewReader("hi"))
	rec := httptest.NewRecorder()
	handled := hub.Forward("dev-local", rec, req, 3*time.Second)
	<-done
	if !handled || rec.Code != 201 || rec.Body.String() != "from-local" || rec.Header().Get("X-GeoHost-Tunnel") != "dev-local" {
		t.Fatalf("unexpected tunnel forward: handled=%v code=%d body=%q hdr=%q", handled, rec.Code, rec.Body.String(), rec.Header().Get("X-GeoHost-Tunnel"))
	}

	// Unknown tunnel returns false
	if hub.Forward("missing", httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), time.Second) {
		t.Fatal("expected missing tunnel unhandled")
	}
	// Wrong owner submit fails
	if err := hub.SubmitResponse("dev-local", 99, strings.NewReader("{}")); err == nil {
		t.Fatal("expected wrong owner submit rejected")
	}
	// Forward timeout returns 504
	tRec := httptest.NewRecorder()
	hub.Forward("dev-local", tRec, httptest.NewRequest(http.MethodGet, "/slow", nil), 80*time.Millisecond)
	if tRec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504 timeout, got %d", tRec.Code)
	}
	hub.Close("dev-local", 1)
	if _, ok := hub.Get("dev-local"); ok {
		t.Fatal("expected tunnel closed")
	}
}

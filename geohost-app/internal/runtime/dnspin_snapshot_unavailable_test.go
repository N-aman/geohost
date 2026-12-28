package runtime

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDNSPinGuardAllBranches(t *testing.T) {
	g := NewDNSPinGuard()
	g.resolver = func(ctx context.Context, host string) ([]net.IP, error) {
		switch host {
		case "fail.example":
			return nil, errors.New("nxdomain")
		case "rebind.example":
			return []net.IP{net.ParseIP("169.254.169.254")}, nil
		default:
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		}
	}

	ctx := context.Background()
	if ev := g.CheckAndPin(ctx, 1, "open", nil, ""); ev.Action != "deny" {
		t.Errorf("empty target should deny: %+v", ev)
	}
	if ev := g.CheckAndPin(ctx, 1, "open", nil, "127.0.0.1"); ev.Action != "deny" {
		t.Errorf("loopback raw IP should deny: %+v", ev)
	}
	if ev := g.CheckAndPin(ctx, 1, "allowlist", nil, "1.1.1.1"); ev.Action != "deny" {
		t.Errorf("raw IP under allowlist should deny: %+v", ev)
	}
	if ev := g.CheckAndPin(ctx, 1, "open", nil, "1.1.1.1"); ev.Action != "allow" {
		t.Errorf("public raw IP under open should allow: %+v", ev)
	}
	if ev := g.CheckAndPin(ctx, 1, "deny_all", nil, "api.stripe.com"); ev.Action != "deny" {
		t.Errorf("deny_all should deny: %+v", ev)
	}
	if ev := g.CheckAndPin(ctx, 1, "allowlist", []string{"*.stripe.com"}, "evil.com"); ev.Action != "deny" {
		t.Errorf("non-allowlisted domain should deny: %+v", ev)
	}
	if ev := g.CheckAndPin(ctx, 1, "open", nil, "fail.example"); ev.Action != "deny" {
		t.Errorf("DNS failure should deny: %+v", ev)
	}
	if ev := g.CheckAndPin(ctx, 1, "open", nil, "rebind.example"); ev.Action != "deny" {
		t.Errorf("DNS rebinding should deny: %+v", ev)
	}
	if ev := g.CheckAndPin(ctx, 1, "allowlist", []string{"*.stripe.com"}, "api.stripe.com"); ev.Action != "allow" {
		t.Errorf("allowlisted domain should allow+pin: %+v", ev)
	}
	rep := g.Report(1, "allowlist", []string{"*.stripe.com"})
	if len(rep.PinnedEntries) != 1 || len(rep.RecentEvents) < 5 {
		t.Fatalf("unexpected DNSPinReport: %+v", rep)
	}

	// IsForbiddenRebindIP extra ranges
	for _, s := range []string{"0.0.0.0", "224.0.0.1", "100.64.0.1", "10.0.0.1"} {
		if bad, _ := IsForbiddenRebindIP(net.ParseIP(s)); !bad {
			t.Errorf("expected %s forbidden", s)
		}
	}
	if bad, _ := IsForbiddenRebindIP(nil); !bad {
		t.Error("expected nil IP forbidden")
	}
	if !DomainMatchesAllowlist("a.b.com", []string{"*"}) {
		t.Error("expected wildcard * match")
	}
	if DomainMatchesAllowlist("", []string{"*"}) {
		t.Error("expected empty host false")
	}
}

func TestSnapshotAndDockerUnavailableBranches(t *testing.T) {
	sm := NewSnapshotManager("")
	s1, err := sm.allocSlot(5)
	if err != nil {
		t.Fatal(err)
	}
	sm.freeSlot(s1)
	// Fill all slots to test exhaustion
	var held []int
	for i := 0; i < 230; i++ {
		s, err := sm.allocSlot(int64(i))
		if err != nil {
			t.Fatalf("slot %d failed: %v", i, err)
		}
		held = append(held, s)
	}
	if _, err := sm.allocSlot(999); err == nil {
		t.Fatal("expected slot exhaustion error")
	}
	for _, s := range held {
		sm.freeSlot(s)
	}

	// PatchOCISpec with nil map & netns
	spec := PatchOCISpec(nil, []string{"/bin/sh"}, "h1", "/var/run/netns/x")
	if spec["hostname"] != "h1" {
		t.Fatalf("unexpected patched spec: %+v", spec)
	}

	// fetchHTTPBody live
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("  hits=1  "))
	}))
	defer srv.Close()
	if body, err := fetchHTTPBody(context.Background(), srv.URL); err != nil || body != "hits=1" {
		t.Fatalf("fetchHTTPBody: %q err=%v", body, err)
	}

	// Unavailable docker errors across Manager methods
	mgr := NewManager(Config{Enabled: false})
	ctx := context.Background()
	if err := mgr.EnsureNetwork(ctx); err == nil {
		t.Error("expected EnsureNetwork error")
	}
	if err := mgr.BuildImage(ctx, "t", t.TempDir(), nil); err == nil {
		t.Error("expected BuildImage error")
	}
	if _, err := mgr.RunContainer(ctx, "t", BuildAndRunOptions{}); err == nil {
		t.Error("expected RunContainer error")
	}
	if err := mgr.StartContainer(ctx, "c"); err == nil {
		t.Error("expected StartContainer error")
	}
	if err := mgr.PauseContainer(ctx, "c"); err == nil {
		t.Error("expected PauseContainer error")
	}
	if err := mgr.UnpauseContainer(ctx, "c"); err == nil {
		t.Error("expected UnpauseContainer error")
	}
	if err := mgr.RestartContainer(ctx, "c"); err == nil {
		t.Error("expected RestartContainer error")
	}
	if _, err := mgr.ContainerLogs(ctx, "c", 10); err == nil {
		t.Error("expected ContainerLogs error")
	}
	if _, err := mgr.RunStaticBuild(ctx, t.TempDir(), "", "", "", "", nil, nil); err == nil {
		t.Error("expected RunStaticBuild error")
	}
	if _, err := mgr.EnsureProjectNetwork(ctx, 1); err == nil {
		t.Error("expected EnsureProjectNetwork error")
	}
	if _, err := mgr.ProvisionService(ctx, ServiceSpec{ServiceType: "postgres"}); err == nil {
		t.Error("expected ProvisionService error")
	}
	if _, _, err := mgr.SnapshotPostgres(ctx, 1, "c", "app", t.TempDir()); err == nil {
		t.Error("expected SnapshotPostgres error")
	}
	if err := mgr.RestorePostgres(ctx, "c", "app", "x.sql"); err == nil {
		t.Error("expected RestorePostgres error")
	}
	if _, err := mgr.ClonePostgresBranch(ctx, "c", "app", "br_1"); err == nil {
		t.Error("expected ClonePostgresBranch error")
	}
	if err := mgr.DropPostgresBranch(ctx, "c", "app", "br_1"); err == nil {
		t.Error("expected DropPostgresBranch error")
	}
	if list, err := mgr.ListPostgresBranches(ctx, "c", "app"); err != nil || len(list) != 0 {
		t.Errorf("expected empty branch list when unavailable: %v %v", list, err)
	}

	// GenerateDockerfile all frameworks + BuildKit + unknown
	for _, fw := range []string{"node", "nextjs", "python", "go"} {
		df, err := GenerateDockerfileForProject(DetectedProject{Framework: fw, BuildCommand: "npm run build", ContainerPort: 3000}, 0, "", true, 7)
		if err != nil || !strings.Contains(df, "FROM ") {
			t.Errorf("GenerateDockerfile(%s) failed: %v", fw, err)
		}
	}
	if _, err := GenerateDockerfile(DetectedProject{Framework: "cobol"}, 3000, ""); err == nil {
		t.Error("expected unknown framework error")
	}

	// WaitHealthy cancelled ctx
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := WaitHealthy(cctx, 1, time.Second); err == nil {
		t.Error("expected WaitHealthy cancel error")
	}

	// DB branch helpers
	if _, err := SanitizeDBBranchName("!!!invalid"); err == nil {
		t.Error("expected invalid branch name error")
	}
	if _, err := RewriteDatabaseURL("mysql://host/db", "br_1"); err == nil {
		t.Error("expected unsupported scheme error")
	}
	if u, err := RewriteDatabaseURL("postgres://u:p@host:5432/app", "pr_5"); err != nil || !strings.HasSuffix(u, "/pr_5") {
		t.Errorf("RewriteDatabaseURL: %q err=%v", u, err)
	}
}

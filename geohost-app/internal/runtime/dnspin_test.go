package runtime

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestDNSPinGuardBlocksRebindAndRawIP(t *testing.T) {
	g := NewDNSPinGuard()
	g.resolver = func(_ context.Context, host string) ([]net.IP, error) {
		switch host {
		case "api.stripe.com":
			return []net.IP{net.ParseIP("54.187.205.235")}, nil
		case "rebind.evil.test":
			return []net.IP{net.ParseIP("169.254.169.254")}, nil
		case "sub.googleapis.com":
			return []net.IP{net.ParseIP("142.250.185.10")}, nil
		}
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}
	allow := []string{"api.stripe.com", "*.googleapis.com"}

	// Allow exact match & pin IP
	ev1 := g.CheckAndPin(context.Background(), 1, "allowlist", allow, "api.stripe.com")
	if ev1.Action != "allow" || len(ev1.PinnedIPs) != 1 || ev1.PinnedIPs[0] != "54.187.205.235" {
		t.Fatalf("expected stripe allowed+pinned, got %+v", ev1)
	}
	// Wildcard match
	ev2 := g.CheckAndPin(context.Background(), 1, "allowlist", allow, "sub.googleapis.com")
	if ev2.Action != "allow" {
		t.Fatalf("expected wildcard match allowed, got %+v", ev2)
	}
	// Raw IP blocked in allowlist mode
	ev3 := g.CheckAndPin(context.Background(), 1, "allowlist", allow, "1.1.1.1")
	if ev3.Action != "deny" || !strings.Contains(ev3.Reason, "raw IP") {
		t.Fatalf("expected raw IP blocked, got %+v", ev3)
	}
	// IMDS blocked even in open mode
	ev4 := g.CheckAndPin(context.Background(), 1, "open", nil, "169.254.169.254")
	if ev4.Action != "deny" {
		t.Fatalf("expected IMDS blocked, got %+v", ev4)
	}
	// DNS rebinding blocked
	ev5 := g.CheckAndPin(context.Background(), 1, "allowlist", []string{"rebind.evil.test"}, "rebind.evil.test")
	if ev5.Action != "deny" || !strings.Contains(ev5.Reason, "rebinding") {
		t.Fatalf("expected DNS rebinding blocked, got %+v", ev5)
	}
	rep := g.Report(1, "allowlist", allow)
	if len(rep.PinnedEntries) != 2 || len(rep.RecentEvents) != 5 {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

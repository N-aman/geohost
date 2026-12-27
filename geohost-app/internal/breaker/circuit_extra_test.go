package breaker

import "testing"

func TestManagerSeedResetAndPolicies(t *testing.T) {
	m := NewManager()
	pol := Policy{MaxRequestsPerMin: 2, MaxEgressMB: 1, Action: "fallback"}

	if res := m.CheckAndCount(1, pol); !res.Allowed {
		t.Fatalf("req 1 should pass")
	}
	if res := m.CheckAndCount(1, pol); !res.Allowed {
		t.Fatalf("req 2 should pass")
	}
	if res := m.CheckAndCount(1, pol); res.Allowed || res.StatusCode != 429 {
		t.Fatalf("req 3 should be throttled (429), got %+v", res)
	}

	snap := m.Snapshot(1)
	if snap.TotalRequests != 3 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	m.Reset(1)
	if snap := m.Snapshot(1); snap.Tripped || snap.EgressBytes != 0 {
		t.Fatalf("expected clean reset, got %+v", snap)
	}

	// Egress trip
	tripped, total := m.RecordEgress(2, 2*1024*1024, pol)
	if !tripped || total != 2*1024*1024 {
		t.Fatalf("expected egress trip at 2MB, got tripped=%v total=%d", tripped, total)
	}

	// Seed restores tripped state
	m.Seed(3, 5000, true, "restored")
	if res := m.CheckAndCount(3, pol); res.Allowed {
		t.Fatalf("expected seeded tripped project blocked")
	}
}

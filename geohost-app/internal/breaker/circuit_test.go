package breaker

import "testing"

func TestCircuitBreakerRPMAndEgressCaps(t *testing.T) {
	m := NewManager()
	pol := Policy{MaxRequestsPerMin: 2, MaxEgressMB: 1, Action: "fallback"}

	if res := m.CheckAndCount(42, pol); !res.Allowed {
		t.Fatal("req 1 should be allowed")
	}
	if res := m.CheckAndCount(42, pol); !res.Allowed {
		t.Fatal("req 2 should be allowed")
	}
	if res := m.CheckAndCount(42, pol); res.Allowed || res.StatusCode != 429 {
		t.Fatalf("req 3 should be throttled (429), got %+v", res)
	}

	tripped, total := m.RecordEgress(42, 1024*1024+10, pol)
	if !tripped || total <= 1024*1024 {
		t.Fatalf("expected egress cap to trip breaker, tripped=%v total=%d", tripped, total)
	}
	if res := m.CheckAndCount(42, pol); res.Allowed || res.StatusCode != 503 {
		t.Fatalf("expected subsequent request blocked (503), got %+v", res)
	}

	m.Reset(42)
	if res := m.CheckAndCount(42, pol); !res.Allowed {
		t.Fatalf("expected request allowed after reset, got %+v", res)
	}
}

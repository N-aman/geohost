package breaker

import (
	"testing"
	"time"
)

func TestBreakerWindowRolloverThrottleAndEgressTrip(t *testing.T) {
	m := NewManager()

	// 1) RecordEgress <= 0 returns (false, 0)
	if tripped, tot := m.RecordEgress(1, 0, Policy{}); tripped || tot != 0 {
		t.Fatalf("expected (false, 0), got (%v, %d)", tripped, tot)
	}

	// 2) Window rollover resets requestsThisMin
	st := m.getOrCreate(2, time.Now().UTC().Add(-2*time.Minute))
	st.requestsThisMin = 99
	st = m.getOrCreate(2, time.Now().UTC())
	if st.requestsThisMin != 0 {
		t.Fatalf("expected requestsThisMin reset, got %d", st.requestsThisMin)
	}

	// 3) CheckAndCount NewlyTripped=true when seeded at cap
	m.Seed(3, 1024*1024, false, "")
	res := m.CheckAndCount(3, Policy{MaxEgressMB: 1, Action: "throttle"})
	if res.Allowed || !res.NewlyTripped || res.StatusCode != 503 {
		t.Fatalf("expected NewlyTripped 503, got %+v", res)
	}

	// 4) Subsequent check on tripped breaker with throttle returns 429
	res2 := m.CheckAndCount(3, Policy{MaxEgressMB: 1, Action: "throttle"})
	if res2.Allowed || res2.StatusCode != 429 {
		t.Fatalf("expected 429 while tripped throttle, got %+v", res2)
	}
}

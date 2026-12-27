package ratelimit

import (
	"testing"
	"time"
)

func TestIPLimiterEvictionAndEmptyIP(t *testing.T) {
	l := NewIPLimiter(2, 10)
	if !l.Allow("") {
		t.Fatalf("empty IP should pass")
	}
	if !l.Allow("1.2.3.4") || !l.Allow("1.2.3.4") {
		t.Fatalf("burst of 2 should succeed")
	}
	if l.Allow("1.2.3.4") {
		t.Fatalf("3rd immediate request should be limited")
	}
	time.Sleep(150 * time.Millisecond)
	if !l.Allow("1.2.3.4") {
		t.Fatalf("expected token refill after sleep")
	}

	// Force stale sweep coverage
	l.sweptAt = time.Now().Add(-2 * time.Minute)
	if val, ok := l.buckets.Load("1.2.3.4"); ok {
		tb := val.(*TokenBucket)
		tb.mu.Lock()
		tb.lastRefill = time.Now().Add(-20 * time.Minute)
		tb.mu.Unlock()
	}
	l.maybeSweep()
	if _, ok := l.buckets.Load("1.2.3.4"); ok {
		t.Fatalf("expected stale bucket evicted by maybeSweep")
	}
}

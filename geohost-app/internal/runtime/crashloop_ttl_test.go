package runtime

import (
	"errors"
	"testing"
	"time"
)

func TestCrashLoopOpenExpiresAfterTTL(t *testing.T) {
	g := NewCrashLoopGuard()
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	g.nowFn = func() time.Time { return now }

	for i := 0; i < defaultCrashLoopMaxFailures; i++ {
		g.RecordFailure(1, errors.New("docker start abc: No such container"))
	}
	if snap := g.Snapshot(); len(snap) != 1 || snap[0].State != "open" {
		t.Fatalf("expected open circuit, got %+v", snap)
	}

	// Advance past openTTL (30m) with no further failures
	now = now.Add(defaultCrashLoopOpenTTL + time.Second)
	if snap := g.Snapshot(); len(snap) != 0 {
		t.Fatalf("expected open circuit to expire after TTL, got %+v", snap)
	}
	if ok, _, st := g.ShouldAllowRestart(1); !ok || st.State != "closed" {
		t.Fatalf("expected closed after expiry, got ok=%v st=%+v", ok, st)
	}
}

func TestIsContainerNotFound(t *testing.T) {
	if !IsContainerNotFound(errors.New("Error response from daemon: No such container: 946fe8f6f04b")) {
		t.Fatal("expected true for no such container")
	}
	if !IsContainerNotFound(errors.New("error: no such object: xyz")) {
		t.Fatal("expected true for no such object")
	}
	if IsContainerNotFound(errors.New("connection refused")) {
		t.Fatal("expected false for unrelated error")
	}
	if IsContainerNotFound(nil) {
		t.Fatal("expected false for nil")
	}
}

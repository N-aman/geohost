package runtime

import (
	"errors"
	"testing"
	"time"
)

func TestCrashLoopGuardBackoffAndTrip(t *testing.T) {
	g := NewCrashLoopGuard()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	g.nowFn = func() time.Time { return now }

	// Initially closed & allowed
	allowed, _, st := g.ShouldAllowRestart(42)
	if !allowed || st.State != "closed" {
		t.Fatalf("expected initial state allowed/closed, got allowed=%v state=%s", allowed, st.State)
	}

	// First 4 failures back off exponentially without tripping open
	var newly bool
	for i := 1; i <= 4; i++ {
		newly, st = g.RecordFailure(42, errors.New("exit 1"))
		if newly || st.State != "backoff" {
			t.Fatalf("failure %d: expected backoff (not newly tripped), got newly=%v state=%s", i, newly, st.State)
		}
		allowed, wait, _ := g.ShouldAllowRestart(42)
		if allowed || wait <= 0 {
			t.Fatalf("failure %d: expected immediate retry blocked, got allowed=%v wait=%v", i, allowed, wait)
		}
		now = now.Add(wait + time.Second)
	}

	// 5th failure trips open
	newly, st = g.RecordFailure(42, errors.New("oom killed"))
	if !newly || st.State != "open" || st.TrippedCount != 1 {
		t.Fatalf("expected trip open on 5th failure, got newly=%v status=%+v", newly, st)
	}

	// Snapshot reports open project
	snap := g.Snapshot()
	if len(snap) != 1 || snap[0].ProjectID != 42 || snap[0].State != "open" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// Success resets state completely
	g.RecordSuccess(42)
	allowed, _, st = g.ShouldAllowRestart(42)
	if !allowed || st.State != "closed" {
		t.Fatalf("expected reset to closed after success, got allowed=%v state=%s", allowed, st.State)
	}
}

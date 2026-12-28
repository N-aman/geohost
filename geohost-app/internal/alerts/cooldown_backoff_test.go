package alerts

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRepeatCooldownBackoffAndResolved(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf = make([]byte, 2048)
		n, _ := r.Body.Read(buf)
		mu.Lock()
		bodies = append(bodies, string(buf[:n]))
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	e := NewEngine(srv.URL, "")
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	e.nowFn = func() time.Time { return now }

	bad := SignalSnapshot{
		CrashLoopOpenProjects: 1,
		CrashLoopDetail:       "bloomberg-terminal (#1): No such container",
		DiskFreePct:           50,
	}

	// 1st tick fires immediately with project detail
	if fired := e.Tick(context.Background(), bad); len(fired) != 1 || !strings.Contains(fired[0].Detail, "bloomberg-terminal") {
		t.Fatalf("expected initial crash_loop alert with detail, got %+v", fired)
	}

	// +14m: still suppressed
	now = now.Add(14 * time.Minute)
	if fired := e.Tick(context.Background(), bad); len(fired) != 0 {
		t.Fatalf("expected suppressed at +14m, got %+v", fired)
	}

	// +16m: 2nd alert fires (after 15m base cooldown)
	now = now.Add(2 * time.Minute)
	if fired := e.Tick(context.Background(), bad); len(fired) != 1 {
		t.Fatalf("expected 2nd repeat at +16m, got %+v", fired)
	}

	// +30m after 2nd alert: must STILL be suppressed (backed off to 4x = 1h!)
	now = now.Add(30 * time.Minute)
	if fired := e.Tick(context.Background(), bad); len(fired) != 0 {
		t.Fatalf("expected 1h backoff suppression, got %+v", fired)
	}

	// +31m more (61m since 2nd alert): 3rd alert fires
	now = now.Add(31 * time.Minute)
	if fired := e.Tick(context.Background(), bad); len(fired) != 1 {
		t.Fatalf("expected 3rd repeat after 1h backoff, got %+v", fired)
	}

	// Condition clears -> emits RESOLVED notice once
	good := SignalSnapshot{DiskFreePct: 50}
	fired := e.Tick(context.Background(), good)
	if len(fired) != 1 || fired[0].Severity != Severity("resolved") {
		t.Fatalf("expected single resolved alert, got %+v", fired)
	}

	// Next healthy tick stays silent
	now = now.Add(time.Minute)
	if fired := e.Tick(context.Background(), good); len(fired) != 0 {
		t.Fatalf("expected silence after resolved, got %+v", fired)
	}
}

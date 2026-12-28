package runtime

import (
	"sync"
	"time"
)

const (
	defaultCrashLoopMaxFailures = 5
	defaultCrashLoopWindow      = 10 * time.Minute
	defaultCrashLoopMaxBackoff  = 5 * time.Minute
	defaultCrashLoopOpenTTL     = 30 * time.Minute
)

// CrashLoopStatus summarizes the crash-loop circuit state for one project.
type CrashLoopStatus struct {
	ProjectID    int64     `json:"project_id"`
	Failures     int       `json:"failures"`
	State        string    `json:"state"` // closed | backoff | open
	LastError    string    `json:"last_error,omitempty"`
	LastFailure  time.Time `json:"last_failure,omitempty"`
	NextRetryAt  time.Time `json:"next_retry_at,omitempty"`
	TrippedCount int       `json:"tripped_count"`
}

type crashEntry struct {
	failures     int
	firstFailure time.Time
	lastFailure  time.Time
	nextRetryAt  time.Time
	lastError    string
	open         bool
	trippedCount int
}

// CrashLoopGuard prevents crashing tenant containers from thrashing Docker/gVisor
// and starving healthy neighbors via repeated blind restart attempts.
type CrashLoopGuard struct {
	mu          sync.Mutex
	entries     map[int64]*crashEntry
	maxFailures int
	window      time.Duration
	maxBackoff  time.Duration
	openTTL     time.Duration
	nowFn       func() time.Time
}

func NewCrashLoopGuard() *CrashLoopGuard {
	return &CrashLoopGuard{
		entries:     make(map[int64]*crashEntry),
		maxFailures: defaultCrashLoopMaxFailures,
		window:      defaultCrashLoopWindow,
		maxBackoff:  defaultCrashLoopMaxBackoff,
		openTTL:     defaultCrashLoopOpenTTL,
		nowFn:       time.Now,
	}
}

// ShouldAllowRestart reports whether an automatic wake/restart attempt is permitted.
func (g *CrashLoopGuard) ShouldAllowRestart(projectID int64) (bool, time.Duration, CrashLoopStatus) {
	if g == nil || projectID <= 0 {
		return true, 0, CrashLoopStatus{ProjectID: projectID, State: "closed"}
	}
	now := g.nowFn()
	g.mu.Lock()
	defer g.mu.Unlock()

	e, ok := g.entries[projectID]
	if !ok {
		return true, 0, CrashLoopStatus{ProjectID: projectID, State: "closed"}
	}
	if (!e.open && now.Sub(e.firstFailure) > g.window) || (e.open && g.openTTL > 0 && now.Sub(e.lastFailure) > g.openTTL) {
		delete(g.entries, projectID)
		return true, 0, CrashLoopStatus{ProjectID: projectID, State: "closed"}
	}
	if now.Before(e.nextRetryAt) {
		state := "backoff"
		if e.open {
			state = "open"
		}
		return false, e.nextRetryAt.Sub(now), CrashLoopStatus{
			ProjectID:    projectID,
			Failures:     e.failures,
			State:        state,
			LastError:    e.lastError,
			LastFailure:  e.lastFailure,
			NextRetryAt:  e.nextRetryAt,
			TrippedCount: e.trippedCount,
		}
	}
	state := "closed"
	if e.open {
		state = "open"
	} else if e.failures > 0 {
		state = "backoff"
	}
	return true, 0, CrashLoopStatus{
		ProjectID:    projectID,
		Failures:     e.failures,
		State:        state,
		LastError:    e.lastError,
		LastFailure:  e.lastFailure,
		NextRetryAt:  e.nextRetryAt,
		TrippedCount: e.trippedCount,
	}
}

// RecordFailure records a failed container start/readiness attempt and returns
// (newlyTripped, currentStatus).
func (g *CrashLoopGuard) RecordFailure(projectID int64, err error) (bool, CrashLoopStatus) {
	if g == nil || projectID <= 0 {
		return false, CrashLoopStatus{ProjectID: projectID, State: "closed"}
	}
	now := g.nowFn()
	msg := ""
	if err != nil {
		msg = err.Error()
		if len(msg) > 200 {
			msg = msg[:200]
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	e, ok := g.entries[projectID]
	if !ok || now.Sub(e.firstFailure) > g.window {
		e = &crashEntry{firstFailure: now}
		g.entries[projectID] = e
	}
	e.failures++
	e.lastFailure = now
	e.lastError = msg

	backoff := crashLoopBackoff(e.failures, g.maxBackoff)
	e.nextRetryAt = now.Add(backoff)

	newlyTripped := false
	if !e.open && e.failures >= g.maxFailures {
		e.open = true
		e.trippedCount++
		newlyTripped = true
	}

	state := "backoff"
	if e.open {
		state = "open"
	}
	return newlyTripped, CrashLoopStatus{
		ProjectID:    projectID,
		Failures:     e.failures,
		State:        state,
		LastError:    e.lastError,
		LastFailure:  e.lastFailure,
		NextRetryAt:  e.nextRetryAt,
		TrippedCount: e.trippedCount,
	}
}

// RecordSuccess clears failure history after a healthy wake/start.
func (g *CrashLoopGuard) RecordSuccess(projectID int64) {
	if g == nil || projectID <= 0 {
		return
	}
	g.mu.Lock()
	delete(g.entries, projectID)
	g.mu.Unlock()
}

// Snapshot returns current non-closed crash-loop entries for observability,
// pruning expired open circuits so idle projects do not alert indefinitely.
func (g *CrashLoopGuard) Snapshot() []CrashLoopStatus {
	if g == nil {
		return nil
	}
	now := g.nowFn()
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]CrashLoopStatus, 0, len(g.entries))
	for id, e := range g.entries {
		if (!e.open && now.Sub(e.firstFailure) > g.window) || (e.open && g.openTTL > 0 && now.Sub(e.lastFailure) > g.openTTL) {
			delete(g.entries, id)
			continue
		}
		state := "backoff"
		if e.open {
			state = "open"
		}
		out = append(out, CrashLoopStatus{
			ProjectID:    id,
			Failures:     e.failures,
			State:        state,
			LastError:    e.lastError,
			LastFailure:  e.lastFailure,
			NextRetryAt:  e.nextRetryAt,
			TrippedCount: e.trippedCount,
		})
	}
	return out
}

func crashLoopBackoff(failures int, maxBackoff time.Duration) time.Duration {
	schedule := []time.Duration{
		5 * time.Second,
		15 * time.Second,
		45 * time.Second,
		2 * time.Minute,
		5 * time.Minute,
	}
	idx := failures - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(schedule) {
		idx = len(schedule) - 1
	}
	d := schedule[idx]
	if d > maxBackoff {
		return maxBackoff
	}
	return d
}

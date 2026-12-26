// Package breaker enforces real-time per-project hard spend/egress/RPM circuit
// breakers in the edge proxy so runaway traffic, bots, or DDoS spikes trigger
// deterministic throttling, fallback pages, or container suspension immediately.
package breaker

import (
	"sync"
	"time"
)

type Policy struct {
	MaxRequestsPerMin int    `json:"max_requests_per_min"` // 0 = unlimited
	MaxEgressMB       int64  `json:"max_egress_mb"`        // 0 = unlimited (per 30-day rolling window / reset)
	Action            string `json:"action"`               // "throttle" | "fallback" | "suspend"
}

type Snapshot struct {
	ProjectID      int64     `json:"project_id"`
	RequestsThisMin int      `json:"requests_this_min"`
	TotalRequests  int64     `json:"total_requests"`
	EgressBytes    int64     `json:"egress_bytes"`
	EgressMB       float64   `json:"egress_mb"`
	Tripped        bool      `json:"tripped"`
	TripReason     string    `json:"trip_reason,omitempty"`
	TrippedAt      time.Time `json:"tripped_at,omitempty"`
	WindowStart    time.Time `json:"window_start"`
}

type projectState struct {
	windowStart     time.Time
	requestsThisMin int
	totalRequests   int64
	egressBytes     int64
	tripped         bool
	tripReason      string
	trippedAt       time.Time
}

// Manager tracks atomic per-project rate and egress counters in memory.
type Manager struct {
	mu     sync.Mutex
	states map[int64]*projectState
}

func NewManager() *Manager {
	return &Manager{
		states: make(map[int64]*projectState),
	}
}

func (m *Manager) getOrCreate(projectID int64, now time.Time) *projectState {
	st, ok := m.states[projectID]
	if !ok {
		st = &projectState{windowStart: now}
		m.states[projectID] = st
	}
	if now.Sub(st.windowStart) >= time.Minute {
		st.windowStart = now
		st.requestsThisMin = 0
	}
	return st
}

// Seed restores persisted egress totals on startup.
func (m *Manager) Seed(projectID int64, egressBytes int64, tripped bool, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.getOrCreate(projectID, time.Now().UTC())
	st.egressBytes = egressBytes
	st.tripped = tripped
	st.tripReason = reason
	if tripped {
		st.trippedAt = time.Now().UTC()
	}
}

// AllowResult reports whether a request may proceed through the edge proxy.
type AllowResult struct {
	Allowed      bool
	StatusCode   int
	Reason       string
	NewlyTripped bool
	Action       string
}

// CheckAndCount verifies policy BEFORE forwarding a request and increments counters.
func (m *Manager) CheckAndCount(projectID int64, policy Policy) AllowResult {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now().UTC()
	st := m.getOrCreate(projectID, now)

	if st.tripped {
		code := 503
		if policy.Action == "throttle" {
			code = 429
		}
		return AllowResult{Allowed: false, StatusCode: code, Reason: st.tripReason, Action: policy.Action}
	}

	// Hard egress cap check
	if policy.MaxEgressMB > 0 {
		capBytes := policy.MaxEgressMB * 1024 * 1024
		if st.egressBytes >= capBytes {
			st.tripped = true
			st.tripReason = "Hard egress bandwidth cap exceeded"
			st.trippedAt = now
			return AllowResult{Allowed: false, StatusCode: 503, Reason: st.tripReason, NewlyTripped: true, Action: policy.Action}
		}
	}

	st.requestsThisMin++
	st.totalRequests++

	// Per-minute RPM cap check
	if policy.MaxRequestsPerMin > 0 && st.requestsThisMin > policy.MaxRequestsPerMin {
		return AllowResult{Allowed: false, StatusCode: 429, Reason: "Per-project rate limit exceeded", Action: "throttle"}
	}

	return AllowResult{Allowed: true}
}

// RecordEgress adds exact response bytes sent to clients and trips immediately if cap is crossed.
func (m *Manager) RecordEgress(projectID int64, bytesSent int64, policy Policy) (newlyTripped bool, totalBytes int64) {
	if bytesSent <= 0 {
		return false, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now().UTC()
	st := m.getOrCreate(projectID, now)
	st.egressBytes += bytesSent
	totalBytes = st.egressBytes

	if !st.tripped && policy.MaxEgressMB > 0 && st.egressBytes >= policy.MaxEgressMB*1024*1024 {
		st.tripped = true
		st.tripReason = "Hard egress bandwidth cap exceeded"
		st.trippedAt = now
		newlyTripped = true
	}
	return newlyTripped, totalBytes
}

// Reset clears a tripped breaker and zeroes egress/RPM counters.
func (m *Manager) Reset(projectID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.states[projectID] = &projectState{windowStart: time.Now().UTC()}
}

// Snapshot returns current metrics for API dashboards.
func (m *Manager) Snapshot(projectID int64) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	st := m.getOrCreate(projectID, now)
	return Snapshot{
		ProjectID:       projectID,
		RequestsThisMin: st.requestsThisMin,
		TotalRequests:   st.totalRequests,
		EgressBytes:     st.egressBytes,
		EgressMB:        float64(st.egressBytes) / (1024.0 * 1024.0),
		Tripped:         st.tripped,
		TripReason:      st.tripReason,
		TrippedAt:       st.trippedAt,
		WindowStart:     st.windowStart,
	}
}

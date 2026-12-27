package edgeproxy

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// CanaryHealth tracks sliding-window SLO health for weighted canary rollouts
// and triggers automatic error-budget rollback when thresholds are breached.
type CanaryHealth struct {
	ProjectID         int64     `json:"project_id"`
	StableRequests    int       `json:"stable_requests"`
	Stable5xx         int       `json:"stable_5xx"`
	CanaryRequests    int       `json:"canary_requests"`
	Canary5xx         int       `json:"canary_5xx"`
	CanaryErrorRate   float64   `json:"canary_error_rate_pct"`
	ShadowRequests    int64     `json:"shadow_requests"`
	ShadowErrors      int64     `json:"shadow_errors"`
	ShadowAvgMS       int64     `json:"shadow_avg_ms"`
	AutoRolledBack    bool      `json:"auto_rolled_back"`
	LastRollbackAt    time.Time `json:"last_rollback_at,omitempty"`
	LastRollbackWhy   string    `json:"last_rollback_why,omitempty"`
	MinSampleSize     int       `json:"min_sample_size"`
	MaxErrorBudgetPct float64   `json:"max_error_budget_pct"`
}

type canarySample struct {
	ts     time.Time
	status int
}

type projectCanaryState struct {
	stable          []canarySample
	canary          []canarySample
	shadowReqs      int64
	shadowErrs      int64
	shadowTotalMS   int64
	autoRolledBack  bool
	lastRollbackAt  time.Time
	lastRollbackWhy string
}

const (
	canaryWindow      = 5 * time.Minute
	canaryMinSamples  = 50
	canaryMaxErrorPct = 5.0
	shadowWorkers     = 4
	shadowQueueSize   = 64
	shadowTimeout     = 2 * time.Second
)

type shadowJob struct {
	projectID int64
	targetURL *url.URL
	method    string
	path      string
	query     string
	host      string
	headers   http.Header
}

// CanaryController manages sliding-window canary error budgets and a bounded
// read-only shadow traffic mirroring worker pool (zero mutation risk).
type CanaryController struct {
	mu      sync.Mutex
	states  map[int64]*projectCanaryState
	queue   chan shadowJob
	dropped atomic.Int64
}

func NewCanaryController() *CanaryController {
	cc := &CanaryController{
		states: make(map[int64]*projectCanaryState),
		queue:  make(chan shadowJob, shadowQueueSize),
	}
	for i := 0; i < shadowWorkers; i++ {
		go cc.runShadowWorker()
	}
	return cc
}

func (cc *CanaryController) stateLocked(projectID int64) *projectCanaryState {
	st := cc.states[projectID]
	if st == nil {
		st = &projectCanaryState{}
		cc.states[projectID] = st
	}
	return st
}

// Record records a live request outcome on stable or canary. It returns
// (shouldRollback=true, reason) exactly when the canary breaches its error budget
// over at least canaryMinSamples requests within canaryWindow.
func (cc *CanaryController) Record(projectID int64, track string, status int) (bool, string) {
	if cc == nil || projectID <= 0 {
		return false, ""
	}
	now := time.Now().UTC()
	cutoff := now.Add(-canaryWindow)

	cc.mu.Lock()
	defer cc.mu.Unlock()
	st := cc.stateLocked(projectID)
	s := canarySample{ts: now, status: status}

	if track == "canary" {
		st.canary = trimSamples(append(st.canary, s), cutoff)
		if len(st.canary) >= canaryMinSamples && !st.autoRolledBack {
			errs := count5xx(st.canary)
			rate := float64(errs) * 100.0 / float64(len(st.canary))
			if rate > canaryMaxErrorPct {
				st.autoRolledBack = true
				st.lastRollbackAt = now
				st.lastRollbackWhy = "canary 5xx error budget exceeded"
				return true, st.lastRollbackWhy
			}
		}
		return false, ""
	}

	st.stable = trimSamples(append(st.stable, s), cutoff)
	return false, ""
}

// ResetRollback clears the auto-rollback latch when a fresh canary is started.
func (cc *CanaryController) ResetRollback(projectID int64) {
	if cc == nil {
		return
	}
	cc.mu.Lock()
	defer cc.mu.Unlock()
	st := cc.stateLocked(projectID)
	st.canary = nil
	st.autoRolledBack = false
	st.lastRollbackWhy = ""
}

// MaybeMirror asynchronously forks safe, idempotent read-only requests
// (GET / HEAD / OPTIONS only) to a canary/shadow port using a bounded pool.
func (cc *CanaryController) MaybeMirror(projectID int64, targetURL *url.URL, origHost string, r *http.Request) bool {
	if cc == nil || targetURL == nil || r == nil {
		return false
	}
	// Safety invariant: NEVER mirror mutating HTTP methods (POST/PUT/PATCH/DELETE)
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	default:
		return false
	}
	// Avoid shadowing internal loops
	if r.Header.Get("X-GeoHost-Shadow") == "1" {
		return false
	}
	hdr := make(http.Header, 4)
	for _, k := range []string{"Accept", "Accept-Language", "User-Agent"} {
		if v := r.Header.Get(k); v != "" {
			hdr.Set(k, v)
		}
	}
	hdr.Set("X-GeoHost-Shadow", "1")
	job := shadowJob{
		projectID: projectID,
		targetURL: targetURL,
		method:    r.Method,
		path:      r.URL.Path,
		query:     r.URL.RawQuery,
		host:      origHost,
		headers:   hdr,
	}
	select {
	case cc.queue <- job:
		return true
	default:
		cc.dropped.Add(1)
		return false
	}
}

func (cc *CanaryController) runShadowWorker() {
	client := &http.Client{Timeout: shadowTimeout}
	for job := range cc.queue {
		ctx, cancel := context.WithTimeout(context.Background(), shadowTimeout)
		u := *job.targetURL
		u.Path = job.path
		u.RawQuery = job.query
		req, err := http.NewRequestWithContext(ctx, job.method, u.String(), nil)
		if err != nil {
			cancel()
			continue
		}
		req.Host = job.host
		req.Header = job.headers
		start := time.Now()
		resp, err := client.Do(req)
		dur := time.Since(start).Milliseconds()
		status := 502
		if err == nil && resp != nil {
			status = resp.StatusCode
			_ = resp.Body.Close()
		}
		cancel()

		cc.mu.Lock()
		st := cc.stateLocked(job.projectID)
		st.shadowReqs++
		st.shadowTotalMS += dur
		if err != nil || status >= 500 {
			st.shadowErrs++
		}
		cc.mu.Unlock()
	}
}

// Snapshot returns current sliding-window canary & shadow health metrics.
func (cc *CanaryController) Snapshot(projectID int64) CanaryHealth {
	out := CanaryHealth{
		ProjectID:         projectID,
		MinSampleSize:     canaryMinSamples,
		MaxErrorBudgetPct: canaryMaxErrorPct,
	}
	if cc == nil {
		return out
	}
	cutoff := time.Now().UTC().Add(-canaryWindow)
	cc.mu.Lock()
	defer cc.mu.Unlock()
	st := cc.states[projectID]
	if st == nil {
		return out
	}
	st.stable = trimSamples(st.stable, cutoff)
	st.canary = trimSamples(st.canary, cutoff)
	out.StableRequests = len(st.stable)
	out.Stable5xx = count5xx(st.stable)
	out.CanaryRequests = len(st.canary)
	out.Canary5xx = count5xx(st.canary)
	if out.CanaryRequests > 0 {
		out.CanaryErrorRate = float64(out.Canary5xx) * 100.0 / float64(out.CanaryRequests)
	}
	out.ShadowRequests = st.shadowReqs
	out.ShadowErrors = st.shadowErrs
	if st.shadowReqs > 0 {
		out.ShadowAvgMS = st.shadowTotalMS / st.shadowReqs
	}
	out.AutoRolledBack = st.autoRolledBack
	out.LastRollbackAt = st.lastRollbackAt
	out.LastRollbackWhy = st.lastRollbackWhy
	return out
}

func trimSamples(list []canarySample, cutoff time.Time) []canarySample {
	idx := 0
	for idx < len(list) && list[idx].ts.Before(cutoff) {
		idx++
	}
	if idx > 0 {
		list = append([]canarySample(nil), list[idx:]...)
	}
	if len(list) > 2000 {
		list = append([]canarySample(nil), list[len(list)-2000:]...)
	}
	return list
}

func count5xx(list []canarySample) int {
	n := 0
	for _, s := range list {
		if s.status >= 500 {
			n++
		}
	}
	return n
}

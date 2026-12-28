// Package alerts implements a zero-overhead, in-process alerting engine that
// replaces a heavy external Alertmanager stack (~500 MB RAM) with native Go
// rule evaluation, cooldown deduplication, and HMAC-SHA256 signed webhooks.
package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultCooldown = 15 * time.Minute
	maxHistory      = 50
)

type Severity string

const (
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// SignalSnapshot captures current host & platform health signals for one evaluation tick.
type SignalSnapshot struct {
	CrashLoopOpenProjects int
	CrashLoopDetail       string // optional context, e.g. "bloomberg-terminal (#1): No such container"
	PSIMemSomeAvg10       float64
	PSIMemFullAvg10       float64
	DiskFreePct           float64 // 0..100; negative means unavailable
	EdgeRequests          int
	Edge5xx               int
	LatestBackupAgeHours  float64 // negative means no backup found
	BackupDirConfigured   bool
}

// Alert represents a fired or active operational alert.
type Alert struct {
	Key       string    `json:"key"`
	Severity  Severity  `json:"severity"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail"`
	FiredAt   time.Time `json:"fired_at"`
	Delivered bool      `json:"delivered"`
	LastError string    `json:"last_error,omitempty"`
}

// Snapshot is returned by GET /admin/alerts.
type Snapshot struct {
	WebhookConfigured bool    `json:"webhook_configured"`
	LastEvaluatedAt   string  `json:"last_evaluated_at,omitempty"`
	Active            []Alert `json:"active"`
	History           []Alert `json:"history"`
}

// Engine evaluates health rules, deduplicates alerts via cooldown windows, and
// dispatches HMAC-SHA256 signed JSON webhooks.
type Engine struct {
	webhookURL    string
	webhookSecret string
	cooldown      time.Duration
	client        *http.Client
	nowFn         func() time.Time

	mu              sync.Mutex
	lastFired       map[string]time.Time
	repeatCount     map[string]int
	active          []Alert
	history         []Alert
	lastEvaluatedAt time.Time
	OnRecord        func(Alert)
}

func NewEngine(webhookURL, webhookSecret string) *Engine {
	return &Engine{
		webhookURL:    strings.TrimSpace(webhookURL),
		webhookSecret: strings.TrimSpace(webhookSecret),
		cooldown:      defaultCooldown,
		client:        &http.Client{Timeout: 8 * time.Second},
		nowFn:         time.Now,
		lastFired:     make(map[string]time.Time),
		repeatCount:   make(map[string]int),
		active:        []Alert{},
		history:       []Alert{},
	}
}

// EvaluateSignals checks all built-in rules deterministically against s.
func EvaluateSignals(s SignalSnapshot) []Alert {
	now := time.Now().UTC()
	var fired []Alert

	if s.CrashLoopOpenProjects > 0 {
		detail := fmt.Sprintf("%d project(s) blocked by crash-loop backoff after repeated startup failures", s.CrashLoopOpenProjects)
		if d := strings.TrimSpace(s.CrashLoopDetail); d != "" {
			detail += " — " + d
		}
		fired = append(fired, Alert{
			Key:      "crash_loop_open",
			Severity: SeverityCritical,
			Title:    "Container crash-loop circuit open",
			Detail:   detail,
			FiredAt:  now,
		})
	}
	if s.PSIMemFullAvg10 >= 10.0 {
		fired = append(fired, Alert{
			Key:      "psi_memory_critical",
			Severity: SeverityCritical,
			Title:    "Host memory stall critical (Linux PSI)",
			Detail:   fmt.Sprintf("mem_full_avg10=%.2f%% (threshold 10%%)", s.PSIMemFullAvg10),
			FiredAt:  now,
		})
	} else if s.PSIMemSomeAvg10 >= 30.0 {
		fired = append(fired, Alert{
			Key:      "psi_memory_warning",
			Severity: SeverityWarning,
			Title:    "Elevated host memory pressure (Linux PSI)",
			Detail:   fmt.Sprintf("mem_some_avg10=%.2f%% (threshold 30%%)", s.PSIMemSomeAvg10),
			FiredAt:  now,
		})
	}
	if s.DiskFreePct >= 0 {
		if s.DiskFreePct < 8.0 {
			fired = append(fired, Alert{
				Key:      "disk_space_critical",
				Severity: SeverityCritical,
				Title:    "Disk space critically low",
				Detail:   fmt.Sprintf("%.1f%% free disk remaining (threshold 8%%)", s.DiskFreePct),
				FiredAt:  now,
			})
		} else if s.DiskFreePct < 15.0 {
			fired = append(fired, Alert{
				Key:      "disk_space_warning",
				Severity: SeverityWarning,
				Title:    "Disk space running low",
				Detail:   fmt.Sprintf("%.1f%% free disk remaining (threshold 15%%)", s.DiskFreePct),
				FiredAt:  now,
			})
		}
	}
	if s.EdgeRequests >= 20 {
		errPct := float64(s.Edge5xx) * 100.0 / float64(s.EdgeRequests)
		if errPct >= 5.0 {
			fired = append(fired, Alert{
				Key:      "edge_5xx_spike",
				Severity: SeverityWarning,
				Title:    "Edge 5xx error spike",
				Detail:   fmt.Sprintf("%d/%d (%.1f%%) requests returned 5xx in telemetry window", s.Edge5xx, s.EdgeRequests, errPct),
				FiredAt:  now,
			})
		}
	}
	if s.BackupDirConfigured {
		if s.LatestBackupAgeHours < 0 {
			fired = append(fired, Alert{
				Key:      "backup_missing",
				Severity: SeverityWarning,
				Title:    "No verified SQLite backups found",
				Detail:   "Expected geohost-*.db.gz backups in backup directory",
				FiredAt:  now,
			})
		} else if s.LatestBackupAgeHours > 30.0 {
			fired = append(fired, Alert{
				Key:      "backup_stale",
				Severity: SeverityWarning,
				Title:    "SQLite backup is stale",
				Detail:   fmt.Sprintf("Latest backup is %.1f hours old (threshold 30h)", s.LatestBackupAgeHours),
				FiredAt:  now,
			})
		}
	}
	return fired
}

// repeatCooldown escalates repeat notifications for persistently firing alerts
// (base -> 4x base -> 16x base, capped at 4h) so Discord isn't spammed every 15m.
func repeatCooldown(base time.Duration, count int) time.Duration {
	if base <= 0 {
		return 0
	}
	if count <= 1 {
		return base
	}
	mult := time.Duration(4)
	if count >= 3 {
		mult = 16
	}
	d := base * mult
	if maxCap := 4 * time.Hour; d > maxCap && base < maxCap {
		return maxCap
	}
	return d
}

// Tick evaluates s, updates active alert state, backs off repeated notifications
// for unchanged incidents, and emits a RESOLVED notice when a fired alert clears.
func (e *Engine) Tick(ctx context.Context, s SignalSnapshot) []Alert {
	now := e.nowFn().UTC()
	active := EvaluateSignals(s)
	activeKeys := make(map[string]Alert, len(active))
	for _, a := range active {
		activeKeys[a.Key] = a
	}

	var toDispatch []Alert
	e.mu.Lock()
	e.lastEvaluatedAt = now
	prevActive := e.active
	e.active = active
	if e.repeatCount == nil {
		e.repeatCount = make(map[string]int)
	}
	for _, prev := range prevActive {
		if _, still := activeKeys[prev.Key]; !still {
			if _, wasFired := e.lastFired[prev.Key]; wasFired {
				delete(e.lastFired, prev.Key)
				delete(e.repeatCount, prev.Key)
				toDispatch = append(toDispatch, Alert{
					Key:      prev.Key,
					Severity: Severity("resolved"),
					Title:    prev.Title + " (cleared)",
					Detail:   "Condition is no longer active.",
					FiredAt:  now,
				})
			}
		}
	}
	for _, a := range active {
		last, ok := e.lastFired[a.Key]
		wait := repeatCooldown(e.cooldown, e.repeatCount[a.Key])
		if !ok || now.Sub(last) >= wait {
			e.lastFired[a.Key] = now
			e.repeatCount[a.Key]++
			toDispatch = append(toDispatch, a)
		}
	}
	e.mu.Unlock()

	for i := range toDispatch {
		delivered, errMsg := e.dispatch(ctx, toDispatch[i])
		toDispatch[i].Delivered = delivered
		toDispatch[i].LastError = errMsg
		e.recordHistory(toDispatch[i])
	}
	return toDispatch
}

// SendTest dispatches a synthetic alert immediately (bypassing cooldown).
func (e *Engine) SendTest(ctx context.Context) Alert {
	a := Alert{
		Key:      "test_alert",
		Severity: SeverityWarning,
		Title:    "GeoHost alert test",
		Detail:   "Synthetic test alert triggered by admin to verify webhook delivery.",
		FiredAt:  e.nowFn().UTC(),
	}
	a.Delivered, a.LastError = e.dispatch(ctx, a)
	e.recordHistory(a)
	return a
}

// Snapshot returns current active alerts and history.
func (e *Engine) Snapshot() Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := Snapshot{
		WebhookConfigured: e.webhookURL != "",
		Active:            append([]Alert{}, e.active...),
		History:           append([]Alert{}, e.history...),
	}
	if !e.lastEvaluatedAt.IsZero() {
		out.LastEvaluatedAt = e.lastEvaluatedAt.Format(time.RFC3339)
	}
	return out
}

func (e *Engine) recordHistory(a Alert) {
	e.mu.Lock()
	e.history = append([]Alert{a}, e.history...)
	if len(e.history) > maxHistory {
		e.history = e.history[:maxHistory]
	}
	cb := e.OnRecord
	e.mu.Unlock()
	if cb != nil {
		cb(a)
	}
}

func (e *Engine) dispatch(ctx context.Context, a Alert) (bool, string) {
	if e.webhookURL == "" {
		return false, "GEOHOST_ALERT_WEBHOOK_URL not configured"
	}
	summary := fmt.Sprintf("[GeoHost %s] %s — %s", strings.ToUpper(string(a.Severity)), a.Title, a.Detail)
	payload, _ := json.Marshal(map[string]any{
		"source":   "geohost",
		"key":      a.Key,
		"severity": a.Severity,
		"title":    a.Title,
		"detail":   a.Detail,
		"text":     summary, // Slack-compatible
		"content":  summary, // Discord-compatible
		"fired_at": a.FiredAt.Format(time.RFC3339),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.webhookURL, bytes.NewReader(payload))
	if err != nil {
		return false, err.Error()
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "GeoHost-Alerts/1.0")
	if e.webhookSecret != "" {
		mac := hmac.New(sha256.New, []byte(e.webhookSecret))
		mac.Write(payload)
		req.Header.Set("X-GeoHost-Alert-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return false, fmt.Sprintf("webhook returned HTTP %d", resp.StatusCode)
	}
	return true, ""
}

// Start runs the alerting loop every 60 seconds until ctx is canceled.
func (e *Engine) Start(ctx context.Context, gather func() SignalSnapshot) {
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		// Initial check 15s after boot so startup completes cleanly first
		initTimer := time.NewTimer(15 * time.Second)
		defer initTimer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-initTimer.C:
			if fired := e.Tick(ctx, gather()); len(fired) > 0 {
				slog.Warn("alerts triggered on initial check", "count", len(fired))
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if fired := e.Tick(ctx, gather()); len(fired) > 0 {
					slog.Warn("alerts triggered", "count", len(fired))
				}
			}
		}
	}()
}

// LatestBackupAgeHours inspects backupDir for geohost-*.db.gz files and returns the age in hours.
func LatestBackupAgeHours(backupDir string) (float64, bool) {
	info, err := os.Stat(backupDir)
	if err != nil || !info.IsDir() {
		return -1, false
	}
	matches, err := filepath.Glob(filepath.Join(backupDir, "geohost-*.db.gz"))
	if err != nil || len(matches) == 0 {
		return -1, true
	}
	var newest time.Time
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	if newest.IsZero() {
		return -1, true
	}
	return time.Since(newest).Hours(), true
}

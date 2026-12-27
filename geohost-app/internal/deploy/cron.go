package deploy

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

// StartCronScheduler ticks once per minute and executes enabled project cron jobs
// directly against each running container's loopback port with X-GeoHost-Cron: 1.
func (m *Manager) tickCrons(ctx context.Context, utc time.Time) {
	crons, err := m.DB.ListAllEnabledCrons()
	if err != nil || len(crons) == 0 {
		return
	}
	for _, c := range crons {
		if runtime.CronMatches(c.Schedule, utc) {
			go func(job db.ProjectCron) {
				rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				defer cancel()
				_, _ = m.RunCronNow(rctx, job)
			}(c)
		}
	}
}

func (m *Manager) StartCronScheduler(ctx context.Context) {
	go func() {
		// Align loosely to minute boundaries
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		lastMinute := ""
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				utc := now.UTC()
				minKey := utc.Format("2006-01-02T15:04")
				if minKey == lastMinute {
					continue
				}
				lastMinute = minKey
				m.tickCrons(ctx, utc)
			}
		}
	}()
}

// RunCronNow triggers a single cron HTTP call directly against the project container.
func (m *Manager) RunCronNow(ctx context.Context, job db.ProjectCron) (int, int64) {
	if job.RuntimePort <= 0 {
		m.DB.UpdateCronRun(job.ID, 0, 0)
		return 0, 0
	}
	path := strings.TrimSpace(job.Path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	method := strings.ToUpper(strings.TrimSpace(job.Method))
	if method != http.MethodPost {
		method = http.MethodGet
	}
	target := fmt.Sprintf("http://127.0.0.1:%d%s", job.RuntimePort, path)
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		m.DB.UpdateCronRun(job.ID, 0, 0)
		return 0, 0
	}
	req.Header.Set("X-GeoHost-Cron", "1")
	req.Header.Set("User-Agent", "GeoHost-Cron/1.0")

	client := &http.Client{Timeout: 15 * time.Second}
	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		m.DB.UpdateCronRun(job.ID, 0, latency)
		return 0, latency
	}
	_ = resp.Body.Close()
	m.DB.UpdateCronRun(job.ID, resp.StatusCode, latency)
	return resp.StatusCode, latency
}

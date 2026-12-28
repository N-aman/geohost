package diag

import (
	"context"
	"log/slog"
	"time"

	"geohost/internal/db"
)

// StartDriftReconciler checks DB-vs-Docker container drift shortly after boot
// and periodically thereafter, logging structured alerts and recording audit entries.
func StartDriftReconciler(ctx context.Context, database *db.DB, interval time.Duration, inspect ContainerInspector) {
	if database == nil {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	run := func() {
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		drift, err := DetectDrift(rctx, database, inspect)
		if err != nil {
			slog.Warn("drift_reconcile_error", slog.String("err", err.Error()))
			return
		}
		for _, item := range drift {
			slog.Warn("container_drift_detected",
				slog.Int64("project_id", item.ProjectID),
				slog.String("subdomain", item.Subdomain),
				slog.String("container_id", item.ContainerID),
				slog.String("db_status", item.DBStatus),
				slog.String("issue", item.Issue),
			)
			pid := item.ProjectID
			database.RecordAuditLog(&pid, "runtime.drift_detected", nil, item.Issue+" "+item.ContainerID)
			_ = database.RecordOpsEvent("drift_reconciler", &pid, "warning", item.Issue, item.Subdomain+" "+item.ContainerID+" ("+item.DBStatus+")")
		}
	}
	go func() {
		initTimer := time.NewTimer(20 * time.Second)
		defer initTimer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-initTimer.C:
			run()
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

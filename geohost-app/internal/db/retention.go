package db

import (
	"context"
	"fmt"
	"log"
	"time"
)

// RetentionPolicy defines automated GDPR/storage hygiene TTLs.
type RetentionPolicy struct {
	PageviewsMaxDays  int
	EngagementMaxDays int
	AuditLogMaxDays   int
}

// DefaultRetentionPolicy returns conservative production TTLs.
func DefaultRetentionPolicy() RetentionPolicy {
	return RetentionPolicy{
		PageviewsMaxDays:  180,
		EngagementMaxDays: 180,
		AuditLogMaxDays:   365,
	}
}

// RetentionReport records row counts removed in one retention sweep.
type RetentionReport struct {
	SessionsDeleted   int64     `json:"sessions_deleted"`
	PageviewsDeleted  int64     `json:"pageviews_deleted"`
	EngagementDeleted int64     `json:"engagement_deleted"`
	AuditDeleted      int64     `json:"audit_deleted"`
	RanAt             time.Time `json:"ran_at"`
}

// RunRetentionPrune removes expired sessions and rows older than configured TTLs,
// then runs PRAGMA optimize so SQLite query planner statistics stay fresh.
func (d *DB) RunRetentionPrune(policy RetentionPolicy) (RetentionReport, error) {
	rep := RetentionReport{RanAt: time.Now().UTC()}
	if policy.PageviewsMaxDays <= 0 {
		policy.PageviewsMaxDays = 180
	}
	if policy.EngagementMaxDays <= 0 {
		policy.EngagementMaxDays = 180
	}
	if policy.AuditLogMaxDays <= 0 {
		policy.AuditLogMaxDays = 365
	}

	if res, err := d.conn.Exec(`DELETE FROM sessions WHERE expires_at < CURRENT_TIMESTAMP`); err == nil {
		rep.SessionsDeleted, _ = res.RowsAffected()
	} else {
		return rep, fmt.Errorf("pruning expired sessions: %w", err)
	}

	if res, err := d.conn.Exec(
		`DELETE FROM pageviews WHERE created_at < datetime('now', ?)`,
		fmt.Sprintf("-%d days", policy.PageviewsMaxDays),
	); err == nil {
		rep.PageviewsDeleted, _ = res.RowsAffected()
	} else {
		return rep, fmt.Errorf("pruning old pageviews: %w", err)
	}

	if res, err := d.conn.Exec(
		`DELETE FROM engagement_events WHERE created_at < datetime('now', ?)`,
		fmt.Sprintf("-%d days", policy.EngagementMaxDays),
	); err == nil {
		rep.EngagementDeleted, _ = res.RowsAffected()
	} else {
		return rep, fmt.Errorf("pruning old engagement_events: %w", err)
	}

	if res, err := d.conn.Exec(
		`DELETE FROM audit_log WHERE created_at < datetime('now', ?)`,
		fmt.Sprintf("-%d days", policy.AuditLogMaxDays),
	); err == nil {
		rep.AuditDeleted, _ = res.RowsAffected()
	} else {
		return rep, fmt.Errorf("pruning old audit_log: %w", err)
	}

	_, _ = d.conn.Exec(`PRAGMA optimize;`)
	return rep, nil
}

// StartRetentionScheduler runs RunRetentionPrune shortly after startup and once per day.
func (d *DB) StartRetentionScheduler(ctx context.Context, policy RetentionPolicy) {
	go func() {
		initial := time.NewTimer(5 * time.Minute)
		defer initial.Stop()
		select {
		case <-ctx.Done():
			return
		case <-initial.C:
			if rep, err := d.RunRetentionPrune(policy); err != nil {
				log.Printf("retention: prune error: %v", err)
			} else if rep.SessionsDeleted+rep.PageviewsDeleted+rep.EngagementDeleted+rep.AuditDeleted > 0 {
				log.Printf("retention: pruned sessions=%d pageviews=%d engagement=%d audit=%d",
					rep.SessionsDeleted, rep.PageviewsDeleted, rep.EngagementDeleted, rep.AuditDeleted)
			}
		}

		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if rep, err := d.RunRetentionPrune(policy); err != nil {
					log.Printf("retention: scheduled prune error: %v", err)
				} else {
					log.Printf("retention: scheduled sweep sessions=%d pageviews=%d engagement=%d audit=%d",
						rep.SessionsDeleted, rep.PageviewsDeleted, rep.EngagementDeleted, rep.AuditDeleted)
				}
			}
		}
	}()
}

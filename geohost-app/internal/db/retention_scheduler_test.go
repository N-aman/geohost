package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestRetentionPruneDefaultsAndScheduler(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "ret.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	uid, err := database.CreatePasswordUser("ret@example.com", "StrongPass99", "Ret")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := database.CreateProject(CreateProjectParams{OwnerID: &uid, Subdomain: "ret-app", ProjectType: "static", Status: "approved"})
	if err != nil {
		t.Fatal(err)
	}

	// Insert expired session + ancient analytics/audit rows
	if _, err := database.Conn().Exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ('deadhash', ?, datetime('now', '-2 days'))`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Conn().Exec(`INSERT INTO pageviews (project_id, visitor_hash, path, created_at) VALUES (?, 'vh1', '/', datetime('now', '-400 days'))`, pid); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Conn().Exec(`INSERT INTO engagement_events (project_id, visitor_hash, path, scroll_pct, duration_sec, created_at) VALUES (?, 'vh1', '/', 50, 12, datetime('now', '-400 days'))`, pid); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Conn().Exec(`INSERT INTO audit_log (project_id, action, created_at) VALUES (?, 'old.evt', datetime('now', '-500 days'))`, pid); err != nil {
		t.Fatal(err)
	}

	// Zero-value policy should apply safe defaults (180/180/365)
	rep, err := database.RunRetentionPrune(RetentionPolicy{})
	if err != nil {
		t.Fatalf("RunRetentionPrune failed: %v", err)
	}
	if rep.SessionsDeleted < 1 || rep.PageviewsDeleted < 1 || rep.EngagementDeleted < 1 || rep.AuditDeleted < 1 {
		t.Fatalf("expected deletions across all tables, got %+v", rep)
	}

	// Start and cancel scheduler cleanly
	ctx, cancel := context.WithCancel(context.Background())
	database.StartRetentionScheduler(ctx, DefaultRetentionPolicy())
	time.Sleep(15 * time.Millisecond)
	cancel()

	// Exercise additional DB query helpers & error branches
	if _, err := database.ListProjectsByRepo("nonexistent/repo"); err != nil {
		t.Fatalf("ListProjectsByRepo failed: %v", err)
	}
	if err := database.SetProjectVisibility(99999, uid, false); err == nil {
		t.Fatal("expected error updating non-existent project visibility")
	}
	if err := database.RejectProject(pid, "not pending"); err == nil {
		t.Fatal("expected error rejecting already approved project")
	}
	if err := database.UnsuspendProject(pid); err == nil {
		t.Fatal("expected error unsuspending non-suspended project")
	}
	if err := database.SetProjectNotifyWebhook(pid, "enc-url"); err != nil {
		t.Fatalf("SetProjectNotifyWebhook failed: %v", err)
	}
	if got, err := database.GetProjectNotifyWebhook(pid); err != nil || got != "enc-url" {
		t.Fatalf("GetProjectNotifyWebhook got=%q err=%v", got, err)
	}
	if _, _, err := database.ListActiveEgressAllowlistProjects(); err != nil {
		t.Fatalf("ListActiveEgressAllowlistProjects failed: %v", err)
	}
	if _, err := database.ListIdleRunningDynamicProjects(); err != nil {
		t.Fatalf("ListIdleRunningDynamicProjects failed: %v", err)
	}
	if _, err := database.GetProjectBackup(pid, 99999); err != nil {
		t.Logf("GetProjectBackup missing: %v", err)
	}
	if err := database.DeleteProjectCron(pid, 99999); err != nil {
		t.Logf("DeleteProjectCron missing: %v", err)
	}
	// Preview helpers
	if _, err := database.FindPreviewProject(pid, 42); err != nil {
		t.Fatalf("FindPreviewProject failed: %v", err)
	}
	if _, err := database.ListPreviews(pid); err != nil {
		t.Fatalf("ListPreviews failed: %v", err)
	}
}

package db

import (
	"testing"
	"time"
)

func TestDBRemainingCorePaths(t *testing.T) {
	d := setupTestDB(t)

	// Password user validation
	if _, err := d.CreatePasswordUser("bad", "StrongPass99", ""); err == nil {
		t.Fatal("expected invalid email error")
	}
	if _, err := d.CreatePasswordUser("ok@example.com", "short", ""); err == nil {
		t.Fatal("expected short password error")
	}

	uid, err := d.CreatePasswordUser("core@example.com", "StrongPass99", "")
	if err != nil {
		t.Fatalf("CreatePasswordUser: %v", err)
	}
	aid, err := d.CreatePasswordUser("admin@example.com", "StrongPass99", "Admin")
	if err != nil {
		t.Fatalf("CreatePasswordUser admin: %v", err)
	}
	_, _ = d.conn.Exec(`UPDATE users SET is_admin = 1 WHERE id = ?`, aid)

	// Admin auth success & Google user repeat/link/conflict
	if got, err := d.AuthAdmin("admin@example.com", "StrongPass99"); err != nil || got != aid {
		t.Fatalf("AuthAdmin valid failed: %d %v", got, err)
	}
	if _, err := d.AuthUser("missing@example.com", "x"); err != ErrInvalidCredentials {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
	gid, err := d.FindOrCreateGoogleUser("core@example.com", "g-core", "Core")
	if err != nil || gid != uid {
		t.Fatalf("expected Google linked to existing non-admin user: %d %v", gid, err)
	}
	if gid2, err := d.FindOrCreateGoogleUser("core@example.com", "g-core", "Core"); err != nil || gid2 != uid {
		t.Fatalf("expected repeat Google lookup: %d %v", gid2, err)
	}
	if _, err := d.FindOrCreateGoogleUser("core@example.com", "g-other", "Other"); err == nil {
		t.Fatal("expected different google_id rejected")
	}
	if u, err := d.GetUserByID(uid); err != nil || u == nil || u.DisplayName != "core" {
		t.Fatalf("GetUserByID: %+v %v", u, err)
	}
	if u, err := d.GetUserByID(99999); err != nil || u != nil {
		t.Fatalf("expected nil missing user, got %+v %v", u, err)
	}

	// Sessions: create, validate, expire, delete
	tok, err := d.CreateSession(uid, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := d.ValidateSession(tok); err != nil || got != uid {
		t.Fatalf("ValidateSession: %d %v", got, err)
	}
	if err := d.DeleteSession(tok); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ValidateSession(tok); err != ErrInvalidSession {
		t.Fatalf("expected ErrInvalidSession after delete, got %v", err)
	}
	expTok, _ := d.CreateSession(uid, -time.Minute)
	if _, err := d.ValidateSession(expTok); err != ErrInvalidSession {
		t.Fatalf("expected ErrInvalidSession for expired token, got %v", err)
	}

	// Project lookups, rejections, status listing, ownership checks
	if _, err := d.CreatePendingProject("BAD!", &uid, 100, ""); err == nil {
		t.Fatal("expected invalid subdomain error")
	}
	if _, err := d.GetProjectBySubdomain("BAD!"); err == nil {
		t.Fatal("expected invalid subdomain lookup error")
	}
	pid, _ := d.CreatePendingProject("core-proj", &uid, 90, "{}")
	if p, err := d.GetProject(pid); err != nil || p == nil || p.Status != "pending" {
		t.Fatalf("GetProject: %+v %v", p, err)
	}
	if p, err := d.GetProject(99999); err != nil || p != nil {
		t.Fatalf("expected nil missing project: %+v %v", p, err)
	}
	if _, err := d.ListProjectsByStatus("bogus"); err == nil {
		t.Fatal("expected invalid status filter error")
	}
	if list, err := d.ListProjectsByStatus("pending"); err != nil || len(list) != 1 {
		t.Fatalf("ListProjectsByStatus pending: %+v %v", list, err)
	}
	if ok, err := d.IsProjectOwnerOrAdmin(pid, uid); err != nil || !ok {
		t.Fatalf("expected owner allowed: %v %v", ok, err)
	}
	if ok, err := d.IsProjectOwnerOrAdmin(pid, aid); err != nil || !ok {
		t.Fatalf("expected admin allowed: %v %v", ok, err)
	}
	if ok, err := d.IsProjectOwnerOrAdmin(99999, uid); err != ErrNotFound || ok {
		t.Fatalf("expected ErrNotFound for missing project: %v %v", ok, err)
	}
	if ok, err := d.IsProjectOwnerOrAdmin(pid, 99999); err != ErrUnauthorized || ok {
		t.Fatalf("expected ErrUnauthorized for missing user: %v %v", ok, err)
	}
	if err := d.RejectProject(pid, "bad"); err != nil {
		t.Fatalf("RejectProject: %v", err)
	}
	if err := d.RejectProject(pid, "again"); err != ErrProjectNotPending {
		t.Fatalf("expected ErrProjectNotPending, got %v", err)
	}
	if err := d.ApproveProject(pid); err != ErrProjectNotPending {
		t.Fatalf("expected ErrProjectNotPending on approve, got %v", err)
	}
	if err := d.AutoApproveProject(pid); err != ErrProjectNotPending {
		t.Fatalf("expected ErrProjectNotPending on auto-approve, got %v", err)
	}
	if err := d.MarkProjectRejected(pid, "manual"); err != nil {
		t.Fatalf("MarkProjectRejected: %v", err)
	}
	if err := d.SuspendProject(pid); err == nil {
		t.Fatal("expected error suspending rejected project")
	}
	if err := d.UnsuspendProject(pid); err == nil {
		t.Fatal("expected error unsuspending rejected project")
	}
	if err := d.RejectApprovedProject(pid, "x"); err == nil {
		t.Fatal("expected error rejecting already rejected project")
	}
	if err := d.DeleteProject(99999); err == nil {
		t.Fatal("expected error deleting missing project")
	}
	if err := d.SetProjectVisibility(pid, aid, false); err == nil {
		t.Fatal("expected error changing visibility as non-owner")
	}
}

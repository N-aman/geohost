package db

import (
	"testing"
	"time"
)

func TestAccountSecuritySessionsTokensAndCDSettings(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	uid, err := d.CreatePasswordUser("sec@example.com", "strongpassword1", "Sec User")
	if err != nil {
		t.Fatal(err)
	}
	if gotID, err := d.FindUserIDByEmail("SEC@example.com"); err != nil || gotID != uid {
		t.Fatalf("FindUserIDByEmail: got=%d err=%v", gotID, err)
	}
	if gotID, err := d.FindUserIDByEmail("missing@example.com"); err != nil || gotID != 0 {
		t.Fatalf("expected 0 for missing user, got=%d err=%v", gotID, err)
	}

	// TOTP state & recovery code consumption
	if err := d.SetUserTOTPSecret(uid, "enc-secret", []string{"4f2b9f04"}); err != nil {
		t.Fatal(err)
	}
	// Hash a real code for exact match test
	code := "ABCDE-12345"
	if err := d.SetUserTOTPSecret(uid, "enc-secret", []string{"4e07408562bedb8b60ce05c1decfe3ad16b72230967de01f640b7e4729b49fce"}); err != nil {
		t.Fatal(err)
	}
	if err := d.EnableUserTOTP(uid, true); err != nil {
		t.Fatal(err)
	}
	st, err := d.GetUserTOTP(uid)
	if err != nil || !st.Enabled || st.RecoveryCount != 1 {
		t.Fatalf("GetUserTOTP unexpected: %+v err=%v", st, err)
	}
	used, err := d.ConsumeTOTPRecoveryCode(uid, "3")
	if err != nil || !used {
		t.Fatalf("expected recovery code '3' to match sha256('3'), got used=%v err=%v", used, err)
	}
	if used2, _ := d.ConsumeTOTPRecoveryCode(uid, code); used2 {
		t.Fatal("consumed/unknown code must not pass")
	}

	// Sessions
	t1, _ := d.CreateSession(uid, time.Hour)
	t2, _ := d.CreateSession(uid, time.Hour)
	list, err := d.ListUserSessions(uid, t1)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListUserSessions expected 2, got %d err=%v", len(list), err)
	}
	if n, err := d.RevokeOtherUserSessions(uid, t1); err != nil || n != 1 {
		t.Fatalf("RevokeOtherUserSessions expected 1, got %d err=%v", n, err)
	}
	list2, _ := d.ListUserSessions(uid, t2)
	if len(list2) != 1 || list2[0].IsCurrent {
		t.Fatalf("unexpected remaining sessions: %+v", list2)
	}
	if err := d.RevokeUserSessionByPrefix(uid, list2[0].ID); err != nil {
		t.Fatalf("RevokeUserSessionByPrefix: %v", err)
	}

	// Auth tokens + email verify + password reset
	tok, err := d.CreateAuthToken(uid, "email_verify", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	gotUID, err := d.ConsumeAuthToken("email_verify", tok)
	if err != nil || gotUID != uid {
		t.Fatalf("ConsumeAuthToken: got=%d err=%v", gotUID, err)
	}
	if _, err := d.ConsumeAuthToken("email_verify", tok); err != ErrInvalidSession {
		t.Fatalf("replayed token must fail, got %v", err)
	}
	if err := d.MarkUserEmailVerified(uid); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateUserPassword(uid, "newstrongpass99"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AuthUser("sec@example.com", "newstrongpass99"); err != nil {
		t.Fatalf("new password login failed: %v", err)
	}

	// Project CD settings
	pid, err := d.CreatePendingProject("cd-settings-app", &uid, 95, "")
	if err != nil {
		t.Fatal(err)
	}
	hook, cmd, waitCI, rver := "enc-hook", "npm run migrate", true, "node:20-alpine"
	if err := d.UpdateProjectCDSettings(pid, &hook, &cmd, &waitCI, &rver); err != nil {
		t.Fatal(err)
	}
	cd, err := d.GetProjectCDSettings(pid)
	if err != nil || !cd.AlertWebhookConfigured || cd.PreDeployCommand != cmd || !cd.WaitForCI || cd.RuntimeVersion != rver {
		t.Fatalf("GetProjectCDSettings unexpected: %+v err=%v", cd, err)
	}

	// Export + Delete account
	bundle, err := d.ExportUserData(uid)
	if err != nil || bundle["user"] == nil {
		t.Fatalf("ExportUserData unexpected: %+v err=%v", bundle, err)
	}
	if err := d.DeleteUserAccount(uid); err != nil {
		t.Fatalf("DeleteUserAccount: %v", err)
	}
	if err := d.DeleteUserAccount(uid); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
}

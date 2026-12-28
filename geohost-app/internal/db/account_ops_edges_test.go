package db

import (
	"testing"
	"time"
)

func TestOpsAndAccountSecurityClosedDBAndEdges(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	// Edge validations before closing
	if _, err := d.CreateStatusIncident("", "", "", ""); err == nil {
		t.Fatal("expected error for empty incident title")
	}
	if err := d.UpdateUserPassword(1, "short"); err == nil {
		t.Fatal("expected error for short password")
	}
	if err := d.RevokeUserSessionByPrefix(1, "abc"); err == nil {
		t.Fatal("expected error for short session prefix")
	}
	if _, err := d.ListAlertHistory(0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetDailyUptime(0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ListStatusIncidents(0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ListAuditLogsFiltered("", "", 0, -5); err != nil {
		t.Fatal(err)
	}

	// Enable then disable TOTP
	uid, _ := d.CreatePasswordUser("edge@example.com", "strongpass123", "Edge")
	_ = d.SetUserTOTPSecret(uid, "enc", []string{"abc"})
	_ = d.EnableUserTOTP(uid, true)
	_ = d.EnableUserTOTP(uid, false)
	if st, _ := d.GetUserTOTP(uid); st.Enabled {
		t.Fatal("expected TOTP disabled")
	}
	// Expired auth token fails
	tok, _ := d.CreateAuthToken(uid, "email_verify", -time.Minute)
	if _, err := d.ConsumeAuthToken("email_verify", tok); err != ErrInvalidSession {
		t.Fatalf("expected ErrInvalidSession for expired token, got %v", err)
	}
	if err := d.RevokeUserSessionByPrefix(uid, "000000000000"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound for unknown session prefix, got %v", err)
	}

	// Closed-DB error paths
	_ = d.Close()
	if _, err := d.ListAlertHistory(5); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.ListOpsEvents("", 5); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.ListOpsEvents("x", 5); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.GetDailyUptime(30); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.ListStatusIncidents(5); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.CreateStatusIncident("t", "b", "minor", "open"); err == nil {
		t.Fatal("expected closed db error")
	}
	if err := d.UpdateStatusIncident(1, "resolved", "b"); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, _, err := d.ListAuditLogsFiltered("q", "a", 10, 0); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.GetUserTOTP(uid); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.ListUserSessions(uid, ""); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.RevokeOtherUserSessions(uid, ""); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.CreateAuthToken(uid, "k", time.Hour); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.ConsumeAuthToken("k", "t"); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.ExportUserData(uid); err == nil {
		t.Fatal("expected closed db error")
	}
	if err := d.DeleteUserAccount(uid); err == nil {
		t.Fatal("expected closed db error")
	}
	if _, err := d.GetProjectCDSettings(1); err == nil {
		t.Fatal("expected closed db error")
	}
}

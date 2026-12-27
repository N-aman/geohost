package runtime

import "testing"

func TestDBBranchSanitizeAndRewrite(t *testing.T) {
	got, err := SanitizeDBBranchName("Feat-Auth/v2")
	if err != nil || got != "br_feat_auth_v2" {
		t.Fatalf("unexpected branch name: %q err=%v", got, err)
	}
	gotPR, err := SanitizeDBBranchName("pr_42")
	if err != nil || gotPR != "pr_42" {
		t.Fatalf("unexpected PR branch name: %q err=%v", gotPR, err)
	}
	if _, err := SanitizeDBBranchName("app; DROP DATABASE app;--"); err == nil {
		t.Fatalf("SQL injection attempt must be rejected")
	}
	if got, err := SanitizeDBBranchName("postgres"); err != nil || got != "br_postgres" {
		t.Fatalf("expected safe prefix br_postgres, got %q err=%v", got, err)
	}
	u, err := RewriteDatabaseURL("postgres://geohost:pw@postgres:5432/app?sslmode=disable", "pr_42")
	if err != nil || u != "postgres://geohost:pw@postgres:5432/pr_42?sslmode=disable" {
		t.Fatalf("unexpected rewritten URL: %q err=%v", u, err)
	}
}

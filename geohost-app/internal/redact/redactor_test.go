package redact

import (
	"strings"
	"testing"
)

func TestRedactorMasksSecretsAndPatterns(t *testing.T) {
	r := New(map[string]string{
		"STRIPE_SECRET": "rk_live_supersecret999",
		"SHORT_FLAG":    "yes", // < 4 chars, should NOT redact normal text
		"DB_PASS":       "p@ssw0rd_longer_than_4",
	})

	raw := "Connecting with rk_live_supersecret999, flag=yes, token=gh_live_0123456789abcdef0123456789, url=postgres://admin:p@ssw0rd_longer_than_4@db:5432/app"
	got := r.Apply(raw)

	if strings.Contains(got, "rk_live_supersecret999") {
		t.Fatalf("STRIPE_SECRET leaked: %s", got)
	}
	if strings.Contains(got, "p@ssw0rd_longer_than_4") {
		t.Fatalf("DB_PASS leaked: %s", got)
	}
	if strings.Contains(got, "0123456789abcdef") {
		t.Fatalf("GEOHOST_TOKEN leaked: %s", got)
	}
	if !strings.Contains(got, "flag=yes") {
		t.Fatalf("short non-secret value should remain intact: %s", got)
	}
	if !strings.Contains(got, "[REDACTED:STRIPE_SECRET]") {
		t.Fatalf("expected named redaction tag: %s", got)
	}
}

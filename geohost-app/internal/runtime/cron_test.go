package runtime

import (
	"testing"
	"time"
)

func TestCronValidationAndMatching(t *testing.T) {
	for _, good := range []string{"* * * * *", "*/5 * * * *", "0 9 * * 1-5", "0,30 0,12 * * *"} {
		if err := ValidateCronExpr(good); err != nil {
			t.Fatalf("expected %q to be valid, got %v", good, err)
		}
	}
	for _, bad := range []string{"* * * *", "60 * * * *", "*/0 * * * *", "0 25 * * *"} {
		if err := ValidateCronExpr(bad); err == nil {
			t.Fatalf("expected %q to be invalid", bad)
		}
	}

	// Monday 2026-12-28 09:15:00 UTC
	ts := time.Date(2026, 12, 28, 9, 15, 0, 0, time.UTC)
	if !CronMatches("*/15 9 * * 1-5", ts) {
		t.Fatalf("expected match for */15 9 * * 1-5 at %v", ts)
	}
	if CronMatches("0 9 * * 1-5", ts) {
		t.Fatalf("did not expect match for 0 9 * * 1-5 at %v", ts)
	}
	if CronMatches("15 9 * * 0", ts) {
		t.Fatalf("did not expect Sunday match on Monday")
	}
}

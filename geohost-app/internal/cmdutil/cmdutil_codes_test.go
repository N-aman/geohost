package cmdutil

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestRunCapturedErrorClassificationsAndTruncate(t *testing.T) {
	// Missing binary -> CodeNotFound
	_, err := RunCaptured(context.Background(), "definitely-nonexistent-binary-geohost-xyz")
	var ce *CommandError
	if !errors.As(err, &ce) || ce.Code != CodeNotFound {
		t.Fatalf("expected CodeNotFound, got %v", err)
	}
	if !strings.Contains(ce.Error(), string(CodeNotFound)) || ce.Unwrap() == nil {
		t.Fatalf("unexpected CommandError string/unwrap: %v", ce)
	}

	// Context timeout -> CodeTimeout
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, tErr := RunCaptured(ctx, "sh", "-c", "sleep 2")
	var tce *CommandError
	if !errors.As(tErr, &tce) || tce.Code != CodeTimeout {
		t.Fatalf("expected CodeTimeout, got %v", tErr)
	}

	// classifyErr string matchers
	if got := classifyErr(context.Background(), errors.New("exit 1"), "Error response: No such container: abc"); got != CodeContainerMissing {
		t.Fatalf("expected CodeContainerMissing, got %s", got)
	}
	if got := classifyErr(context.Background(), errors.New("exit 1"), "open /root: permission denied"); got != CodePermissionDenied {
		t.Fatalf("expected CodePermissionDenied, got %s", got)
	}
	if got := classifyErr(context.Background(), exec.ErrNotFound, ""); got != CodeNotFound {
		t.Fatalf("expected CodeNotFound, got %s", got)
	}
	if got := truncateTail(strings.Repeat("a", maxCapturedBytes+50), maxCapturedBytes); len(got) != maxCapturedBytes {
		t.Fatalf("expected truncated len %d, got %d", maxCapturedBytes, len(got))
	}
}

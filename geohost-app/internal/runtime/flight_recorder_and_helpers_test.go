package runtime

import (
	"context"
	"testing"
	"time"
)

func TestFlightRecorderAndStackHelpersEdges(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	StartFlightRecorder(ctx, func(DockerEvent) {})
	time.Sleep(15 * time.Millisecond)

	// Unavailable docker manager helpers return safely
	m := &Manager{caps: Capabilities{DockerAvailable: false}}
	m.AttachContainerToNetwork(context.Background(), "cid", "net")
	if ip := m.GetServiceIP(context.Background(), "pg", "net"); ip != "" {
		t.Fatalf("expected empty IP when docker unavailable, got %q", ip)
	}
	if _, err := m.EnsureProjectNetwork(context.Background(), 1); err == nil {
		t.Fatal("expected error when docker unavailable")
	}

	// IsEnvVarSatisfied edge cases
	if !IsEnvVarSatisfied(DetectedEnvVar{Key: "FOO"}, map[string]bool{"FOO": true}) {
		t.Fatal("expected satisfied")
	}
	if IsEnvVarSatisfied(DetectedEnvVar{Key: "MISSING"}, map[string]bool{}) {
		t.Fatal("expected unsatisfied")
	}
}

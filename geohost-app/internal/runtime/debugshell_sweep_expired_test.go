package runtime

import (
	"testing"
	"time"
)

func TestDebugShellSweepExpired(t *testing.T) {
	m := NewManager(Config{Enabled: false})
	dsm := NewDebugShellManager(m)
	dsm.sessions["exp1"] = &DebugSession{
		ID:          "exp1",
		OwnerID:     10,
		ContainerID: "cid-exp",
		ExpiresAt:   time.Now().UTC().Add(-1 * time.Minute),
	}
	dsm.byOwner[10] = "exp1"
	dsm.sweepExpired()
	if len(dsm.sessions) != 0 || len(dsm.byOwner) != 0 {
		t.Fatalf("expected expired session removed, got %d/%d", len(dsm.sessions), len(dsm.byOwner))
	}
}

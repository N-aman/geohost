package alerts

import (
	"context"
	"testing"
	"time"
)

func TestEngineStartCancelsCleanly(t *testing.T) {
	eng := NewEngine("", "")
	ctx, cancel := context.WithCancel(context.Background())
	eng.Start(ctx, func() SignalSnapshot {
		return SignalSnapshot{DiskFreePct: 50}
	})
	time.Sleep(15 * time.Millisecond)
	cancel()
}

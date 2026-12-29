package deploy

import (
	"context"
	"testing"
	"time"
)

func TestStartCronSchedulerCancelsCleanly(t *testing.T) {
	m := &Manager{}
	ctx, cancel := context.WithCancel(context.Background())
	m.StartCronScheduler(ctx)
	time.Sleep(15 * time.Millisecond)
	cancel()
}

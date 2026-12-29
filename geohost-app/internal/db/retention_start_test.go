package db

import (
	"context"
	"testing"
	"time"
)

func TestStartRetentionSchedulerAndDefaults(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithCancel(context.Background())
	d.StartRetentionScheduler(ctx, DefaultRetentionPolicy())
	time.Sleep(15 * time.Millisecond)
	cancel()
}

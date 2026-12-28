package diag

import (
	"context"
	"testing"
	"time"

	"geohost/internal/db"
)

func TestStartDriftReconcilerAndNilGuard(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	// Nil DB returns safely without spawning goroutine
	StartDriftReconciler(ctx, nil, 0, nil)
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	StartDriftReconciler(ctx, d, 0, func(context.Context) (map[string]string, error) {
		return map[string]string{}, nil
	})
	time.Sleep(30 * time.Millisecond)
	cancel()
}

package diag

import (
	"context"
	"testing"

	"geohost/internal/db"
)

func TestDetectDriftClosedDBAndDefaultInspector(t *testing.T) {
	if _, err := DetectDrift(context.Background(), nil, nil); err != nil {
		t.Fatalf("expected nil on nil db, got %v", err)
	}
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	if _, err := DetectDrift(context.Background(), d, func(context.Context) (map[string]string, error) {
		return map[string]string{}, nil
	}); err == nil {
		t.Fatal("expected error on closed db")
	}
	// DefaultDockerInspector either returns a valid map or a formatted error (never panics).
	_, _ = DefaultDockerInspector(context.Background())
}

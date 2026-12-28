package alerts

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAlertStartCancelAndBackupAgeEdges(t *testing.T) {
	e := NewEngine("", "")
	ctx, cancel := context.WithCancel(context.Background())
	e.Start(ctx, func() SignalSnapshot { return SignalSnapshot{} })
	time.Sleep(15 * time.Millisecond)
	cancel()

	if _, ok := LatestBackupAgeHours(filepath.Join(t.TempDir(), "missing")); ok {
		t.Fatal("expected missing dir false")
	}
	f := filepath.Join(t.TempDir(), "file")
	_ = os.WriteFile(f, []byte("x"), 0o600)
	if _, ok := LatestBackupAgeHours(f); ok {
		t.Fatal("expected regular file false")
	}
	d := t.TempDir()
	if age, ok := LatestBackupAgeHours(d); !ok || age != -1 {
		t.Fatalf("expected empty dir (-1, true), got %f %v", age, ok)
	}
	_ = os.WriteFile(filepath.Join(d, "geohost-2026-12-27.db.gz"), []byte("x"), 0o600)
	if age, ok := LatestBackupAgeHours(d); !ok || age < 0 {
		t.Fatalf("expected valid age, got %f %v", age, ok)
	}
}

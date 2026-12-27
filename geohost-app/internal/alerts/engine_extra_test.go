package alerts

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEngineSnapshotSendTestAndBackupAge(t *testing.T) {
	// Empty webhook URL reports not delivered cleanly
	engNoURL := NewEngine("", "")
	res := engNoURL.SendTest(context.Background())
	if res.Delivered || res.LastError == "" {
		t.Fatalf("expected undelivered result when URL empty, got %+v", res)
	}
	snap := engNoURL.Snapshot()
	if snap.WebhookConfigured || len(snap.History) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// Webhook returning 500 surfaces HTTP error
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()
	engFail := NewEngine(failSrv.URL, "")
	resFail := engFail.SendTest(context.Background())
	if resFail.Delivered || resFail.LastError == "" {
		t.Fatalf("expected HTTP 500 failure recorded, got %+v", resFail)
	}

	// Warning branches
	warns := EvaluateSignals(SignalSnapshot{
		PSIMemSomeAvg10:     35,
		DiskFreePct:         12,
		EdgeRequests:        50,
		Edge5xx:             4,
		BackupDirConfigured: true,
		LatestBackupAgeHours: -1,
	})
	if len(warns) != 4 {
		t.Fatalf("expected 4 warning alerts, got %d: %+v", len(warns), warns)
	}

	// LatestBackupAgeHours: missing dir, empty dir, fresh archive
	if age, ok := LatestBackupAgeHours(filepath.Join(t.TempDir(), "missing")); ok || age >= 0 {
		t.Fatalf("expected missing dir -> (-1, false), got (%v, %v)", age, ok)
	}
	emptyDir := t.TempDir()
	if age, ok := LatestBackupAgeHours(emptyDir); !ok || age >= 0 {
		t.Fatalf("expected empty dir -> (-1, true), got (%v, %v)", age, ok)
	}
	f := filepath.Join(emptyDir, "geohost-20261228T000000Z.db.gz")
	_ = os.WriteFile(f, []byte("gz"), 0o600)
	_ = os.Chtimes(f, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour))
	if age, ok := LatestBackupAgeHours(emptyDir); !ok || age < 1.5 || age > 3.0 {
		t.Fatalf("expected ~2h backup age, got (%v, %v)", age, ok)
	}
}

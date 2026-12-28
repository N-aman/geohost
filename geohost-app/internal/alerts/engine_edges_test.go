package alerts

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAlertEngineSnapshotAndBackupAgeEdges(t *testing.T) {
	// LatestBackupAgeHours missing dir, empty dir, dir with backup
	if age, ok := LatestBackupAgeHours(filepath.Join(t.TempDir(), "does-not-exist")); ok || age >= 0 {
		t.Fatalf("expected missing dir (-1,false), got (%v,%v)", age, ok)
	}
	emptyDir := t.TempDir()
	if age, ok := LatestBackupAgeHours(emptyDir); !ok || age >= 0 {
		t.Fatalf("expected empty dir (-1,true), got (%v,%v)", age, ok)
	}
	if err := os.WriteFile(filepath.Join(emptyDir, "geohost-test.db.gz"), []byte("gz"), 0o600); err != nil {
		t.Fatal(err)
	}
	if age, ok := LatestBackupAgeHours(emptyDir); !ok || age < 0 {
		t.Fatalf("expected valid age, got (%v,%v)", age, ok)
	}

	// SendTest with HTTP 500 webhook and OnRecord callback
	var recorded int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	eng := NewEngine(srv.URL, "secret-key")
	eng.OnRecord = func(Alert) { recorded++ }
	a := eng.SendTest(t.Context())
	if a.Delivered || a.LastError == "" || recorded != 1 {
		t.Fatalf("unexpected failed webhook alert: %+v recorded=%d", a, recorded)
	}
	snap := eng.Snapshot()
	if !snap.WebhookConfigured || len(snap.History) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// No webhook configured branch
	engNoHook := NewEngine("", "")
	a2 := engNoHook.SendTest(t.Context())
	if a2.Delivered || a2.LastError == "" {
		t.Fatalf("expected error without webhook URL: %+v", a2)
	}
}

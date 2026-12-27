package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEvaluateSignalsAndCooldownWebhook(t *testing.T) {
	var hits int32
	var gotSig, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		gotSig = r.Header.Get("X-GeoHost-Alert-Signature")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	secret := "test-secret"
	eng := NewEngine(srv.URL, secret)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	eng.nowFn = func() time.Time { return now }

	snap := SignalSnapshot{
		CrashLoopOpenProjects: 1,
		PSIMemFullAvg10:       12.5,
		DiskFreePct:           6.2,
		EdgeRequests:          100,
		Edge5xx:               10,
		LatestBackupAgeHours:  36,
		BackupDirConfigured:   true,
	}

	fired := eng.Tick(context.Background(), snap)
	if len(fired) != 5 {
		t.Fatalf("expected 5 alerts fired, got %d: %+v", len(fired), fired)
	}
	if atomic.LoadInt32(&hits) != 5 {
		t.Fatalf("expected 5 webhook deliveries, got %d", hits)
	}

	// Verify HMAC signature format
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(gotBody))
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if gotSig != wantSig {
		t.Fatalf("expected signature %s, got %s", wantSig, gotSig)
	}
	if !strings.Contains(gotBody, `"content"`) || !strings.Contains(gotBody, `"text"`) {
		t.Fatalf("expected Slack/Discord compatible fields in payload: %s", gotBody)
	}

	// Within cooldown, repeat tick fires 0 duplicate webhooks
	now = now.Add(5 * time.Minute)
	fired2 := eng.Tick(context.Background(), snap)
	if len(fired2) != 0 {
		t.Fatalf("expected cooldown to suppress duplicates, got %d", len(fired2))
	}

	// After cooldown expires, re-alerts fire cleanly
	now = now.Add(15 * time.Minute)
	fired3 := eng.Tick(context.Background(), snap)
	if len(fired3) != 5 {
		t.Fatalf("expected re-alert after cooldown, got %d", len(fired3))
	}
}

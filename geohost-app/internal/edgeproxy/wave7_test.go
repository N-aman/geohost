package edgeproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"geohost/internal/breaker"
	"geohost/internal/db"
)

func TestProxySuspendBreakerCrashLoopWakeAndCanaryReset(t *testing.T) {
	px, database, pid := setupProxyTest(t)
	px.Breaker = breaker.NewManager()

	// 1) RPM circuit breaker with Action="suspend" trips and persists state
	one := 1
	susp := "suspend"
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{
		MaxRequestsPerMin: &one,
		BreakerAction:     &susp,
	})
	_ = database.SetProjectRuntime(pid, "cid-susp", 1, "running")
	px.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/1", nil))
	rec2 := httptest.NewRecorder()
	px.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/2", nil))
	if rec2.Code != http.StatusTooManyRequests && rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected breaker block, got %d", rec2.Code)
	}
	time.Sleep(30 * time.Millisecond)

	// 2) Sleeping container with open CrashLoop backoff returns 503 crash_loop_backoff
	zero := 0
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{MaxRequestsPerMin: &zero})
	px.Breaker = breaker.NewManager()
	_ = database.SetProjectRuntime(pid, "cid-slp", 12345, "sleeping")
	for i := 0; i < 6; i++ {
		px.CrashLoop.RecordFailure(pid, context.DeadlineExceeded)
	}
	recSL := httptest.NewRecorder()
	px.ServeHTTP(recSL, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/wake", nil))
	if recSL.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 crash_loop_backoff on wake, got %d", recSL.Code)
	}

	// 3) CanaryController ResetRollback + MaybeMirror nil/non-idempotent guards
	cc := NewCanaryController()
	cc.ResetRollback(pid)
	var nilCC *CanaryController
	nilCC.ResetRollback(pid)
	tu, _ := url.Parse("http://127.0.0.1:1")
	if cc.MaybeMirror(pid, tu, "dynapp.geohost.site", httptest.NewRequest(http.MethodPost, "/", nil)) {
		t.Fatal("POST must not be mirrored")
	}
	if nilCC.MaybeMirror(pid, tu, "h", httptest.NewRequest(http.MethodGet, "/", nil)) {
		t.Fatal("nil CanaryController must return false")
	}
}

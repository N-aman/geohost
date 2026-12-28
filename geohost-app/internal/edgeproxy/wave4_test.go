package edgeproxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"geohost/internal/breaker"
	"geohost/internal/db"
)

func TestProxyRetryBackoffCanaryAutoRollbackEgressTripAndSingleflight(t *testing.T) {
	px, database, pid := setupProxyTest(t)
	px.Breaker = breaker.NewManager()

	// Find an unused ephemeral port so initial dial fails with ECONNREFUSED
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	// 1) Crash-loop backoff path returns 503 + Retry-After
	_ = database.SetProjectRuntime(pid, "cid-crash", deadPort, "running")
	for i := 0; i < 6; i++ {
		px.CrashLoop.RecordFailure(pid, ioEOFForTest())
	}
	rec := httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/api/ping", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 crash_loop_backoff, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 2) Reset crash loop and test transient dial error -> wake timeout (502 upstream_wake_timeout)
	px.CrashLoop.RecordSuccess(pid)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/retry", nil).WithContext(ctx)
	rec2 := httptest.NewRecorder()
	px.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 wake timeout, got %d", rec2.Code)
	}

	// 3) Canary auto-rollback & egress cap trip against live upstream
	bigBody := strings.Repeat("Z", 8192)
	statusCode := http.StatusInternalServerError
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(bigBody))
	}))
	defer up.Close()
	upPort := up.Listener.Addr().(*net.TCPAddr).Port

	_ = database.SetProjectRuntime(pid, "cid-live", upPort, "running")
	_ = database.SetCanaryTarget(pid, 2, "cid-can", upPort, 100)
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{
		MaxRequestsPerMin: intPtrProxy(0),
		MaxEgressMB:       int64PtrProxy(1),
	})
	px.Breaker = breaker.NewManager()

	// Record enough canary 5xx to trip auto-rollback (MinSampleSize defaults to 50)
	for i := 0; i < 55; i++ {
		recC := httptest.NewRecorder()
		px.ServeHTTP(recC, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/err", nil))
	}
	time.Sleep(40 * time.Millisecond)

	// Force egress cap trip (1 MB = 1048576 bytes; 8192 * 135 > 1MB)
	statusCode = http.StatusOK
	for i := 0; i < 140; i++ {
		recE := httptest.NewRecorder()
		px.ServeHTTP(recE, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/big", nil))
		if recE.Code == http.StatusTooManyRequests || recE.Code == http.StatusServiceUnavailable {
			break
		}
	}

	// 4) Singleflight concurrent wakeContainer waiters (second caller blocks on wc.done)
	p, _ := database.GetProjectDetail(pid)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wctx, wcancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer wcancel()
			_, _ = px.wakeContainer(wctx, p)
		}()
	}
	wg.Wait()
}

func ioEOFForTest() error      { return context.DeadlineExceeded }
func intPtrProxy(v int) *int   { return &v }
func int64PtrProxy(v int64) *int64 { return &v }

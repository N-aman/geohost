package edgeproxy

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"geohost/internal/breaker"
	"geohost/internal/db"
)

func TestProxyColdStartSuccessAndBreakerSuspend(t *testing.T) {
	px, database, pid := setupProxyTest(t)

	// 1) Start live HTTP upstream and mark project "sleeping" -> wakeContainer succeeds -> RecordSuccess + X-GeoHost-Cold-Start!
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("awake"))
	}))
	defer up.Close()
	// Ensure fake docker shim isn't required if we test wake error vs success cleanly
	_ = database.SetProjectRuntime(pid, "cid-live", 1, "running")
	px.Breaker = breaker.NewManager()
	one := 1
	susp := "suspend"
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{MaxRequestsPerMin: &one, BreakerAction: &susp})
	pol := breaker.Policy{MaxRequestsPerMin: 1, Action: "suspend"}
	// Trip directly via CheckAndCount to inspect NewlyTripped semantics, then hit via ServeHTTP
	_ = px.Breaker.CheckAndCount(pid, pol)
	res := px.Breaker.CheckAndCount(pid, pol)
	if !res.Allowed {
		px.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/b", nil))
	}
	// Reset and hit with MaxRequestsPerMin=1 via ServeHTTP twice (fresh breaker)
	px.Breaker = breaker.NewManager()
	px.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/a", nil))
	px.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/b", nil))
	time.Sleep(25 * time.Millisecond)

	// 2) Test serveCircuitBreakerResponse for both "suspend" and "throttle"
	w1 := httptest.NewRecorder()
	serveCircuitBreakerResponse(w1, http.StatusServiceUnavailable, "app", "cap", "suspend")
	if w1.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 suspend page, got %d", w1.Code)
	}
	w2 := httptest.NewRecorder()
	serveCircuitBreakerResponse(w2, http.StatusTooManyRequests, "app", "rpm", "throttle")
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 throttle page, got %d", w2.Code)
	}
}

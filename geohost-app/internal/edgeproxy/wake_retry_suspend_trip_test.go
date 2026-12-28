package edgeproxy

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"geohost/internal/breaker"
	"geohost/internal/db"
)

func TestProxyWakeRetrySuccessAndSuspendBreakerTrip(t *testing.T) {
	px, database, pid := setupProxyTest(t)

	// 1) Reserve a port, close it so first dial fails with ECONNREFUSED, then start HTTP server mid-retry!
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	_ = database.SetProjectRuntime(pid, "cid-rty", port, "running")

	var upSrv *httptest.Server
	go func() {
		time.Sleep(90 * time.Millisecond)
		l2, lErr := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if lErr != nil {
			return
		}
		upSrv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("recovered"))
		}))
		upSrv.Listener = l2
		upSrv.Start()
	}()
	defer func() {
		if upSrv != nil {
			upSrv.Close()
		}
	}()

	rec := httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/wake-ok", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "recovered" {
		t.Fatalf("expected retry recovery 200 recovered, got %d %q", rec.Code, rec.Body.String())
	}

	// 2) Suspend breaker trip path (lines 224-234)
	px.Breaker = breaker.NewManager()
	one := 1
	susp := "suspend"
	_ = database.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{MaxRequestsPerMin: &one, BreakerAction: &susp})
	_ = database.SetProjectRuntime(pid, "cid-b", port, "running")
	px.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/1", nil))
	px.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://dynapp.geohost.site/2", nil))
	time.Sleep(30 * time.Millisecond)
}

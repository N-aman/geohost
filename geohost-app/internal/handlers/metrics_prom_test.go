package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"geohost/internal/edgeproxy"
	"geohost/internal/runtime"
)

func TestInternalPrometheusGuardAndFormat(t *testing.T) {
	mr := edgeproxy.NewMetricsRing()
	mr.Record(1, "/_next/static/a.css", 200, 5, 1024, true, true)
	mr.Record(1, "/api/fail", 500, 12, 64, false, false)

	h := InternalPrometheusHandler(MetricsDeps{
		DataDir:     t.TempDir(),
		EdgeMetrics: mr,
		CrashLoop:   runtime.NewCrashLoopGuard(),
	})

	// External IP must be rejected
	extReq := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
	extReq.RemoteAddr = "203.0.113.10:54321"
	extRec := httptest.NewRecorder()
	h(extRec, extReq)
	if extRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for external caller, got %d", extRec.Code)
	}

	// Spoofed proxy headers from loopback must also be rejected
	fwdReq := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
	fwdReq.RemoteAddr = "127.0.0.1:54321"
	fwdReq.Header.Set("CF-Connecting-IP", "203.0.113.10")
	fwdRec := httptest.NewRecorder()
	h(fwdRec, fwdReq)
	if fwdRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when forwarded header present, got %d", fwdRec.Code)
	}

	// Direct loopback succeeds with Prometheus text format
	okReq := httptest.NewRequest(http.MethodGet, "/internal/metrics", nil)
	okReq.RemoteAddr = "127.0.0.1:54321"
	okRec := httptest.NewRecorder()
	h(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for loopback caller, got %d", okRec.Code)
	}
	body := okRec.Body.String()
	for _, want := range []string{
		"geohost_up 1",
		"geohost_edge_window_requests 2",
		"geohost_edge_window_cache_hits 1",
		"geohost_edge_window_5xx 1",
		"geohost_crash_loop_open_projects 0",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing metric %q in:\n%s", want, body)
		}
	}
}

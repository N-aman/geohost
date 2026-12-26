package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestRunSyntheticProbe(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Demo App</title></head><body>ok</body></html>`))
	})
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"missing API key"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	rep := RunSyntheticProbe(context.Background(), port)
	if rep.OK {
		t.Fatalf("expected degraded report when /api/health returns 503: %+v", rep)
	}
	if len(rep.Routes) != 2 {
		t.Fatalf("expected 2 routes (/ and /api/health), got %+v", rep.Routes)
	}
	if rep.Routes[0].Title != "Demo App" || !rep.Routes[0].OK {
		t.Fatalf("unexpected root probe result: %+v", rep.Routes[0])
	}
	if rep.Routes[1].ErrorHint != "missing API key" || !strings.Contains(rep.Summary, "missing API key") {
		t.Fatalf("expected error hint in probe report: %+v", rep)
	}
}

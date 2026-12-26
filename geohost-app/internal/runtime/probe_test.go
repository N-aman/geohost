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

func TestRunSyntheticProbeAssetIntegrityAndBlankScreen(t *testing.T) {
	// 1. Poisoned CSS returning text/html must fail integrity check
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><link rel="stylesheet" href="/_next/static/css/app.css"></head><body><h1>Hello</h1></body></html>`))
	})
	mux.HandleFunc("/_next/static/css/app.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<h1>fallback</h1>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	rep := RunSyntheticProbe(context.Background(), port)
	if rep.OK || rep.AssetsChecked != 1 || rep.AssetsFailed != 1 {
		t.Fatalf("expected poisoned CSS to fail probe: %+v", rep)
	}

	// 2. Blank screen stub (empty visible text) must be flagged
	blank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head></head><body><script>window.x=1</script></body></html>`))
	}))
	defer blank.Close()
	bu, _ := url.Parse(blank.URL)
	bport, _ := strconv.Atoi(bu.Port())

	brep := RunSyntheticProbe(context.Background(), bport)
	if brep.OK || !brep.BlankScreen {
		t.Fatalf("expected blank_screen=true: %+v", brep)
	}
}

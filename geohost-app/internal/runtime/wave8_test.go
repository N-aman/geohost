package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestSyntheticProbeEdgeCases(t *testing.T) {
	mode := "next_err"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad.css", "/bad.js":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>404</html>"))
		case "/api/health":
			if mode == "health_500" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("db down"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		default:
			if mode == "500" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("boom"))
				return
			}
			w.Header().Set("Content-Type", "text/html")
			if mode == "next_err" {
				_, _ = w.Write([]byte(`<html><body>__next_error__ <link rel="stylesheet" href="/bad.css"><script src="/bad.js"></script></body></html>`))
				return
			}
			_, _ = w.Write([]byte(`<html><body>Hello</body></html>`))
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	// Next.js error boundary + wrong MIME assets
	r1 := RunSyntheticProbe(context.Background(), port)
	if r1.OK || r1.AssetsFailed != 2 {
		t.Fatalf("expected asset mime failures, got %+v", r1)
	}
	// Healthy root + degraded /api/health
	mode = "health_500"
	r2 := RunSyntheticProbe(context.Background(), port)
	if r2.OK {
		t.Fatalf("expected degraded health route, got %+v", r2)
	}
	// Root 500
	mode = "500"
	r3 := RunSyntheticProbe(context.Background(), port)
	if r3.OK {
		t.Fatalf("expected root 500 warning, got %+v", r3)
	}
}

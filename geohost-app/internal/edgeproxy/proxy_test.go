package edgeproxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestEnsureRequestID(t *testing.T) {
	r1 := httptest.NewRequest(http.MethodGet, "/", nil)
	id1 := EnsureRequestID(r1)
	if len(id1) != 32 {
		t.Fatalf("expected 32-char hex request id, got %q", id1)
	}
	if r1.Header.Get("X-Request-Id") != id1 {
		t.Fatalf("expected X-Request-Id header to be set")
	}

	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	r2.Header.Set("X-Request-Id", "valid-id_123.abc")
	if got := EnsureRequestID(r2); got != "valid-id_123.abc" {
		t.Fatalf("expected valid incoming id preserved, got %q", got)
	}

	r3 := httptest.NewRequest(http.MethodGet, "/", nil)
	r3.Header.Set("X-Request-Id", "bad\r\nid<script>")
	got3 := EnsureRequestID(r3)
	if got3 == "bad\r\nid<script>" || len(got3) != 32 {
		t.Fatalf("expected unsafe incoming id replaced, got %q", got3)
	}
}

func TestSanitizeInboundHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("X-GeoHost-Replay", "1")
	h.Set("X-GeoHost-Shadow", "1")
	h.Set("X-GeoHost-Track", "canary")
	h.Set("X-GeoHost-Canary", "1")
	h.Set("User-Agent", "test")

	SanitizeInboundHeaders(h)

	for _, forbidden := range []string{"X-GeoHost-Replay", "X-GeoHost-Shadow", "X-GeoHost-Track"} {
		if h.Get(forbidden) != "" {
			t.Fatalf("expected %s to be stripped", forbidden)
		}
	}
	if h.Get("X-GeoHost-Canary") != "1" {
		t.Fatalf("expected developer preview header X-GeoHost-Canary preserved")
	}
	if h.Get("User-Agent") != "test" {
		t.Fatalf("expected User-Agent preserved")
	}
}

func TestApplyResponseHardening(t *testing.T) {
	h := http.Header{}
	h.Set("X-Powered-By", "Next.js")
	h.Set("Server", "nginx/1.24")
	h.Set("Referrer-Policy", "no-referrer")

	ApplyResponseHardening(h)

	if h.Get("X-Powered-By") != "" || h.Get("Server") != "" {
		t.Fatalf("expected X-Powered-By and Server stripped")
	}
	if !strings.Contains(h.Get("Strict-Transport-Security"), "max-age=31536000") {
		t.Fatalf("expected HSTS header set, got %q", h.Get("Strict-Transport-Security"))
	}
	if h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("expected nosniff set")
	}
	if h.Get("Permissions-Policy") == "" {
		t.Fatalf("expected Permissions-Policy set")
	}
	if h.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("expected app-defined stricter Referrer-Policy preserved, got %q", h.Get("Referrer-Policy"))
	}
}

func TestCircuitBreakerEscapesHTML(t *testing.T) {
	rec := httptest.NewRecorder()
	serveCircuitBreakerResponse(rec, http.StatusTooManyRequests, "<script>alert(1)</script>", "<b>cap</b>", `"onclick`)
	body := rec.Body.String()
	if strings.Contains(body, "<script>alert(1)</script>") || strings.Contains(body, "<b>cap</b>") {
		t.Fatalf("expected HTML escaped in circuit breaker response: %s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("expected escaped script tag present")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("expected hardening headers on circuit breaker response")
	}
}

func TestLoop2RetryAndPoolingHelpers(t *testing.T) {
	tr := newPooledTransport()
	if tr.MaxIdleConnsPerHost < 32 || tr.Proxy != nil {
		t.Fatalf("expected tuned loopback keepalive transport without proxy")
	}
	if !isTransientDialErr(errors.New("dial tcp 127.0.0.1:12345: connect: connection refused")) {
		t.Fatalf("expected connection refused classified as transient")
	}
	if !isTransientDialErr(io.EOF) {
		t.Fatalf("expected EOF classified as transient")
	}
	if isTransientDialErr(errors.New("tls handshake certificate invalid")) {
		t.Fatalf("expected TLS error not classified as transient")
	}
	if !isIdempotentMethod(http.MethodGet) || isIdempotentMethod(http.MethodPost) {
		t.Fatalf("unexpected idempotent classification")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	if !waitPortReady(context.Background(), port, 500*time.Millisecond) {
		t.Fatalf("expected listening HTTP server port %d to be ready", port)
	}
}

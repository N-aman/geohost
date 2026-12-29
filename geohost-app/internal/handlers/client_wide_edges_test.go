package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientErrorAndWideEventEdgeBranches(t *testing.T) {
	ce := ClientErrorHandler()
	if rr := httptest.NewRecorder(); func() int { ce(rr, httptest.NewRequest(http.MethodGet, "/", nil)); return rr.Code }() != http.StatusMethodNotAllowed {
		t.Fatal("expected 405")
	}
	if rr := httptest.NewRecorder(); func() int { ce(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{bad`))); return rr.Code }() != http.StatusBadRequest {
		t.Fatal("expected 400")
	}
	if rr := httptest.NewRecorder(); func() int { ce(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"message":"  "}`))); return rr.Code }() != http.StatusBadRequest {
		t.Fatal("expected 400 empty message")
	}
	longBody := `{"message":"` + strings.Repeat("m", 350) + `","path":"` + strings.Repeat("/p", 120) + `"}`
	rrLong := httptest.NewRecorder()
	ce(rrLong, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(longBody)))
	if rrLong.Code != http.StatusAccepted {
		t.Fatalf("expected 202 long body, got %d", rrLong.Code)
	}

	// WideEventMiddleware 4xx, 5xx, empty write, Flush
	for _, code := range []int{http.StatusBadRequest, http.StatusInternalServerError, 0} {
		h := WideEventMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if code > 0 {
				w.WriteHeader(code)
			}
			_, _ = w.Write([]byte("ok"))
			w.(http.Flusher).Flush()
		}))
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Header().Get("X-Request-Id") == "" {
			t.Fatal("expected generated X-Request-Id")
		}
	}
	if got := extractTraceID("invalid"); got != "" {
		t.Fatalf("expected empty trace id, got %q", got)
	}
}

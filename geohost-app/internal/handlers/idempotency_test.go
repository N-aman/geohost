package handlers

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestIdempotencyStoreReplay(t *testing.T) {
	store := NewIdempotencyStore()
	var calls int32
	handler := store.Wrap(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"call":` + string(rune('0'+n)) + `}`))
	})

	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/deploy/git", nil)
	req1.Header.Set("Idempotency-Key", "deploy-key-0001")
	rec1 := httptest.NewRecorder()
	handler(rec1, req1)

	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/deploy/git", nil)
	req2.Header.Set("Idempotency-Key", "deploy-key-0001")
	rec2 := httptest.NewRecorder()
	handler(rec2, req2)

	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected underlying handler invoked once, got %d", calls)
	}
	if rec2.Code != http.StatusCreated || rec2.Header().Get("X-GeoHost-Idempotent-Replay") != "true" {
		t.Fatalf("expected cached replay, got code=%d hdr=%q", rec2.Code, rec2.Header().Get("X-GeoHost-Idempotent-Replay"))
	}
	if rec2.Body.String() != rec1.Body.String() {
		t.Fatalf("expected identical body, got %q vs %q", rec2.Body.String(), rec1.Body.String())
	}

	// Different key invokes handler again
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/deploy/git", nil)
	req3.Header.Set("Idempotency-Key", "deploy-key-0002")
	rec3 := httptest.NewRecorder()
	handler(rec3, req3)
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected second distinct key to execute handler, got calls=%d", calls)
	}
}

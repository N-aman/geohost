package edgeproxy

import (
	"net/http"
	"testing"
)

func TestBulkheadConcurrencyIsolation(t *testing.T) {
	b := NewBulkhead(2)

	ok1, rel1 := b.Acquire(1)
	ok2, rel2 := b.Acquire(1)
	ok3, _ := b.Acquire(1)
	if !ok1 || !ok2 || ok3 {
		t.Fatalf("expected 2 allowed and 3rd rejected for project 1, got %v %v %v", ok1, ok2, ok3)
	}

	// Project 2 must be completely unaffected by saturated project 1
	okP2, relP2 := b.Acquire(2)
	if !okP2 {
		t.Fatalf("expected healthy project 2 unaffected by project 1 saturation")
	}
	relP2()

	// Double release must be idempotent
	rel1()
	rel1()
	if b.Inflight(1) != 1 {
		t.Fatalf("expected inflight=1 after double release, got %d", b.Inflight(1))
	}
	rel2()
	if b.Inflight(1) != 0 {
		t.Fatalf("expected inflight=0, got %d", b.Inflight(1))
	}
}

func TestApplyEdgeCacheHints(t *testing.T) {
	h := http.Header{}
	ApplyEdgeCacheHints("/_next/static/css/app.css", h)
	if h.Get("CDN-Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("expected CDN-Cache-Control set, got %q", h.Get("CDN-Cache-Control"))
	}

	priv := http.Header{}
	priv.Set("Cache-Control", "private, no-store")
	ApplyEdgeCacheHints("/_next/static/css/app.css", priv)
	if priv.Get("CDN-Cache-Control") != "" {
		t.Fatalf("must not add CDN-Cache-Control to private/no-store response")
	}
}

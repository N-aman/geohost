package edgeproxy

import (
	"net/url"
	"strings"
	"testing"
)

func TestErrorRingAndSanitization(t *testing.T) {
	ring := NewErrorRing()
	u, _ := url.Parse("/api/quote?symbol=AAPL&api_key=sk_live_secret&token=xyz")
	sanitized := sanitizeRequestPath(u)
	if strings.Contains(sanitized, "sk_live_secret") || strings.Contains(sanitized, "xyz") {
		t.Fatalf("secret leaked in sanitized path: %s", sanitized)
	}
	if !strings.Contains(sanitized, "symbol=AAPL") || !strings.Contains(sanitized, "REDACTED") {
		t.Fatalf("expected symbol preserved and secret redacted: %s", sanitized)
	}

	// Non-error statuses ignored
	ring.Record(1, ErrorEvent{Method: "GET", Path: "/", Status: 200})
	if len(ring.List(1)) != 0 {
		t.Fatalf("200 responses must not be recorded")
	}

	// Ring cap enforced & newest-first order
	for i := 0; i < 65; i++ {
		ring.Record(1, ErrorEvent{Method: "GET", Path: "/err", Status: 503, LatencyMS: int64(i)})
	}
	list := ring.List(1)
	if len(list) != maxErrorsPerProject {
		t.Fatalf("expected %d events, got %d", maxErrorsPerProject, len(list))
	}
	if list[0].LatencyMS != 64 {
		t.Fatalf("expected newest event first (64), got %d", list[0].LatencyMS)
	}
	ring.Clear(1)
	if len(ring.List(1)) != 0 {
		t.Fatalf("expected empty ring after Clear")
	}
}

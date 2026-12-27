package edgeproxy

import (
	"net/http"
	"net/url"
	"testing"
)

func TestCanaryAutoRollbackAndReadOnlyShadow(t *testing.T) {
	cc := NewCanaryController()
	// First 49 errors should NOT trip (min sample size = 50)
	for i := 0; i < 49; i++ {
		if rb, _ := cc.Record(7, "canary", 500); rb {
			t.Fatalf("should not rollback before min sample size at i=%d", i)
		}
	}
	// 50th error breaches 5% error budget -> auto-rollback!
	if rb, _ := cc.Record(7, "canary", 500); !rb {
		t.Fatalf("expected auto-rollback on 50th 5xx response")
	}
	snap := cc.Snapshot(7)
	if !snap.AutoRolledBack || snap.CanaryRequests != 50 || snap.Canary5xx != 50 {
		t.Fatalf("unexpected canary snapshot: %+v", snap)
	}

	// Mutating methods must NEVER be shadow-mirrored
	target, _ := url.Parse("http://127.0.0.1:9999")
	postReq, _ := http.NewRequest(http.MethodPost, "http://app.test/charge", nil)
	if cc.MaybeMirror(7, target, "app.test", postReq) {
		t.Fatalf("POST request must never be shadow-mirrored")
	}
	delReq, _ := http.NewRequest(http.MethodDelete, "http://app.test/user", nil)
	if cc.MaybeMirror(7, target, "app.test", delReq) {
		t.Fatalf("DELETE request must never be shadow-mirrored")
	}
}

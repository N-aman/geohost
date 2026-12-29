package runtime

import (
	"testing"
)

func TestNewDNSPinGuardAndTruncateStrEdges(t *testing.T) {
	g := NewDNSPinGuard()
	if g == nil {
		t.Fatal("expected non-nil DNSPinGuard")
	}
	if got := truncateStr("abcdef", 3); got != "abc..." {
		t.Fatalf("expected truncated abc..., got %q", got)
	}
	if got := truncateStr("ab", 5); got != "ab" {
		t.Fatalf("expected untouched ab, got %q", got)
	}
}

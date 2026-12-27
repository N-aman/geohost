package redact

import "testing"

func TestRedactorEmptyPassthrough(t *testing.T) {
	var r *Redactor
	if got := r.Apply(""); got != "" {
		t.Fatalf("expected empty passthrough, got %q", got)
	}
}

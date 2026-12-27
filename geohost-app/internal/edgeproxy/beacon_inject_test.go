package edgeproxy

import (
	"strings"
	"testing"
)

func TestInjectAndRemoveBeaconHTML(t *testing.T) {
	src := []byte("<!doctype html><html><head><title>App</title></head><body><h1>Hi</h1></body></html>")
	out, changed := InjectBeaconHTML(src, "bloomberg-terminal")
	if !changed || !strings.Contains(string(out), `data-project="bloomberg-terminal"></script></head>`) {
		t.Fatalf("expected beacon injected before </head>, got %s", string(out))
	}
	// Idempotent second pass
	out2, changed2 := InjectBeaconHTML(out, "bloomberg-terminal")
	if changed2 || string(out2) != string(out) {
		t.Fatalf("expected idempotent skip on second inject")
	}
	// Removal restores exact original
	restored, removed := RemoveBeaconHTML(out, "bloomberg-terminal")
	if !removed || string(restored) != string(src) {
		t.Fatalf("expected clean removal restoring original, got %s", string(restored))
	}
}

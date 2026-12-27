package handlers

import (
	"path/filepath"
	"testing"
)

func TestResolveSafeWorkspacePath(t *testing.T) {
	root := t.TempDir()
	p, err := ResolveSafeWorkspacePath(root, "src/index.js")
	if err != nil || p != filepath.Join(root, "src", "index.js") {
		t.Fatalf("expected valid path, got %q err=%v", p, err)
	}
	for _, bad := range []string{"../secret", "/etc/passwd", ".env", ".env.local", ".git/config", "node_modules/x/index.js"} {
		if _, err := ResolveSafeWorkspacePath(root, bad); err == nil {
			t.Fatalf("expected path %q to be blocked", bad)
		}
	}
}

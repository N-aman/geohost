package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"
)

func TestDebugShellFallbackAndTunnelQueueFull(t *testing.T) {
	// 1) DebugShell Start fallback: node:20-alpine fails -> alpine:3.20 succeeds
	if goruntime.GOOS != "windows" {
		binDir := t.TempDir()
		dockerScript := `#!/bin/sh
if [ "$1" = "info" ]; then echo '{"runsc":{}}'; exit 0; fi
if [ "$1" = "run" ]; then
  if echo "$@" | grep -q "node:20-alpine"; then echo "no node image" >&2; exit 1; fi
  echo "fallbackcid123"
  exit 0
fi
exit 0
`
		_ = os.WriteFile(filepath.Join(binDir, "docker"), []byte(dockerScript), 0o755)
		t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
		m := NewManager(Config{Enabled: true})
		dsm := NewDebugShellManager(m)
		sess, err := dsm.Start(context.Background(), "fb1", 7, 1, 1, t.TempDir())
		if err != nil || sess.ContainerID != "fallbackcid1" {
			t.Fatalf("expected fallback debug sandbox, got %+v err=%v", sess, err)
		}
		// Both fail
		bothFail := "#!/bin/sh\nif [ \"$1\" = \"info\" ]; then echo '{\"runsc\":{}}'; exit 0; fi\nexit 1\n"
		_ = os.WriteFile(filepath.Join(binDir, "docker"), []byte(bothFail), 0o755)
		if _, err := dsm.Start(context.Background(), "fb2", 8, 1, 2, t.TempDir()); err == nil {
			t.Fatal("expected error when both images fail")
		}
	}

	// 2) TunnelHub PollNext wrong owner conflict
	hub := NewTunnelHub()
	hub.Register("own-tun", 1)
	if req, ok := hub.PollNext("own-tun", 2); ok || req != nil {
		t.Fatalf("expected wrong-owner PollNext conflict, got req=%v ok=%v", req, ok)
	}
	// Close unknown tunnel no-op & Forward to unknown returns false
	hub.Close("none", 1)
	if hub.Forward("none", httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil), time.Millisecond) {
		t.Fatal("expected false for unknown tunnel")
	}
}

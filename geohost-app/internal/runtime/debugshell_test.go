package runtime

import (
	"context"
	"strings"
	"testing"
)

func TestDebugShellFailsClosedWithoutGVisor(t *testing.T) {
	mgr := &Manager{caps: Capabilities{DockerAvailable: true, GVisorAvailable: false, ActiveRuntime: "runc"}}
	dbg := NewDebugShellManager(mgr)
	if _, err := dbg.Start(context.Background(), "s1", 1, 1, 1, t.TempDir()); err == nil || !strings.Contains(err.Error(), "gVisor") {
		t.Fatalf("expected debug shell to fail closed without gVisor, got err=%v", err)
	}
}

func TestCappedBufferTruncation(t *testing.T) {
	var b cappedBuffer
	b.limit = 10
	_, _ = b.Write([]byte("1234567890"))
	_, _ = b.Write([]byte("abcdef"))
	if !b.truncated || b.buf.String() != "1234567890" {
		t.Fatalf("unexpected capped buffer state: truncated=%v data=%q", b.truncated, b.buf.String())
	}
}

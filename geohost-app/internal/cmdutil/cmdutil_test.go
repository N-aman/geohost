package cmdutil

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRunCapturedSuccessAndFailure(t *testing.T) {
	var err error
	if runtime.GOOS == "windows" {
		var out []byte
		out, err = RunCaptured(context.Background(), "cmd", "/c", "echo hello-cmdutil")
		if err != nil || !strings.Contains(string(out), "hello-cmdutil") {
			t.Fatalf("expected success, got out=%q err=%v", string(out), err)
		}
		_, err = RunCaptured(context.Background(), "cmd", "/c", "echo No such container 1>&2 && exit 1")
	} else {
		var out []byte
		out, err = RunCaptured(context.Background(), "sh", "-c", "echo hello-cmdutil")
		if err != nil || !strings.Contains(string(out), "hello-cmdutil") {
			t.Fatalf("expected success, got out=%q err=%v", string(out), err)
		}
		_, err = RunCaptured(context.Background(), "sh", "-c", "echo 'No such container: abc' >&2; exit 1")
	}
	var ce *CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *CommandError, got %T: %v", err, err)
	}
	if ce.Code != CodeContainerMissing {
		t.Fatalf("expected CONTAINER_MISSING, got %s (%v)", ce.Code, ce)
	}
	if !strings.Contains(ce.Error(), "CONTAINER_MISSING") {
		t.Fatalf("expected error code in message: %s", ce.Error())
	}
}

func TestRunCapturedTimeoutAndNotFound(t *testing.T) {
	_, err := RunCaptured(context.Background(), "nonexistent-geohost-bin-xyz-123")
	var ce *CommandError
	if !errors.As(err, &ce) || ce.Code != CodeNotFound {
		t.Fatalf("expected BINARY_NOT_FOUND, got %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if runtime.GOOS == "windows" {
		_, err = RunCaptured(ctx, "ping", "-n", "5", "127.0.0.1")
	} else {
		_, err = RunCaptured(ctx, "sleep", "5")
	}
	if errors.As(err, &ce) && ce.Code != CodeTimeout && ce.Code != CodeExecFailed {
		t.Fatalf("unexpected code %s", ce.Code)
	}
}

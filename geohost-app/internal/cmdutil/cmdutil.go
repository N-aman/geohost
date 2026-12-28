// Package cmdutil executes external commands safely while capturing bounded
// stderr/stdout and classifying errors with typed diagnostic codes.
package cmdutil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const maxCapturedBytes = 4096

// Code classifies a command failure for structured logs and alert RCA cards.
type Code string

const (
	CodeOK               Code = "OK"
	CodeTimeout          Code = "CMD_TIMEOUT"
	CodeContainerMissing Code = "CONTAINER_MISSING"
	CodePermissionDenied Code = "PERMISSION_DENIED"
	CodeNotFound         Code = "BINARY_NOT_FOUND"
	CodeExecFailed       Code = "CMD_FAILED"
)

// CommandError carries structured context from a failed subprocess.
type CommandError struct {
	Code       Code          `json:"code"`
	Binary     string        `json:"binary"`
	Duration   time.Duration `json:"duration"`
	OutputTail string        `json:"output_tail,omitempty"`
	Err        error         `json:"-"`
}

func (e *CommandError) Error() string {
	if e.OutputTail != "" {
		return fmt.Sprintf("[%s] %s failed (%s): %s: %v", e.Code, e.Binary, e.Duration.Round(time.Millisecond), e.OutputTail, e.Err)
	}
	return fmt.Sprintf("[%s] %s failed (%s): %v", e.Code, e.Binary, e.Duration.Round(time.Millisecond), e.Err)
}

func (e *CommandError) Unwrap() error { return e.Err }

// RunCaptured executes name args..., returning combined output on success or a
// typed *CommandError with bounded output tail on failure.
func RunCaptured(ctx context.Context, name string, args ...string) ([]byte, error) {
	start := time.Now()
	cmd := exec.CommandContext(ctx, name, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	dur := time.Since(start)
	out := buf.Bytes()
	if err == nil {
		return out, nil
	}
	tail := truncateTail(string(out), maxCapturedBytes)
	return out, &CommandError{
		Code:       classifyErr(ctx, err, tail),
		Binary:     name,
		Duration:   dur,
		OutputTail: tail,
		Err:        err,
	}
}

func classifyErr(ctx context.Context, err error, tail string) Code {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return CodeTimeout
	}
	if errors.Is(err, exec.ErrNotFound) {
		return CodeNotFound
	}
	low := strings.ToLower(tail)
	switch {
	case strings.Contains(low, "no such container"), strings.Contains(low, "no such object"):
		return CodeContainerMissing
	case strings.Contains(low, "permission denied"):
		return CodePermissionDenied
	default:
		return CodeExecFailed
	}
}

func truncateTail(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}

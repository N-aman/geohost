package runtime

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DebugShellTTL       = 10 * time.Minute
	DebugCmdTimeout     = 10 * time.Second
	DebugMaxOutputBytes = 64 * 1024
)

// DebugSession represents an ephemeral, zero-network, read-only gVisor (runsc)
// container spawned strictly for inspecting a failed build workspace.
type DebugSession struct {
	ID           string    `json:"session_id"`
	DeploymentID int64     `json:"deployment_id"`
	ProjectID    int64     `json:"project_id"`
	OwnerID      int64     `json:"owner_id"`
	ContainerID  string    `json:"container_id"`
	Runtime      string    `json:"runtime"`
	CreatedAt    time.Time `json:"created_at"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type DebugShellManager struct {
	rt *Manager

	mu       sync.Mutex
	sessions map[string]*DebugSession
	byOwner  map[int64]string
}

func NewDebugShellManager(rt *Manager) *DebugShellManager {
	return &DebugShellManager{
		rt:       rt,
		sessions: make(map[string]*DebugSession),
		byOwner:  make(map[int64]string),
	}
}

func (d *DebugShellManager) sweepExpired() {
	now := time.Now().UTC()
	var expired []*DebugSession
	d.mu.Lock()
	for id, s := range d.sessions {
		if now.After(s.ExpiresAt) {
			expired = append(expired, s)
			delete(d.sessions, id)
			if d.byOwner[s.OwnerID] == id {
				delete(d.byOwner, s.OwnerID)
			}
		}
	}
	d.mu.Unlock()
	for _, s := range expired {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = d.rt.StopAndRemove(cctx, s.ContainerID)
		cancel()
		slog.Info("debugshell removed expired sandbox", "container_id", s.ContainerID, "deployment_id", s.DeploymentID)
	}
}

// StartReaper tears down expired debug sandboxes automatically every 15s.
func (d *DebugShellManager) StartReaper(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				d.sweepExpired()
			}
		}
	}()
}

// Start creates an ephemeral gVisor-isolated, zero-network, read-only debug
// container mounted read-only to workspaceDir (never injecting secrets).
// Hard-gated behind gVisor (runsc) — fails closed on non-gVisor hosts.
func (d *DebugShellManager) Start(ctx context.Context, sessionID string, ownerID, projectID, deployID int64, workspaceDir string) (*DebugSession, error) {
	caps := d.rt.Capabilities()
	if !caps.DockerAvailable {
		return nil, fmt.Errorf("docker engine is unavailable on this host")
	}
	if !caps.GVisorAvailable {
		return nil, fmt.Errorf("debug shell requires gVisor (runsc) isolation and is disabled on non-gVisor hosts")
	}

	absWork, err := filepath.Abs(workspaceDir)
	if err != nil {
		return nil, err
	}

	// Enforce 1 active debug session per owner (close prior session if any)
	d.mu.Lock()
	if prevID, ok := d.byOwner[ownerID]; ok {
		if prev := d.sessions[prevID]; prev != nil {
			go func(cid string) {
				cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = d.rt.StopAndRemove(cctx, cid)
			}(prev.ContainerID)
		}
		delete(d.sessions, prevID)
		delete(d.byOwner, ownerID)
	}
	d.mu.Unlock()

	name := fmt.Sprintf("geohost-dbg-%d-%d", deployID, time.Now().Unix())
	args := []string{
		"run", "-d",
		"--name", name,
		"--runtime", "runsc",
		"--network", "none", // ZERO outbound/inbound network access
		"--read-only",       // Immutable root filesystem
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=32m",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true",
		"--pids-limit", "64",
		"--memory", "128m",
		"--memory-swap", "128m",
		"--cpus", "0.5",
		"--user", "10001:10001",
		"--env", "HOME=/tmp",
		"--env", "TERM=dumb",
		"--volume", absWork + ":/workspace:ro",
		"--workdir", "/workspace",
		"--label", fmt.Sprintf("geohost.debug=true"),
		"--label", fmt.Sprintf("geohost.project_id=%d", projectID),
		"node:20-alpine",
		"sleep", "600",
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// Fallback to alpine:3.20 if node:20-alpine is not pulled locally yet
		args[len(args)-3] = "alpine:3.20"
		stdout.Reset()
		stderr.Reset()
		cmd2 := exec.CommandContext(ctx, "docker", args...)
		cmd2.Stdout = &stdout
		cmd2.Stderr = &stderr
		if err2 := cmd2.Run(); err2 != nil {
			return nil, fmt.Errorf("failed starting gVisor debug sandbox: %s (%w)", strings.TrimSpace(stderr.String()), err2)
		}
	}

	cid := strings.TrimSpace(stdout.String())
	if len(cid) > 12 {
		cid = cid[:12]
	}

	now := time.Now().UTC()
	sess := &DebugSession{
		ID:           sessionID,
		DeploymentID: deployID,
		ProjectID:    projectID,
		OwnerID:      ownerID,
		ContainerID:  cid,
		Runtime:      "runsc",
		CreatedAt:    now,
		ExpiresAt:    now.Add(DebugShellTTL),
	}

	d.mu.Lock()
	d.sessions[sessionID] = sess
	d.byOwner[ownerID] = sessionID
	d.mu.Unlock()
	return sess, nil
}

// Exec runs a single inspection command inside the caller's ephemeral gVisor
// sandbox with a strict timeout and output cap (stdout+stderr capped at 64 KB).
func (d *DebugShellManager) Exec(ctx context.Context, sessionID string, ownerID int64, command string) (string, int, error) {
	d.mu.Lock()
	sess := d.sessions[sessionID]
	d.mu.Unlock()

	if sess == nil || sess.OwnerID != ownerID {
		return "", -1, fmt.Errorf("debug session not found or expired")
	}
	if time.Now().UTC().After(sess.ExpiresAt) {
		_ = d.Close(sessionID, ownerID)
		return "", -1, fmt.Errorf("debug session TTL expired (10m limit)")
	}
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return "", 0, nil
	}
	if len(trimmed) > 1024 {
		return "", -1, fmt.Errorf("command exceeds 1024 character limit")
	}

	ectx, cancel := context.WithTimeout(ctx, DebugCmdTimeout)
	defer cancel()

	cmd := exec.CommandContext(ectx, "docker", "exec", "--user", "10001:10001", "--workdir", "/workspace", sess.ContainerID, "sh", "-c", trimmed)
	var out cappedBuffer
	out.limit = DebugMaxOutputBytes
	cmd.Stdout = &out
	cmd.Stderr = &out

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		if ectx.Err() == context.DeadlineExceeded {
			return out.buf.String() + "\n[command timed out after 10s]\n", 124, nil
		}
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			return "", -1, err
		}
	}
	text := out.buf.String()
	if out.truncated {
		text += "\n[output truncated at 64 KB]\n"
	}
	return text, exitCode, nil
}

// Close destroys the ephemeral debug container immediately.
func (d *DebugShellManager) Close(sessionID string, ownerID int64) error {
	d.mu.Lock()
	sess := d.sessions[sessionID]
	if sess == nil || sess.OwnerID != ownerID {
		d.mu.Unlock()
		return fmt.Errorf("debug session not found")
	}
	delete(d.sessions, sessionID)
	if d.byOwner[ownerID] == sessionID {
		delete(d.byOwner, ownerID)
	}
	d.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return d.rt.StopAndRemove(ctx, sess.ContainerID)
}

// Get fetches an active session if owned by ownerID and not expired.
func (d *DebugShellManager) Get(sessionID string, ownerID int64) *DebugSession {
	d.mu.Lock()
	defer d.mu.Unlock()
	sess := d.sessions[sessionID]
	if sess == nil || sess.OwnerID != ownerID || time.Now().UTC().After(sess.ExpiresAt) {
		return nil
	}
	return sess
}

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	rem := c.limit - c.buf.Len()
	if rem <= 0 {
		c.truncated = true
		return len(p), nil
	}
	if len(p) > rem {
		c.truncated = true
		c.buf.Write(p[:rem])
		return len(p), nil
	}
	return c.buf.Write(p)
}

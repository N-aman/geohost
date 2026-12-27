package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SnapshotBenchmarkResult captures real, measured gVisor (runsc) standalone
// OCI checkpoint/restore timings and live RAM-state preservation proof.
type SnapshotBenchmarkResult struct {
	ProjectID         int64     `json:"project_id"`
	Image             string    `json:"image"`
	SandboxID         string    `json:"sandbox_id"`
	ColdBootMS        int64     `json:"cold_boot_ms"`
	CheckpointMS      int64     `json:"checkpoint_ms"`
	CheckpointBytes   int64     `json:"checkpoint_bytes"`
	RestoreMS         int64     `json:"restore_ms"`
	CounterBefore     string    `json:"counter_before"`
	CounterAfterNow   string    `json:"counter_after_now"`
	CounterAfter500MS string    `json:"counter_after_500ms"`
	StatePreserved    bool      `json:"state_preserved"`
	MeasuredAt        time.Time `json:"measured_at"`
}

// SnapshotManager manages standalone OCI bundles under DataDir/snapshots so
// gVisor (runsc) can checkpoint & restore frozen sandbox RAM without dockerd
// deleting config.json on exit.
type SnapshotManager struct {
	mu      sync.Mutex
	rootDir string
	last    map[int64]SnapshotBenchmarkResult
}

func NewSnapshotManager(dataDir string) *SnapshotManager {
	if dataDir == "" {
		dataDir = "/tmp/geohost"
	}
	return &SnapshotManager{
		rootDir: filepath.Join(dataDir, "snapshots"),
		last:    make(map[int64]SnapshotBenchmarkResult),
	}
}

func (sm *SnapshotManager) LastBenchmark(projectID int64) (SnapshotBenchmarkResult, bool) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	r, ok := sm.last[projectID]
	return r, ok
}

// PatchOCISpec modifies a `runsc spec` config.json map cleanly for headless
// detached execution with explicit argv, hostname, and writable rootfs.
func PatchOCISpec(spec map[string]any, args []string, hostname string) map[string]any {
	if spec == nil {
		spec = map[string]any{}
	}
	proc, _ := spec["process"].(map[string]any)
	if proc == nil {
		proc = map[string]any{}
	}
	proc["terminal"] = false
	proc["args"] = args
	spec["process"] = proc

	root, _ := spec["root"].(map[string]any)
	if root == nil {
		root = map[string]any{}
	}
	root["readonly"] = false
	spec["root"] = root

	if hostname != "" {
		spec["hostname"] = hostname
	}
	return spec
}

// RunRoundTripBenchmark executes a real end-to-end standalone gVisor checkpoint/restore
// round-trip on a fresh Node.js counter sandbox, proving frozen JS heap memory survives
// full sandbox teardown and restores in sub-100ms scale.
func (sm *SnapshotManager) RunRoundTripBenchmark(ctx context.Context, projectID int64) (SnapshotBenchmarkResult, error) {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	if _, err := exec.LookPath("runsc"); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("gVisor runsc binary not found on host")
	}
	image := "node:20-alpine"
	sandboxID := fmt.Sprintf("gh-snap-%d-%d", projectID, time.Now().Unix())
	work := filepath.Join(sm.rootDir, fmt.Sprintf("bench-%d", projectID))
	rootfs := filepath.Join(work, "rootfs")
	ckpt := filepath.Join(work, "ckpt")
	state := filepath.Join(work, "state")

	cleanup := func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		_ = exec.CommandContext(cctx, "sudo", "runsc", "--root="+state, "kill", sandboxID, "SIGKILL").Run()
		time.Sleep(150 * time.Millisecond)
		_ = exec.CommandContext(cctx, "sudo", "runsc", "--root="+state, "delete", "-force", sandboxID).Run()
		_ = exec.CommandContext(cctx, "sudo", "umount", filepath.Join(state, "null-netns")).Run()
		_ = exec.CommandContext(cctx, "sudo", "rm", "-rf", work).Run()
	}
	cleanup()
	defer cleanup()

	for _, d := range []string{rootfs, ckpt, state} {
		if err := exec.CommandContext(ctx, "sudo", "mkdir", "-p", d).Run(); err != nil {
			return SnapshotBenchmarkResult{}, fmt.Errorf("mkdir %s: %w", d, err)
		}
	}

	// 1. Export clean rootfs from Docker image into standalone OCI bundle
	cidOut, err := exec.CommandContext(ctx, "docker", "create", image).Output()
	if err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("docker create %s: %w", image, err)
	}
	cid := strings.TrimSpace(string(cidOut))
	defer func() { _ = exec.Command("docker", "rm", "-f", cid).Run() }()

	exportCmd := exec.CommandContext(ctx, "docker", "export", cid)
	tarCmd := exec.CommandContext(ctx, "sudo", "tar", "-x", "-C", rootfs)
	pipe, err := exportCmd.StdoutPipe()
	if err != nil {
		return SnapshotBenchmarkResult{}, err
	}
	tarCmd.Stdin = pipe
	if err := tarCmd.Start(); err != nil {
		return SnapshotBenchmarkResult{}, err
	}
	if err := exportCmd.Run(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("docker export: %w", err)
	}
	if err := tarCmd.Wait(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("extract rootfs: %w", err)
	}

	// 2. Generate OCI config.json via `runsc spec` and patch for Node heap counter
	specCmd := exec.CommandContext(ctx, "sudo", "runsc", "spec")
	specCmd.Dir = work
	if out, err := specCmd.CombinedOutput(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("runsc spec: %s (%w)", string(out), err)
	}
	cfgPath := filepath.Join(work, "config.json")
	rawSpec, err := exec.CommandContext(ctx, "sudo", "cat", cfgPath).Output()
	if err != nil {
		return SnapshotBenchmarkResult{}, err
	}
	var spec map[string]any
	if err := json.Unmarshal(rawSpec, &spec); err != nil {
		return SnapshotBenchmarkResult{}, err
	}
	js := "const fs=require('fs');let n=0;setInterval(()=>{n++;fs.writeFileSync('/tmp/counter.txt',String(n))},100);fs.writeFileSync('/tmp/counter.txt','0')"
	patched := PatchOCISpec(spec, []string{"/usr/local/bin/node", "-e", js}, fmt.Sprintf("gh-snap-%d", projectID))
	patchedBytes, _ := json.MarshalIndent(patched, "", "  ")
	writeCmd := exec.CommandContext(ctx, "sudo", "tee", cfgPath)
	writeCmd.Stdin = bytes.NewReader(patchedBytes)
	writeCmd.Stdout = nil
	if err := writeCmd.Run(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("writing config.json: %w", err)
	}

	// 3. Cold boot sandbox
	t0 := time.Now()
	if out, err := exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "--network=none", "run", "--detach", "--bundle="+work, sandboxID).CombinedOutput(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("runsc run: %s (%w)", string(out), err)
	}
	time.Sleep(600 * time.Millisecond)
	coldBootMS := time.Since(t0).Milliseconds()

	beforeBytes, err := exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "exec", sandboxID, "cat", "/tmp/counter.txt").Output()
	if err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("reading pre-checkpoint counter: %w", err)
	}
	before := strings.TrimSpace(string(beforeBytes))

	// 4. Checkpoint live gVisor sandbox RAM (flate-best-speed)
	tc0 := time.Now()
	if out, err := exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "checkpoint", "--compression=flate-best-speed", "--image-path="+ckpt, sandboxID).CombinedOutput(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("runsc checkpoint: %s (%w)", string(out), err)
	}
	ckptMS := time.Since(tc0).Milliseconds()
	ckptImg := filepath.Join(ckpt, "checkpoint.img")
	var ckptBytes int64
	if szOut, err := exec.CommandContext(ctx, "sudo", "stat", "-c", "%s", ckptImg).Output(); err == nil {
		ckptBytes, _ = strconv.ParseInt(strings.TrimSpace(string(szOut)), 10, 64)
	}

	// 5. Completely delete sandbox state before restoring from frozen RAM
	_ = exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "delete", "-force", sandboxID).Run()

	// 6. Restore sandbox from compressed RAM image
	tr0 := time.Now()
	if out, err := exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "--network=none", "restore", "--image-path="+ckpt, "--bundle="+work, "--detach", sandboxID).CombinedOutput(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("runsc restore: %s (%w)", string(out), err)
	}
	restoreMS := time.Since(tr0).Milliseconds()

	nowBytes, _ := exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "exec", sandboxID, "cat", "/tmp/counter.txt").Output()
	afterNow := strings.TrimSpace(string(nowBytes))
	time.Sleep(500 * time.Millisecond)
	laterBytes, _ := exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "exec", sandboxID, "cat", "/tmp/counter.txt").Output()
	afterLater := strings.TrimSpace(string(laterBytes))

	bInt, _ := strconv.Atoi(before)
	nInt, _ := strconv.Atoi(afterNow)
	lInt, _ := strconv.Atoi(afterLater)

	res := SnapshotBenchmarkResult{
		ProjectID:         projectID,
		Image:             image,
		SandboxID:         sandboxID,
		ColdBootMS:        coldBootMS,
		CheckpointMS:      ckptMS,
		CheckpointBytes:   ckptBytes,
		RestoreMS:         restoreMS,
		CounterBefore:     before,
		CounterAfterNow:   afterNow,
		CounterAfter500MS: afterLater,
		StatePreserved:    bInt > 0 && nInt >= bInt && lInt > nInt,
		MeasuredAt:        time.Now().UTC(),
	}
	sm.last[projectID] = res
	return res, nil
}

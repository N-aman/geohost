package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SnapshotBenchmarkResult captures real, measured gVisor (runsc) standalone
// OCI checkpoint/restore timings on an ISOLATED netns+veth HTTP server, proving
// frozen Node.js heap state survives full sandbox teardown and serves live HTTP
// immediately after restore.
type SnapshotBenchmarkResult struct {
	ProjectID        int64     `json:"project_id"`
	Image            string    `json:"image"`
	SandboxID        string    `json:"sandbox_id"`
	NetworkMode      string    `json:"network_mode"`
	ColdBootMS       int64     `json:"cold_boot_ms"`
	CheckpointMS     int64     `json:"checkpoint_ms"`
	CheckpointBytes  int64     `json:"checkpoint_bytes"`
	RestoreMS        int64     `json:"restore_ms"`
	HTTPBefore       string    `json:"http_before"`
	HTTPAfter1       string    `json:"http_after_1"`
	HTTPAfter2       string    `json:"http_after_2"`
	CounterBefore    string    `json:"counter_before"`
	CounterAfterNow  string    `json:"counter_after_now"`
	CounterAfter500MS string   `json:"counter_after_500ms"`
	StatePreserved   bool      `json:"state_preserved"`
	MeasuredAt       time.Time `json:"measured_at"`
}

// SnapshotManager manages standalone OCI bundles under DataDir/snapshots so
// gVisor (runsc) can checkpoint & restore frozen sandbox RAM over isolated
// netns+veth pairs without dockerd deleting config.json on exit.
type SnapshotManager struct {
	mu          sync.Mutex
	rootDir     string
	last        map[int64]SnapshotBenchmarkResult
	projMu      map[int64]*sync.Mutex
	slots       map[int]bool
	fetchBodyFn func(context.Context, string) (string, error)
}

func NewSnapshotManager(dataDir string) *SnapshotManager {
	if dataDir == "" {
		dataDir = "/tmp/geohost"
	}
	return &SnapshotManager{
		rootDir: filepath.Join(dataDir, "snapshots"),
		last:    make(map[int64]SnapshotBenchmarkResult),
		projMu:  make(map[int64]*sync.Mutex),
		slots:   make(map[int]bool),
	}
}

func (sm *SnapshotManager) projectLock(projectID int64) *sync.Mutex {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	m, ok := sm.projMu[projectID]
	if !ok {
		m = &sync.Mutex{}
		sm.projMu[projectID] = m
	}
	return m
}

func (sm *SnapshotManager) allocSlot(projectID int64) (int, error) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	pref := int(projectID%230) + 10
	for off := 0; off < 230; off++ {
		s := 10 + ((pref - 10 + off) % 230)
		if !sm.slots[s] {
			sm.slots[s] = true
			return s, nil
		}
	}
	return 0, fmt.Errorf("no free snapshot netns slots available")
}

func (sm *SnapshotManager) freeSlot(slot int) {
	sm.mu.Lock()
	delete(sm.slots, slot)
	sm.mu.Unlock()
}

func (sm *SnapshotManager) LastBenchmark(projectID int64) (SnapshotBenchmarkResult, bool) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	r, ok := sm.last[projectID]
	return r, ok
}

// PatchOCISpec modifies a `runsc spec` config.json map cleanly for headless
// detached execution with explicit argv, hostname, writable rootfs, and an
// optional persistent isolated Linux network namespace path.
func PatchOCISpec(spec map[string]any, args []string, hostname, netnsPath string) map[string]any {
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
	if netnsPath != "" {
		linux, _ := spec["linux"].(map[string]any)
		if linux == nil {
			linux = map[string]any{}
		}
		if rawNS, ok := linux["namespaces"].([]any); ok {
			for _, item := range rawNS {
				if m, ok := item.(map[string]any); ok && m["type"] == "network" {
					m["path"] = netnsPath
				}
			}
		}
		spec["linux"] = linux
	}
	return spec
}

func fetchHTTPBody(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return strings.TrimSpace(string(b)), nil
}

// RunRoundTripBenchmark executes a real end-to-end isolated netns+veth gVisor
// HTTP checkpoint/restore round-trip, proving live TCP/HTTP resumes immediately
// after restore with preserved in-memory request count (hits=1 -> hits=2 -> hits=3).
func (sm *SnapshotManager) RunRoundTripBenchmark(ctx context.Context, projectID int64) (SnapshotBenchmarkResult, error) {
	pmu := sm.projectLock(projectID)
	pmu.Lock()
	defer pmu.Unlock()

	if _, err := exec.LookPath("runsc"); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("gVisor runsc binary not found on host")
	}
	image := "node:20-alpine"
	sandboxID := fmt.Sprintf("gh-snap-%d-%d", projectID, time.Now().UnixNano())
	work := filepath.Join(sm.rootDir, fmt.Sprintf("bench-%d", projectID))
	rootfs := filepath.Join(work, "rootfs")
	ckpt := filepath.Join(work, "ckpt")
	state := filepath.Join(work, "state")

	// Dynamically allocate a collision-free /30 subnet slot (no projectID % 180 collisions)
	slot, err := sm.allocSlot(projectID)
	if err != nil {
		return SnapshotBenchmarkResult{}, err
	}
	defer sm.freeSlot(slot)
	nsName := fmt.Sprintf("gh-snap-%d-%d", projectID, slot)
	nsPath := "/var/run/netns/" + nsName
	vethH := fmt.Sprintf("vghh%d", slot)
	vethC := fmt.Sprintf("vghc%d", slot)
	hostIP := fmt.Sprintf("10.201.%d.1/30", slot)
	guestIP := fmt.Sprintf("10.201.%d.2/30", slot)
	httpURL := fmt.Sprintf("http://10.201.%d.2:3000/", slot)

	cleanup := func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		_ = exec.CommandContext(cctx, "sudo", "runsc", "--root="+state, "kill", sandboxID, "SIGKILL").Run()
		time.Sleep(150 * time.Millisecond)
		_ = exec.CommandContext(cctx, "sudo", "runsc", "--root="+state, "delete", "-force", sandboxID).Run()
		_ = exec.CommandContext(cctx, "sudo", "ip", "netns", "del", nsName).Run()
		_ = exec.CommandContext(cctx, "sudo", "ip", "link", "del", vethH).Run()
		_ = exec.CommandContext(cctx, "sudo", "umount", filepath.Join(state, "null-netns")).Run()
		_ = exec.CommandContext(cctx, "sudo", "rm", "-rf", work).Run()
	}
	cleanup()
	defer cleanup()

	// 1. Setup isolated netns + veth pair
	netCmds := [][]string{
		{"sudo", "ip", "netns", "add", nsName},
		{"sudo", "ip", "link", "add", vethH, "type", "veth", "peer", "name", vethC},
		{"sudo", "ip", "link", "set", vethC, "netns", nsName},
		{"sudo", "ip", "addr", "add", hostIP, "dev", vethH},
		{"sudo", "ip", "link", "set", vethH, "up"},
		{"sudo", "ip", "netns", "exec", nsName, "ip", "addr", "add", guestIP, "dev", vethC},
		{"sudo", "ip", "netns", "exec", nsName, "ip", "link", "set", vethC, "up"},
		{"sudo", "ip", "netns", "exec", nsName, "ip", "link", "set", "lo", "up"},
	}
	for _, argv := range netCmds {
		if out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput(); err != nil {
			return SnapshotBenchmarkResult{}, fmt.Errorf("netns setup %v: %s (%w)", argv, string(out), err)
		}
	}

	for _, d := range []string{rootfs, ckpt, state} {
		if err := exec.CommandContext(ctx, "sudo", "mkdir", "-p", d).Run(); err != nil {
			return SnapshotBenchmarkResult{}, fmt.Errorf("mkdir %s: %w", d, err)
		}
	}

	// 2. Export clean rootfs from Docker image into standalone OCI bundle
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

	// 3. Generate & patch OCI config.json for live Node.js HTTP counter server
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
	js := "const h=require('http');let n=0;h.createServer((q,s)=>{s.end('hits='+(++n))}).listen(3000,'0.0.0.0')"
	patched := PatchOCISpec(spec, []string{"/usr/local/bin/node", "-e", js}, fmt.Sprintf("gh-snap-%d", projectID), nsPath)
	patchedBytes, _ := json.MarshalIndent(patched, "", "  ")
	writeCmd := exec.CommandContext(ctx, "sudo", "tee", cfgPath)
	writeCmd.Stdin = bytes.NewReader(patchedBytes)
	writeCmd.Stdout = nil
	if err := writeCmd.Run(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("writing config.json: %w", err)
	}

	// 4. Cold boot sandbox & wait for HTTP 200 (hits=1)
	t0 := time.Now()
	if out, err := exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "--network=sandbox", "run", "--detach", "--bundle="+work, sandboxID).CombinedOutput(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("runsc run: %s (%w)", string(out), err)
	}
	fetchFn := fetchHTTPBody
	if sm.fetchBodyFn != nil {
		fetchFn = sm.fetchBodyFn
	}
	var httpBefore string
	for i := 0; i < 30; i++ {
		if body, bErr := fetchFn(ctx, httpURL); bErr == nil && strings.HasPrefix(body, "hits=") {
			httpBefore = body
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	coldBootMS := time.Since(t0).Milliseconds()
	if httpBefore == "" {
		return SnapshotBenchmarkResult{}, fmt.Errorf("sandbox HTTP server did not respond on %s", httpURL)
	}

	// 5. Checkpoint live networked HTTP sandbox RAM (flate-best-speed)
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

	// 6. Completely delete sandbox state before restoring from frozen RAM
	_ = exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "delete", "-force", sandboxID).Run()

	// Key step: re-attach guest IPv4 to veth inside isolated netns so gVisor netstack re-imports it on restore
	_ = exec.CommandContext(ctx, "sudo", "ip", "netns", "exec", nsName, "ip", "addr", "add", guestIP, "dev", vethC).Run()
	_ = exec.CommandContext(ctx, "sudo", "ip", "netns", "exec", nsName, "ip", "link", "set", vethC, "up").Run()

	// 7. Restore HTTP sandbox from compressed RAM image & hit HTTP immediately!
	tr0 := time.Now()
	if out, err := exec.CommandContext(ctx, "sudo", "runsc", "--root="+state, "--network=sandbox", "restore", "--image-path="+ckpt, "--bundle="+work, "--detach", sandboxID).CombinedOutput(); err != nil {
		return SnapshotBenchmarkResult{}, fmt.Errorf("runsc restore: %s (%w)", string(out), err)
	}
	restoreMS := time.Since(tr0).Milliseconds()

	httpAfter1, _ := fetchFn(ctx, httpURL)
	httpAfter2, _ := fetchFn(ctx, httpURL)

	res := SnapshotBenchmarkResult{
		ProjectID:         projectID,
		Image:             image,
		SandboxID:         sandboxID,
		NetworkMode:       "isolated netns+veth (" + httpURL + ")",
		ColdBootMS:        coldBootMS,
		CheckpointMS:      ckptMS,
		CheckpointBytes:   ckptBytes,
		RestoreMS:         restoreMS,
		HTTPBefore:        httpBefore,
		HTTPAfter1:        httpAfter1,
		HTTPAfter2:        httpAfter2,
		CounterBefore:     httpBefore,
		CounterAfterNow:   httpAfter1,
		CounterAfter500MS: httpAfter2,
		StatePreserved:    httpBefore == "hits=1" && httpAfter1 == "hits=2" && httpAfter2 == "hits=3",
		MeasuredAt:        time.Now().UTC(),
	}
	sm.last[projectID] = res
	return res, nil
}

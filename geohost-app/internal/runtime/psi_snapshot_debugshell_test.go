package runtime

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
)

func TestPSIEvaluationAndReadHostPressure(t *testing.T) {
	// All 4 rejection thresholds + OK
	cases := []struct {
		snap    PressureSnapshot
		minDisk uint64
		want    bool
	}{
		{PressureSnapshot{MemFullAvg10: 15.0}, 0, false},
		{PressureSnapshot{MemSomeAvg10: 40.0}, 0, false},
		{PressureSnapshot{CPUSomeAvg10: 85.0}, 0, false},
		{PressureSnapshot{DiskFreeBytes: 100, DiskFreeMB: 0}, 1024 * 1024, false},
		{PressureSnapshot{MemFullAvg10: 1.0, MemSomeAvg10: 5.0, CPUSomeAvg10: 10.0, DiskFreeBytes: 5000000}, 1024, true},
	}
	for i, tc := range cases {
		got := EvaluateBuildAdmission(tc.snap, tc.minDisk)
		if got.AdmitBuilds != tc.want {
			t.Fatalf("case %d: got AdmitBuilds=%v (%s), want %v", i, got.AdmitBuilds, got.AdmissionReason, tc.want)
		}
	}

	snap := ReadHostPressure("", 1024)
	if snap.AdmissionReason == "" {
		t.Fatal("expected non-empty admission reason")
	}
	snap2 := ReadHostPressure(t.TempDir(), 0)
	if goruntime.GOOS == "linux" && snap2.DiskFreeBytes == 0 {
		t.Fatal("expected non-zero disk free bytes on linux")
	}
}

func TestSnapshotBenchmarkFakeCLIAndDebugShellEdgePaths(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("POSIX fake CLI shims require Unix shell")
	}
	binDir := t.TempDir()
	dockerScript := `#!/bin/sh
if [ "$1" = "info" ]; then echo '{"runsc":{}}'; exit 0; fi
if [ "$1" = "create" ]; then echo 'cid-snap-1'; exit 0; fi
if [ "$1" = "export" ]; then echo 'tarstream'; exit 0; fi
if [ "$1" = "rm" ] || [ "$1" = "stop" ] || [ "$1" = "run" ] || [ "$1" = "exec" ]; then echo 'dbg-123'; exit 0; fi
if [ "$1" = "inspect" ]; then echo 'ok'; exit 0; fi
exit 0
`
	sudoScript := `#!/bin/sh
if [ "$1" = "mkdir" ]; then shift; mkdir "$@"; exit 0; fi
if [ "$1" = "tar" ]; then cat >/dev/null; exit 0; fi
if [ "$1" = "cat" ]; then echo '{"process":{"args":["/bin/sh"]}}'; exit 0; fi
if [ "$1" = "tee" ]; then cat >/dev/null; exit 0; fi
if [ "$1" = "stat" ]; then echo '12345'; exit 0; fi
if [ "$1" = "ip" ]; then exit 0; fi
if [ "$1" = "runsc" ]; then exit 0; fi
exit 0
`
	runscScript := "#!/bin/sh\necho ok\nexit 0\n"
	for name, body := range map[string]string{"docker": dockerScript, "sudo": sudoScript, "runsc": runscScript} {
		_ = os.WriteFile(filepath.Join(binDir, name), []byte(body), 0o755)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	// Exercise RunRoundTripBenchmark full end-to-end with stubbed HTTP counter
	sm := NewSnapshotManager(t.TempDir())
	hits := 0
	sm.fetchBodyFn = func(ctx context.Context, url string) (string, error) {
		hits++
		if hits == 1 {
			return "hits=1", nil
		}
		if hits == 2 {
			return "hits=2", nil
		}
		return "hits=3", nil
	}
	resSnap, err := sm.RunRoundTripBenchmark(context.Background(), 1)
	if err != nil || !resSnap.StatePreserved || resSnap.CheckpointBytes != 12345 {
		t.Fatalf("expected preserved snapshot benchmark, got %+v err=%v", resSnap, err)
	}

	// DebugShell Start / Exec / Get / Close / StartReaper / cappedBuffer
	m := NewManager(Config{Enabled: true, ResolvConfPath: filepath.Join(t.TempDir(), "resolv.conf")})
	dsm := NewDebugShellManager(m)
	rctx, rcancel := context.WithCancel(context.Background())
	dsm.StartReaper(rctx)
	defer rcancel()
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "index.html"), []byte("<h1>hi</h1>"), 0o644)
	sess, err := dsm.Start(context.Background(), "s1", 1, 10, 77, ws)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if dsm.Get("s1", 1) == nil || dsm.Get("s1", 99) != nil {
		t.Fatal("unexpected Get result")
	}
	// Starting second session for same owner replaces first
	if _, err := dsm.Start(context.Background(), "s2", 1, 10, 78, ws); err != nil {
		t.Fatalf("second Start failed: %v", err)
	}
	if _, _, err := dsm.Exec(context.Background(), "s2", 99, "ls"); err == nil {
		t.Fatal("expected wrong-owner Exec error")
	}
	if out, code, err := dsm.Exec(context.Background(), "s2", 1, "   "); err != nil || code != 0 || out != "" {
		t.Fatalf("expected empty command no-op, got out=%q code=%d err=%v", out, code, err)
	}
	if _, _, err := dsm.Exec(context.Background(), "s2", 1, string(make([]byte, 1025))); err == nil {
		t.Fatal("expected over-limit command Exec error")
	}
	if out, code, err := dsm.Exec(context.Background(), "s2", 1, "ls"); err != nil || code != 0 || out == "" {
		t.Fatalf("Exec got out=%q code=%d err=%v", out, code, err)
	}
	_ = sess
	if err := dsm.Close("s2", 99); err == nil {
		t.Fatal("expected wrong-owner Close error")
	}
	if err := dsm.Close("s2", 1); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	var cb cappedBuffer
	cb.limit = 4
	_, _ = cb.Write([]byte("abcdef"))
	_, _ = cb.Write([]byte("xyz"))
	if cb.buf.String() != "abcd" || !cb.truncated {
		t.Fatalf("expected cappedBuffer 'abcd' truncated=true, got %q %v", cb.buf.String(), cb.truncated)
	}
}

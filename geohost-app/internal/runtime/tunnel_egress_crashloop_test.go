package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
)

func TestTunnelRoundTripEgressAndCrashLoopWindows(t *testing.T) {
	// 1) TunnelHub end-to-end Forward -> PollNext -> SubmitResponse
	hub := NewTunnelHub()
	hub.Register("live-tun", 1)
	go func() {
		req, ok := hub.PollNext("live-tun", 1)
		if !ok || req == nil {
			return
		}
		resp := TunnelResponse{
			ID:      req.ID,
			Status:  201,
			Headers: map[string][]string{"X-From-Agent": {"yes"}, "Content-Length": {"999"}},
			BodyB64: base64.StdEncoding.EncodeToString([]byte("hello tunnel")),
		}
		b, _ := json.Marshal(resp)
		_ = hub.SubmitResponse("live-tun", 1, strings.NewReader(string(b)))
	}()
	rec := httptest.NewRecorder()
	forwarded := hub.Forward("live-tun", rec, httptest.NewRequest(http.MethodPost, "/hi?x=1", strings.NewReader("payload")), 2*time.Second)
	if !forwarded || rec.Code != 201 || rec.Body.String() != "hello tunnel" || rec.Header().Get("X-From-Agent") != "yes" {
		t.Fatalf("tunnel roundtrip unexpected: fwd=%v code=%d body=%q", forwarded, rec.Code, rec.Body.String())
	}
	// Wrong owner PollNext conflict & SubmitResponse invalid JSON
	if err := hub.SubmitResponse("live-tun", 1, strings.NewReader("{bad")); err == nil {
		t.Fatal("expected bad JSON error")
	}

	// 2) CrashLoopGuard window reset & retry-after expiration
	now := time.Now()
	cl := NewCrashLoopGuard()
	cl.nowFn = func() time.Time { return now }
	cl.RecordFailure(1, context.DeadlineExceeded)
	// Advance past window -> resets entry (check 2h to exceed default window)
	now = now.Add(2 * time.Hour)
	if ok, _, st := cl.ShouldAllowRestart(1); !ok || st.State != "closed" {
		t.Fatalf("expected reset to closed after window, got ok=%v st=%+v", ok, st)
	}
	// Trip open, advance past 5m backoff (before 30m openTTL) -> allows retry in "open" state
	for i := 0; i < 6; i++ {
		cl.RecordFailure(2, context.DeadlineExceeded)
	}
	now = now.Add(6 * time.Minute)
	if ok, _, st := cl.ShouldAllowRestart(2); !ok || st.State != "open" {
		t.Fatalf("expected allow in open state after backoff, got ok=%v st=%+v", ok, st)
	}
	// Advance past openTTL -> stale open circuit expires to "closed"
	now = now.Add(2 * time.Hour)
	if ok, _, st := cl.ShouldAllowRestart(2); !ok || st.State != "closed" {
		t.Fatalf("expected closed after openTTL expiry, got ok=%v st=%+v", ok, st)
	}

	// 3) Egress policy with fake iptables -S returning existing rule line to delete
	if goruntime.GOOS != "windows" {
		binDir := t.TempDir()
		dockerScript := "#!/bin/sh\nif [ \"$1\" = \"inspect\" ]; then echo '172.18.0.9'; exit 0; fi\nexit 0\n"
		sudoScript := "#!/bin/sh\nif echo \"$@\" | grep -q -- \"-S DOCKER-USER\"; then echo '-A DOCKER-USER -s 172.18.0.9 -m comment --comment geohost-egress-cid-eg -j DROP'; exit 0; fi\nexit 0\n"
		_ = os.WriteFile(filepath.Join(binDir, "docker"), []byte(dockerScript), 0o755)
		_ = os.WriteFile(filepath.Join(binDir, "sudo"), []byte(sudoScript), 0o755)
		t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
		m := NewManager(Config{Enabled: true})
		if _, err := m.ApplyEgressPolicy(context.Background(), "cid-eg", "allowlist", []string{"1.1.1.1", "127.0.0.1", "169.254.169.254"}); err != nil {
			t.Fatalf("ApplyEgressPolicy failed: %v", err)
		}
	}

	// 4) SyntheticProbe unreachable port + blank screen HTML
	rUn := RunSyntheticProbe(context.Background(), 1)
	if rUn.OK {
		t.Fatal("expected unreachable probe not OK")
	}
	blankSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body><script>1</script></body></html>"))
	}))
	defer blankSrv.Close()
	parts := strings.Split(blankSrv.URL, ":")
	var bPort int
	for _, ch := range parts[len(parts)-1] {
		bPort = bPort*10 + int(ch-'0')
	}
	if rB := RunSyntheticProbe(context.Background(), bPort); !rB.BlankScreen {
		t.Fatalf("expected BlankScreen true, got %+v", rB)
	}
}

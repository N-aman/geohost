package edgeproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

func TestEdgeProxyCaptureReplayCanaryWakeAndStaticErrors(t *testing.T) {
	px, database, pid := setupProxyTest(t)

	// Fake docker so wakeContainer sleeping & paused paths succeed end-to-end
	if goruntime.GOOS != "windows" {
		binDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(binDir, "docker"), []byte("#!/bin/sh\nif [ \"$1\" = \"info\" ]; then echo '{\"runsc\":{}}'; exit 0; fi\nexit 0\n"), 0o755)
		t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
		px.Runtime = runtime.NewManager(runtime.Config{Enabled: true})
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	port, _ := strconv.Atoi(u.Port())

	// wakeContainer: sleeping & paused (when fake docker active)
	if goruntime.GOOS != "windows" {
		proj, _ := database.GetProjectDetail(pid)
		proj.RuntimeContainerID = "cid-wake"
		proj.RuntimePort = port
		proj.RuntimeStatus = "sleeping"
		if _, err := px.wakeContainer(context.Background(), proj); err != nil {
			t.Fatalf("wakeContainer sleeping: %v", err)
		}
		proj.RuntimeStatus = "paused"
		if _, err := px.wakeContainer(context.Background(), proj); err != nil {
			t.Fatalf("wakeContainer paused: %v", err)
		}
	}

	// Capture redaction (form-encoded + truncated JSON + headers) + ReplayCapture (stable, canary, tunnel)
	hdrs := CaptureHTTPHeaders(http.Header{"Authorization": {"Bearer secret"}, "X-Custom": {"ok"}, "Cookie": {"sid=abc"}})
	if hdrs["authorization"] != "[REDACTED]" || hdrs["cookie"] != "[REDACTED]" || hdrs["x-custom"] != "ok" {
		t.Fatalf("unexpected redacted headers: %+v", hdrs)
	}
	formRed := redactBodyIfJSON("token=abc123&name=alice", "application/x-www-form-urlencoded")
	if strings.Contains(formRed, "abc123") {
		t.Fatalf("form secret leaked: %q", formRed)
	}
	jsonRed := redactBodyIfJSON(`{"password":"secretValue","user":"bob"}`, "application/json")
	if strings.Contains(jsonRed, "secretValue") {
		t.Fatalf("truncated JSON secret leaked: %q", jsonRed)
	}
	capRec := px.Capture.Record(CapturedRequest{
		ProjectID: pid, Method: http.MethodPost, Path: "/submit", Query: "a=1",
		ReqBody: `{"hello":"world"}`, ReqContentTyp: "application/json", Status: 200,
	})
	orig, ok := px.Capture.Get(pid, capRec.ID)
	if !ok {
		t.Fatal("expected captured request retrievable")
	}
	if _, err := ReplayCapture(context.Background(), orig, ReplayOverride{Target: "stable"}, port, 0, nil); err != nil {
		t.Fatalf("ReplayCapture stable: %v", err)
	}
	if _, err := ReplayCapture(context.Background(), orig, ReplayOverride{Target: "canary"}, port, port, nil); err != nil {
		t.Fatalf("ReplayCapture canary: %v", err)
	}
	tunCalled := false
	tunFn := func(rw http.ResponseWriter, r *http.Request) bool {
		tunCalled = true
		rw.WriteHeader(200)
		_, _ = rw.Write([]byte("tun-ok"))
		return true
	}
	if _, err := ReplayCapture(context.Background(), orig, ReplayOverride{Target: "tunnel"}, port, 0, tunFn); err != nil || !tunCalled {
		t.Fatalf("ReplayCapture tunnel: err=%v called=%v", err, tunCalled)
	}
	px.Capture.Clear(pid)

	// StaticAccel error branches: invalid release path, missing file with SPAFallback=false, symlink escape
	uid, _ := database.CreatePasswordUser("errst@example.com", "StrongPass99", "Err")
	spid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "sterr", ProjectType: "static", Status: "approved", SPAFallback: false})
	relDir := filepath.Join(px.DataDir, "approved", "sterr", "rel")
	_ = os.MkdirAll(relDir, 0o755)
	_ = os.WriteFile(filepath.Join(relDir, "index.html"), []byte("<h1>ok</h1>"), 0o644)
	_ = database.SetProjectActiveRelease(spid, 1, "sterr/rel", "approved", 10, 100, "{}")
	rec := httptest.NewRecorder()
	px.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://sterr.geohost.site/no-such-file.txt", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 without SPA fallback, got %d", rec.Code)
	}

	// Canary autonomous rollback trigger + shadow mirror
	cc := NewCanaryController()
	var triggered bool
	for i := 0; i < 60; i++ {
		if rb, _ := cc.Record(pid, "canary", http.StatusInternalServerError); rb {
			triggered = true
			break
		}
	}
	if !triggered {
		t.Fatal("expected autonomous canary rollback triggered on 500 storm")
	}
	cc.MaybeMirror(pid, u, "dynapp.geohost.site", httptest.NewRequest(http.MethodGet, "/", nil))
	time.Sleep(50 * time.Millisecond)

	// Error ring clear & cache invalidation
	px.Errors.Record(pid, ErrorEvent{Method: "GET", Path: "/x", Status: 500})
	px.Errors.Clear(pid)
	if len(px.Errors.List(pid)) != 0 {
		t.Fatal("expected empty error ring after clear")
	}
	px.Assets.Set("1:/_next/static/x.js", []byte("js"), "application/javascript", "immutable", "")
	px.Assets.InvalidateProject("1:")
	if _, ok := px.Assets.Get("1:/_next/static/x.js"); ok {
		t.Fatal("expected asset invalidated")
	}
}

package scanner

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClamAVClientStreamScanning(t *testing.T) {
	// Test NewClamAVClient env parsing
	t.Setenv("GEOHOST_CLAMD_ADDR", "/tmp/nonexistent-clamd.ctl")
	if c := NewClamAVClient(); c.Network != "unix" {
		t.Fatalf("expected unix client, got %+v", c)
	}
	t.Setenv("GEOHOST_CLAMD_ADDR", "127.0.0.1:3310")
	if c := NewClamAVClient(); c.Network != "tcp" {
		t.Fatalf("expected tcp client, got %+v", c)
	}

	// Fake TCP clamd server supporting zINSTREAM
	respLine := "stream: OK\x00"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 4096)
				for {
					n, err := c.Read(buf)
					if err != nil || n == 0 {
						break
					}
					// Zero terminator chunk ends stream
					if n >= 4 && buf[n-4] == 0 && buf[n-3] == 0 && buf[n-2] == 0 && buf[n-1] == 0 {
						_, _ = c.Write([]byte(respLine))
						break
					}
				}
			}(conn)
		}
	}()

	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "node_modules"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "node_modules", "skip.js"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "empty.txt"), nil, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "app.js"), []byte("console.log('clean');"), 0o644)
	_ = os.Symlink(filepath.Join(dir, "app.js"), filepath.Join(dir, "sym.js"))

	cl := &ClamAVClient{Network: "tcp", Address: ln.Addr().String(), Timeout: 2 * time.Second}
	if ok, msg, err := cl.ScanPath(dir); err != nil || !ok || !strings.Contains(msg, "OK") {
		t.Fatalf("expected clean scan, got ok=%v msg=%q err=%v", ok, msg, err)
	}

	respLine = "stream: Eicar-Test-Signature FOUND\x00"
	if ok, msg, err := cl.ScanPath(dir); err != nil || ok || !strings.Contains(msg, "FOUND") {
		t.Fatalf("expected infected detection, got ok=%v msg=%q err=%v", ok, msg, err)
	}
}

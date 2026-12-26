package scanner

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestClamAVStreamProtocol(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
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
				hdr := make([]byte, len("zINSTREAM\x00"))
				if _, err := io.ReadFull(c, hdr); err != nil {
					return
				}
				var payload bytes.Buffer
				lenBuf := make([]byte, 4)
				for {
					if _, err := io.ReadFull(c, lenBuf); err != nil {
						return
					}
					n := binary.BigEndian.Uint32(lenBuf)
					if n == 0 {
						break
					}
					chunk := make([]byte, n)
					if _, err := io.ReadFull(c, chunk); err != nil {
						return
					}
					payload.Write(chunk)
				}
				if bytes.Contains(payload.Bytes(), []byte("BAD_SIG")) {
					_, _ = c.Write([]byte("stream: Test.Signature FOUND\x00"))
				} else {
					_, _ = c.Write([]byte("stream: OK\x00"))
				}
			}(conn)
		}
	}()

	dir := t.TempDir()
	_ = os.Chmod(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "clean.js"), []byte("console.log('ok')"), 0o600)

	client := &ClamAVClient{Network: "tcp", Address: ln.Addr().String(), Timeout: 3 * time.Second}
	clean, msg, err := client.ScanPath(dir)
	if err != nil || !clean {
		t.Fatalf("expected clean scan, clean=%v msg=%q err=%v", clean, msg, err)
	}

	_ = os.WriteFile(filepath.Join(dir, "evil.js"), []byte("BAD_SIG"), 0o600)
	clean, msg, err = client.ScanPath(dir)
	if err != nil || clean || !bytes.Contains([]byte(msg), []byte("FOUND")) {
		t.Fatalf("expected FOUND detection, clean=%v msg=%q err=%v", clean, msg, err)
	}
}

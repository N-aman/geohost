package scanner

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	clamStreamChunkSize = 32 * 1024
	clamMaxFileBytes    = 15 * 1024 * 1024 // 15 MB per file
	clamMaxFilesScanned = 400
)

type ClamAVClient struct {
	Network string
	Address string
	Timeout time.Duration
}

// NewClamAVClient initializes a client for clamd.
// Default tries Unix socket /var/run/clamav/clamd.ctl first, or TCP 127.0.0.1:3310.
func NewClamAVClient() *ClamAVClient {
	addr := os.Getenv("GEOHOST_CLAMD_ADDR")
	if addr != "" {
		if strings.HasPrefix(addr, "/") {
			return &ClamAVClient{Network: "unix", Address: addr, Timeout: 15 * time.Second}
		}
		return &ClamAVClient{Network: "tcp", Address: addr, Timeout: 15 * time.Second}
	}

	if _, err := os.Stat("/var/run/clamav/clamd.ctl"); err == nil {
		return &ClamAVClient{Network: "unix", Address: "/var/run/clamav/clamd.ctl", Timeout: 15 * time.Second}
	}

	return &ClamAVClient{Network: "tcp", Address: "127.0.0.1:3310", Timeout: 15 * time.Second}
}

// IsAvailable reports whether the configured clamd daemon is currently reachable.
func (c *ClamAVClient) IsAvailable() bool {
	conn, err := net.DialTimeout(c.Network, c.Address, 500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// ScanPath streams files in dirPath to clamd via zINSTREAM so quarantine
// directories can stay strictly mode 0700 without granting clamd filesystem access.
// Returns (clean bool, details string, err error).
func (c *ClamAVClient) ScanPath(dirPath string) (bool, string, error) {
	if !c.IsAvailable() {
		return true, "clamd daemon unavailable (skipped)", nil
	}

	scanned := 0
	var scanErr error
	var infectedMsg string
	clean := true

	_ = filepath.WalkDir(dirPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := strings.ToLower(d.Name())
			if path != dirPath && (name == ".git" || name == "node_modules" || name == ".next") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if scanned >= clamMaxFilesScanned {
			return filepath.SkipAll
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 || info.Size() > clamMaxFileBytes {
			return nil
		}
		scanned++
		ok, msg, sErr := c.scanFileStream(path)
		if sErr != nil {
			scanErr = sErr
			return filepath.SkipAll
		}
		if !ok {
			rel, rErr := filepath.Rel(dirPath, path)
			if rErr != nil {
				rel = path
			}
			infectedMsg = fmt.Sprintf("%s: %s", filepath.ToSlash(rel), msg)
			clean = false
			return filepath.SkipAll
		}
		return nil
	})

	if !clean {
		return false, infectedMsg, nil
	}
	if scanErr != nil {
		return true, fmt.Sprintf("clamd stream error (%v)", scanErr), scanErr
	}
	return true, fmt.Sprintf("OK (%d files streamed)", scanned), nil
}

func (c *ClamAVClient) scanFileStream(filePath string) (bool, string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return true, "unreadable", nil
	}
	defer f.Close()

	conn, err := net.DialTimeout(c.Network, c.Address, c.Timeout)
	if err != nil {
		return true, "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(c.Timeout))

	if _, err := conn.Write([]byte("zINSTREAM\x00")); err != nil {
		return true, "", err
	}

	buf := make([]byte, clamStreamChunkSize)
	lenBuf := make([]byte, 4)
	for {
		n, rErr := f.Read(buf)
		if n > 0 {
			binary.BigEndian.PutUint32(lenBuf, uint32(n))
			if _, wErr := conn.Write(lenBuf); wErr != nil {
				return true, "", wErr
			}
			if _, wErr := conn.Write(buf[:n]); wErr != nil {
				return true, "", wErr
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return true, "", rErr
		}
	}

	// Send zero-length terminator chunk
	if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil {
		return true, "", err
	}

	resp, err := bufio.NewReader(conn).ReadString('\x00')
	if err != nil && resp == "" {
		return true, "", err
	}
	resp = strings.TrimSpace(strings.TrimSuffix(resp, "\x00"))
	if strings.HasSuffix(resp, "FOUND") {
		return false, resp, nil
	}
	if strings.HasSuffix(resp, "ERROR") {
		return true, "", fmt.Errorf("clamd error: %s", resp)
	}
	return true, "OK", nil
}

package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"
)

func TestWave13TunnelCancelEgressDNSAndEnvDetect(t *testing.T) {
	// 1) Tunnel Forward context cancel while waiting for response
	hub := NewTunnelHub()
	hub.Register("cancel-tun", 1)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	r := httptest.NewRequest(http.MethodGet, "/wait", nil).WithContext(ctx)
	if !hub.Forward("cancel-tun", httptest.NewRecorder(), r, 5*time.Second) {
		t.Fatal("expected Forward true")
	}

	// 2) Egress policy with domain lookup (both non-existent and localhost)
	if goruntime.GOOS != "windows" {
		binDir := t.TempDir()
		dockerScript := "#!/bin/sh\nif [ \"$1\" = \"inspect\" ]; then echo '172.18.0.10'; exit 0; fi\nexit 0\n"
		sudoScript := "#!/bin/sh\nexit 0\n"
		_ = os.WriteFile(filepath.Join(binDir, "docker"), []byte(dockerScript), 0o755)
		_ = os.WriteFile(filepath.Join(binDir, "sudo"), []byte(sudoScript), 0o755)
		t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
		m := NewManager(Config{Enabled: true})
		_, _ = m.ApplyEgressPolicy(context.Background(), "cid-dns", "allowlist", []string{"localhost", "nonexistent.invalid.example"})
	}

	// 3) DetectEnvVars with Python os.getenv, Go os.Getenv, .env.example, and comments
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, ".env.example"), []byte("# comment\nFOO=bar\nOPTIONAL_KEY= # optional\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "app.py"), []byte("import os\nx = os.getenv('PY_KEY')\ny = os.environ.get('PY_OPT', 'def')\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\nimport \"os\"\nfunc main(){ _ = os.Getenv(\"GO_KEY\") }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "index.ts"), []byte("const k = process.env.NEXT_PUBLIC_API;\nconst s = process.env.SECRET_KEY || 'fallback';\n"), 0o644)
	vars := DetectEnvVars(ws)
	if len(vars) < 4 {
		t.Fatalf("expected >=4 detected env vars, got %+v", vars)
	}
}

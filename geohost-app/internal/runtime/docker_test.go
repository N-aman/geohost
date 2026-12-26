package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectProjectAndGenerateDockerfile(t *testing.T) {
	// 1. Vite static site
	viteDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(viteDir, "package.json"), []byte(`{"scripts":{"build":"vite build"},"devDependencies":{"vite":"^5.0.0"}}`), 0o644)
	det := DetectProject(viteDir)
	if det.Type != "static" || det.Framework != "vite" || det.OutputDir != "dist" {
		t.Fatalf("unexpected vite detection: %+v", det)
	}

	// 2. Express dynamic Node app
	nodeDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(nodeDir, "package.json"), []byte(`{"scripts":{"start":"node server.js"},"dependencies":{"express":"^4.19.0"}}`), 0o644)
	det = DetectProject(nodeDir)
	if det.Type != "dynamic" || det.Framework != "node" {
		t.Fatalf("unexpected node detection: %+v", det)
	}
	df, err := GenerateDockerfile(det, 3000, "")
	if err != nil || !strings.Contains(df, "USER 10001") {
		t.Fatalf("expected non-root Dockerfile, err=%v df=%s", err, df)
	}

	// 3. Python FastAPI app
	pyDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(pyDir, "requirements.txt"), []byte("fastapi\nuvicorn\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pyDir, "main.py"), []byte("app = None\n"), 0o644)
	det = DetectProject(pyDir)
	if det.Type != "dynamic" || det.Framework != "python" || !strings.Contains(det.StartCommand, "uvicorn") {
		t.Fatalf("unexpected python detection: %+v", det)
	}

	// 4. Go service
	goDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(goDir, "go.mod"), []byte("module example.com/app\n"), 0o644)
	det = DetectProject(goDir)
	if det.Type != "dynamic" || det.Framework != "go" {
		t.Fatalf("unexpected go detection: %+v", det)
	}

	// 5. Explicit Dockerfile
	dfDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dfDir, "Dockerfile"), []byte("FROM scratch\n"), 0o644)
	det = DetectProject(dfDir)
	if det.Type != "dynamic" || !det.HasDockerfile {
		t.Fatalf("unexpected dockerfile detection: %+v", det)
	}
}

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

	// 6. Next.js SSR dynamic app
	nextDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(nextDir, "package.json"), []byte(`{"scripts":{"build":"next build","start":"next start"},"dependencies":{"next":"^15.0.0","react":"^19.0.0"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(nextDir, "next.config.js"), []byte(`module.exports = { reactStrictMode: true };`), 0o644)
	det = DetectProject(nextDir)
	if det.Type != "dynamic" || det.Framework != "nextjs" || det.BuildCommand != "npm run build" || det.StartCommand != "npm run start" {
		t.Fatalf("unexpected nextjs detection: %+v", det)
	}
	df, err = GenerateDockerfile(det, 3000, "")
	if err != nil {
		t.Fatalf("unexpected error generating nextjs Dockerfile: %v", err)
	}
	if strings.Contains(df, "2>/dev/null") {
		t.Fatalf("generated Dockerfile must not swallow npm errors:\n%s", df)
	}
	for _, want := range []string{"npm ci --no-audit --no-fund", "NEXT_TELEMETRY_DISABLED=1", "HOSTNAME=0.0.0.0", "RUN npm run build", "USER 10001:10001", "COPY --chown=10001:10001"} {
		if !strings.Contains(df, want) {
			t.Fatalf("generated nextjs Dockerfile missing %q:\n%s", want, df)
		}
	}
	if strings.Contains(df, "chown -R app:app /app") {
		t.Fatalf("generated nextjs Dockerfile must not run slow recursive chown after npm install:\n%s", df)
	}
	dfBK, err := GenerateDockerfileWithBuildKit(det, 3000, "", true)
	if err != nil || !strings.Contains(dfBK, "--mount=type=cache,id=geohost-npm-default,target=/home/app/.npm") {
		t.Fatalf("expected BuildKit npm cache mount, err=%v df=%s", err, dfBK)
	}
	if strings.Contains(df, "--omit=dev") {
		t.Fatalf("nextjs build Dockerfile must include devDependencies:\n%s", df)
	}

	// 7. Next.js static export
	nextExportDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(nextExportDir, "package.json"), []byte(`{"scripts":{"build":"next build","start":"next start"},"dependencies":{"next":"^15.0.0"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(nextExportDir, "next.config.js"), []byte(`module.exports = { output: 'export' };`), 0o644)
	det = DetectProject(nextExportDir)
	if det.Type != "static" || det.Framework != "nextjs" || det.OutputDir != "out" {
		t.Fatalf("unexpected nextjs static export detection: %+v", det)
	}
}

func TestGVisorResolvConfAndStackDetection(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nested", "gvisor-resolv.conf")
	m := &Manager{cfg: Config{ResolvConfPath: p}}
	got, err := m.ensureGVisorResolvConf()
	if err != nil {
		t.Fatalf("ensureGVisorResolvConf failed: %v", err)
	}
	if got != p {
		t.Fatalf("expected %q, got %q", p, got)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("reading resolv.conf: %v", err)
	}
	if !strings.Contains(string(data), "nameserver 1.1.1.1") || !strings.Contains(string(data), "nameserver 8.8.8.8") {
		t.Fatalf("unexpected resolv.conf content: %q", string(data))
	}
	if usesInternalStackDNS(nil) {
		t.Fatalf("nil env should not detect internal stack DNS")
	}
	if usesInternalStackDNS(map[string]string{"DATABASE_URL": "postgres://u:p@db.example.com:5432/app"}) {
		t.Fatalf("external DB URL should not detect internal stack DNS")
	}
	if !usesInternalStackDNS(map[string]string{"DATABASE_URL": "postgres://geohost:pw@postgres:5432/app"}) {
		t.Fatalf("internal postgres URL should detect internal stack DNS")
	}
	if !usesInternalStackDNS(map[string]string{"REDIS_URL": "redis://:pw@redis:6379/0"}) {
		t.Fatalf("internal redis URL should detect internal stack DNS")
	}
}

func TestEnsureDefaultDockerignore(t *testing.T) {
	dir := t.TempDir()
	created, err := EnsureDefaultDockerignore(dir)
	if err != nil || !created {
		t.Fatalf("expected .dockerignore to be created, created=%v err=%v", created, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".dockerignore"))
	if err != nil {
		t.Fatalf("reading generated .dockerignore: %v", err)
	}
	for _, want := range []string{".git", "node_modules", ".env", "*.key"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("missing %q in generated .dockerignore:\n%s", want, string(data))
		}
	}
	// Existing repo .dockerignore must never be overwritten
	_ = os.WriteFile(filepath.Join(dir, ".dockerignore"), []byte("custom\n"), 0o644)
	created2, err := EnsureDefaultDockerignore(dir)
	if err != nil || created2 {
		t.Fatalf("expected existing .dockerignore to be preserved, created=%v err=%v", created2, err)
	}
}

// Package runtime manages isolated Docker/gVisor containers for dynamic web
// applications and ephemeral static-site builds with defense-in-depth flags.
package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"geohost/internal/cmdutil"
)

type Config struct {
	Enabled        bool
	Network        string // isolated bridge network (e.g. "geohost-apps")
	Runtime        string // "" (auto-detect runsc/runc), "runsc" (gVisor), "runc"
	MemoryMB       int64
	CPUs           string
	PIDsLimit      int64
	BuildTimeout   time.Duration
	ResolvConfPath string // persistent resolv.conf mounted :ro for runsc containers on user-defined bridges
}

type Capabilities struct {
	DockerAvailable   bool   `json:"docker_available"`
	GVisorAvailable   bool   `json:"gvisor_available"`
	BuildKitAvailable bool   `json:"buildkit_available"`
	ActiveRuntime     string `json:"active_runtime"`
}

type Manager struct {
	cfg  Config
	caps Capabilities
}

func NewManager(cfg Config) *Manager {
	if cfg.Network == "" {
		cfg.Network = "geohost-apps"
	}
	if cfg.MemoryMB <= 0 {
		cfg.MemoryMB = 256
	}
	if cfg.CPUs == "" {
		cfg.CPUs = "0.5"
	}
	if cfg.PIDsLimit <= 0 {
		cfg.PIDsLimit = 128
	}
	if cfg.BuildTimeout <= 0 {
		cfg.BuildTimeout = 5 * time.Minute
	}
	m := &Manager{cfg: cfg}
	m.RefreshCapabilities()
	return m
}

func (m *Manager) RefreshCapabilities() {
	m.caps = Capabilities{}
	if !m.cfg.Enabled {
		return
	}
	if _, err := exec.LookPath("docker"); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "info", "--format", "{{json .Runtimes}}").Output()
	if err != nil {
		return
	}
	m.caps.DockerAvailable = true
	if exec.CommandContext(ctx, "docker", "buildx", "version").Run() == nil {
		m.caps.BuildKitAvailable = true
	}
	var runtimes map[string]any
	if json.Unmarshal(out, &runtimes) == nil {
		if _, ok := runtimes["runsc"]; ok {
			m.caps.GVisorAvailable = true
		}
	}
	if m.cfg.Runtime != "" {
		m.caps.ActiveRuntime = m.cfg.Runtime
	} else if m.caps.GVisorAvailable {
		m.caps.ActiveRuntime = "runsc"
	} else {
		m.caps.ActiveRuntime = "runc"
	}
}

func (m *Manager) Capabilities() Capabilities {
	return m.caps
}

// EnsureNetwork creates an isolated bridge network with inter-container
// communication disabled so tenant apps cannot probe each other.
func (m *Manager) EnsureNetwork(ctx context.Context) error {
	if !m.caps.DockerAvailable {
		return fmt.Errorf("docker runtime is not available")
	}
	if err := exec.CommandContext(ctx, "docker", "network", "inspect", m.cfg.Network).Run(); err == nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, "docker", "network", "create",
		"--driver", "bridge",
		"--opt", "com.docker.network.bridge.enable_icc=false",
		m.cfg.Network,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("creating isolated network %q: %s", m.cfg.Network, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// DetectedProject describes auto-detected framework / runtime details.
type DetectedProject struct {
	Type          string // "static" | "dynamic"
	Framework     string // "html" | "vite" | "react" | "nextjs" | "astro" | "node" | "python" | "go" | "dockerfile"
	BuildCommand  string
	OutputDir     string
	StartCommand  string
	ContainerPort int
	HasDockerfile bool
}

// DetectProject inspects sourceDir and recommends build/runtime settings.
func DetectProject(sourceDir string) DetectedProject {
	res := DetectedProject{
		Type:          "static",
		Framework:     "html",
		ContainerPort: 3000,
	}

	if fileExists(filepath.Join(sourceDir, "Dockerfile")) {
		res.Type = "dynamic"
		res.Framework = "dockerfile"
		res.HasDockerfile = true
		return res
	}

	pkgPath := filepath.Join(sourceDir, "package.json")
	if data, err := os.ReadFile(pkgPath); err == nil {
		var pkg struct {
			Scripts      map[string]string `json:"scripts"`
			Dependencies map[string]string `json:"dependencies"`
			DevDeps      map[string]string `json:"devDependencies"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			hasDep := func(name string) bool {
				_, ok1 := pkg.Dependencies[name]
				_, ok2 := pkg.DevDeps[name]
				return ok1 || ok2
			}
			_, hasBuild := pkg.Scripts["build"]
			_, hasStart := pkg.Scripts["start"]

			switch {
			case hasDep("vite") && hasBuild:
				res.Type = "static"
				res.Framework = "vite"
				res.BuildCommand = "npm run build"
				res.OutputDir = "dist"
				return res
			case hasDep("astro") && hasBuild:
				res.Type = "static"
				res.Framework = "astro"
				res.BuildCommand = "npm run build"
				res.OutputDir = "dist"
				return res
			case hasDep("react-scripts") && hasBuild:
				res.Type = "static"
				res.Framework = "react"
				res.BuildCommand = "npm run build"
				res.OutputDir = "build"
				return res
			case hasDep("next") && hasBuild:
				if isNextStaticExport(sourceDir) || !hasStart {
					res.Type = "static"
					res.Framework = "nextjs"
					res.BuildCommand = "npm run build"
					res.OutputDir = "out"
					return res
				}
				res.Type = "dynamic"
				res.Framework = "nextjs"
				res.BuildCommand = "npm run build"
				res.StartCommand = "npm run start"
				res.ContainerPort = 3000
				return res
			case hasStart && (hasDep("express") || hasDep("fastify") || hasDep("koa") || hasDep("hono") || hasDep("@nestjs/core") || hasDep("socket.io")):
				res.Type = "dynamic"
				res.Framework = "node"
				res.StartCommand = "npm run start"
				res.ContainerPort = 3000
				return res
			case hasBuild:
				res.Type = "static"
				res.Framework = "node-static"
				res.BuildCommand = "npm run build"
				res.OutputDir = "dist"
				return res
			case hasStart:
				res.Type = "dynamic"
				res.Framework = "node"
				res.StartCommand = "npm run start"
				res.ContainerPort = 3000
				return res
			}
		}
	}

	if fileExists(filepath.Join(sourceDir, "requirements.txt")) {
		res.Type = "dynamic"
		res.Framework = "python"
		res.ContainerPort = 8000
		if fileExists(filepath.Join(sourceDir, "main.py")) {
			res.StartCommand = "uvicorn main:app --host 0.0.0.0 --port 8000"
		} else {
			res.StartCommand = "python app.py"
		}
		return res
	}

	if fileExists(filepath.Join(sourceDir, "go.mod")) {
		res.Type = "dynamic"
		res.Framework = "go"
		res.ContainerPort = 8080
		return res
	}

	return res
}

// GenerateDockerfile synthesizes a minimal, non-root hardened Dockerfile for
// supported runtimes when a repository doesn't provide one.
func GenerateDockerfile(detected DetectedProject, port int, startCmd string) (string, error) {
	return GenerateDockerfileWithBuildKit(detected, port, startCmd, false)
}

// GenerateDockerfileWithBuildKit synthesizes a hardened Dockerfile, optionally
// adding BuildKit cache mounts for dramatically faster repeat dependency installs.
func GenerateDockerfileWithBuildKit(detected DetectedProject, port int, startCmd string, useBuildKit bool) (string, error) {
	return GenerateDockerfileForProject(detected, port, startCmd, useBuildKit, 0)
}

// GenerateDockerfileForProject synthesizes a hardened Dockerfile with per-project
// namespaced BuildKit cache mounts so tenants can never poison each other's package cache.
func GenerateDockerfileForProject(detected DetectedProject, port int, startCmd string, useBuildKit bool, projectID int64) (string, error) {
	cacheSuffix := "default"
	if projectID > 0 {
		cacheSuffix = fmt.Sprintf("p%d", projectID)
	}
	if port <= 0 || port > 65535 {
		port = detected.ContainerPort
	}
	if port <= 0 {
		port = 3000
	}
	if startCmd == "" {
		startCmd = detected.StartCommand
	}

	switch detected.Framework {
	case "node", "nextjs":
		if startCmd == "" {
			startCmd = "npm start"
		}
		cacheMount := ""
		if useBuildKit {
			cacheMount = fmt.Sprintf("--mount=type=cache,id=geohost-npm-%s,target=/home/app/.npm,uid=10001,gid=10001 ", cacheSuffix)
		}
		installStep := fmt.Sprintf("RUN %sif [ -f package-lock.json ]; then npm ci --omit=dev --no-audit --no-fund || npm install --omit=dev --no-audit --no-fund; else npm install --omit=dev --no-audit --no-fund; fi", cacheMount)
		buildStep := ""
		extraEnv := ""
		if detected.BuildCommand != "" {
			// Include devDependencies during build (TypeScript, Tailwind, PostCSS, etc.)
			installStep = fmt.Sprintf("RUN %sif [ -f package-lock.json ]; then npm ci --no-audit --no-fund || npm install --no-audit --no-fund; else npm install --no-audit --no-fund; fi", cacheMount)
			buildStep = "RUN " + detected.BuildCommand + "\n"
		}
		if detected.Framework == "nextjs" {
			extraEnv = "ENV NEXT_TELEMETRY_DISABLED=1\nENV HOSTNAME=0.0.0.0\n"
		}
		return fmt.Sprintf(`FROM node:20-alpine
RUN addgroup -S app && adduser -S app -G app -u 10001 && mkdir -p /app /home/app && chown -R 10001:10001 /app /home/app
WORKDIR /app
ENV HOME=/home/app
USER 10001:10001
COPY --chown=10001:10001 package*.json ./
%s
COPY --chown=10001:10001 . .
%s%sENV PORT=%d
ENV NODE_ENV=production
EXPOSE %d
CMD ["sh", "-c", %q]
`, installStep, extraEnv, buildStep, port, port, startCmd), nil

	case "python":
		if startCmd == "" {
			startCmd = "python app.py"
		}
		pipCache := ""
		pipFlag := "--no-cache-dir "
		if useBuildKit {
			pipCache = fmt.Sprintf("--mount=type=cache,id=geohost-pip-%s,target=/root/.cache/pip ", cacheSuffix)
			pipFlag = ""
		}
		return fmt.Sprintf(`FROM python:3.12-slim
WORKDIR /app
COPY requirements.txt ./
RUN %spip install %s-r requirements.txt
COPY . .
RUN adduser --system --uid 10001 --no-create-home app && chown -R app /app
USER 10001
ENV PORT=%d
ENV PYTHONUNBUFFERED=1
EXPOSE %d
CMD ["sh", "-c", %q]
`, pipCache, pipFlag, port, port, startCmd), nil

	case "go":
		goCache := ""
		if useBuildKit {
			goCache = fmt.Sprintf("--mount=type=cache,id=geohost-gomod-%s,target=/go/pkg/mod ", cacheSuffix)
		}
		return fmt.Sprintf(`FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod go.sum* ./
RUN %sgo mod download
COPY . .
RUN %sCGO_ENABLED=0 go build -ldflags="-s -w" -o /out/server .

FROM alpine:3.20
RUN adduser -S app -u 10001
COPY --from=builder /out/server /server
USER 10001
ENV PORT=%d
EXPOSE %d
CMD ["/server"]
`, goCache, goCache, port, port), nil

	default:
		return "", fmt.Errorf("cannot auto-generate Dockerfile for framework %q; please include a Dockerfile", detected.Framework)
	}
}

type BuildAndRunOptions struct {
	ProjectID     int64
	DeploymentID  int64
	SourceDir     string
	ContainerPort int
	HostPort      int
	EnvVars       map[string]string
	ExtraHosts    map[string]string // private stack alias -> IP (e.g. "postgres": "172.19.0.2")
	StartCommand  string
	LogFn         func(line string)
}

const defaultDockerignore = `.git
.gitignore
node_modules
.next
dist
build
out
coverage
tests
__tests__
.env
.env.local
.env.*.local
*.pem
*.key
*.log
.DS_Store
`

// EnsureDefaultDockerignore writes a hardened .dockerignore when a repository
// does not provide one, preventing .git, node_modules, and local .env secrets
// from being copied into container image layers during COPY . .
func EnsureDefaultDockerignore(sourceDir string) (bool, error) {
	p := filepath.Join(sourceDir, ".dockerignore")
	if _, err := os.Stat(p); err == nil {
		return false, nil
	}
	if err := os.WriteFile(p, []byte(defaultDockerignore), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// BuildImage builds a Docker image for a dynamic project with build timeouts and log streaming.
func (m *Manager) BuildImage(ctx context.Context, imageTag, sourceDir string, logFn func(string)) error {
	if !m.caps.DockerAvailable {
		return fmt.Errorf("docker is not available on this host")
	}
	if created, err := EnsureDefaultDockerignore(sourceDir); err == nil && created && logFn != nil {
		logFn("Generated hardened .dockerignore (excludes .git, node_modules, .env*, *.key/*.pem)\n")
	}
	bctx, cancel := context.WithTimeout(ctx, m.cfg.BuildTimeout)
	defer cancel()

	cmd := exec.CommandContext(bctx, "docker", "build", "--pull=false", "--tag", imageTag, "--", sourceDir)
	if m.caps.BuildKitAvailable {
		cmd.Env = append(os.Environ(), "DOCKER_BUILDKIT=1")
	}
	return runStreaming(cmd, logFn)
}

// RunContainer launches a hardened dynamic app container bound strictly to
// 127.0.0.1:<HostPort>:<ContainerPort> with dropped capabilities, PIDs cap,
// memory/CPU caps, no-new-privileges, and isolated networking.
func (m *Manager) RunContainer(ctx context.Context, imageTag string, opts BuildAndRunOptions) (string, error) {
	if !m.caps.DockerAvailable {
		return "", fmt.Errorf("docker is not available on this host")
	}
	if err := m.EnsureNetwork(ctx); err != nil {
		return "", err
	}

	containerName := fmt.Sprintf("geohost-app-%d-%d", opts.ProjectID, opts.DeploymentID)

	// Write env vars to a 0600 temp file so secrets never appear in `ps aux`
	envFilePath := ""
	if len(opts.EnvVars) > 0 {
		f, err := os.CreateTemp("", "geohost-env-*.env")
		if err != nil {
			return "", fmt.Errorf("creating env file: %w", err)
		}
		envFilePath = f.Name()
		_ = os.Chmod(envFilePath, 0o600)
		var buf strings.Builder
		for k, v := range opts.EnvVars {
			// Strip newlines to prevent env-file injection
			cleanV := strings.ReplaceAll(strings.ReplaceAll(v, "\r", ""), "\n", "")
			buf.WriteString(k + "=" + cleanV + "\n")
		}
		_, _ = f.WriteString(buf.String())
		_ = f.Close()
		defer os.Remove(envFilePath)
	}

	args := []string{
		"run", "-d",
		"--name", containerName,
		"--restart", "unless-stopped",
		"--network", m.cfg.Network,
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true",
		"--pids-limit", strconv.FormatInt(m.cfg.PIDsLimit, 10),
		"--memory", fmt.Sprintf("%dm", m.cfg.MemoryMB),
		"--memory-swap", fmt.Sprintf("%dm", m.cfg.MemoryMB),
		"--cpus", m.cfg.CPUs,
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=64m",
		"--publish", fmt.Sprintf("127.0.0.1:%d:%d", opts.HostPort, opts.ContainerPort),
		"--label", fmt.Sprintf("geohost.project_id=%d", opts.ProjectID),
		"--label", fmt.Sprintf("geohost.deployment_id=%d", opts.DeploymentID),
	}
	for alias, ip := range opts.ExtraHosts {
		cleanAlias := strings.TrimSpace(alias)
		cleanIP := strings.TrimSpace(ip)
		if cleanAlias != "" && net.ParseIP(cleanIP) != nil {
			args = append(args, "--add-host", cleanAlias+":"+cleanIP)
		}
	}
	if m.caps.ActiveRuntime == "runsc" {
		args = append(args, "--runtime", "runsc")
		// gVisor's userspace netstack does not execute Docker's 127.0.0.11 loopback
		// DNAT rules on user-defined bridge networks, causing all outbound DNS lookups
		// to hang. Mount a read-only public resolv.conf; co-located stack sidecars
		// (postgres/redis) are resolved via --add-host static IP entries above.
		if len(opts.ExtraHosts) > 0 || !usesInternalStackDNS(opts.EnvVars) {
			if resolvPath, err := m.ensureGVisorResolvConf(); err == nil {
				args = append(args, "--volume", resolvPath+":/etc/resolv.conf:ro")
			}
		}
	}
	if envFilePath != "" {
		args = append(args, "--env-file", envFilePath)
	}
	args = append(args, imageTag)

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("starting container: %s (%w)", strings.TrimSpace(stderr.String()), err)
	}
	containerID := strings.TrimSpace(stdout.String())
	if len(containerID) > 12 {
		containerID = containerID[:12]
	}
	return containerID, nil
}

// WaitHealthy probes 127.0.0.1:<port> until the dynamic app accepts HTTP or TCP connections.
func WaitHealthy(ctx context.Context, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	addr := fmt.Sprintf("127.0.0.1:%d", port)

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		conn, err := net.DialTimeout("tcp", addr, 1*time.Second)
		if err == nil {
			_ = conn.Close()
			resp, httpErr := client.Get("http://" + addr + "/")
			if httpErr == nil {
				_ = resp.Body.Close()
				return nil
			}
			// Docker's userspace proxy accepts TCP immediately before the app inside
			// gVisor (runsc) is actually listening, responding with EOF or reset.
			// Keep polling on transient EOF/reset instead of declaring healthy too early.
			errStr := strings.ToLower(httpErr.Error())
			if strings.Contains(errStr, "eof") || strings.Contains(errStr, "connection reset") || strings.Contains(errStr, "connection refused") {
				time.Sleep(250 * time.Millisecond)
				continue
			}
			// Non-reset error (e.g. non-HTTP TCP protocol) counts as alive once TCP responds.
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("container on port %d did not become healthy within %s", port, timeout)
}

// StopAndRemove forcefully stops and removes a container by ID or name.
func (m *Manager) StopAndRemove(ctx context.Context, containerID string) error {
	if !m.caps.DockerAvailable || strings.TrimSpace(containerID) == "" {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := cmdutil.RunCaptured(cctx, "docker", "rm", "-f", containerID)
	return err
}

// IsContainerNotFound reports whether a Docker error indicates the container no longer exists.
func IsContainerNotFound(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "no such container") || strings.Contains(s, "no such object")
}

// StartContainer starts a stopped container.
func (m *Manager) StartContainer(ctx context.Context, containerID string) error {
	if !m.caps.DockerAvailable || strings.TrimSpace(containerID) == "" {
		return fmt.Errorf("container not available")
	}
	_, err := cmdutil.RunCaptured(ctx, "docker", "start", containerID)
	return err
}

// StopContainer stops a running container without removing it.
func (m *Manager) StopContainer(ctx context.Context, containerID string) error {
	if !m.caps.DockerAvailable || strings.TrimSpace(containerID) == "" {
		return nil
	}
	_, err := cmdutil.RunCaptured(ctx, "docker", "stop", "-t", "5", containerID)
	return err
}

// PauseContainer freezes container CPU execution via Linux cgroups while keeping RAM intact (<1ms wake).
func (m *Manager) PauseContainer(ctx context.Context, containerID string) error {
	if !m.caps.DockerAvailable || strings.TrimSpace(containerID) == "" {
		return fmt.Errorf("container not available")
	}
	_, err := cmdutil.RunCaptured(ctx, "docker", "pause", containerID)
	return err
}

// UnpauseContainer resumes a frozen container instantaneously.
func (m *Manager) UnpauseContainer(ctx context.Context, containerID string) error {
	if !m.caps.DockerAvailable || strings.TrimSpace(containerID) == "" {
		return fmt.Errorf("container not available")
	}
	_, err := cmdutil.RunCaptured(ctx, "docker", "unpause", containerID)
	return err
}

// RestartContainer restarts a dynamic app container.
func (m *Manager) RestartContainer(ctx context.Context, containerID string) error {
	if !m.caps.DockerAvailable || strings.TrimSpace(containerID) == "" {
		return fmt.Errorf("container not available")
	}
	_, err := cmdutil.RunCaptured(ctx, "docker", "restart", "-t", "5", containerID)
	return err
}

// ContainerLogs returns the last N lines of stdout/stderr from a running container.
func (m *Manager) ContainerLogs(ctx context.Context, containerID string, tail int) (string, error) {
	if !m.caps.DockerAvailable || strings.TrimSpace(containerID) == "" {
		return "", fmt.Errorf("container runtime not available")
	}
	if tail <= 0 || tail > 1000 {
		tail = 200
	}
	out, err := exec.CommandContext(ctx, "docker", "logs", "--tail", strconv.Itoa(tail), "--timestamps", containerID).CombinedOutput()
	if err != nil && len(out) == 0 {
		return "", err
	}
	return string(out), nil
}

// RunStaticBuild runs a static frontend build inside an isolated Node 20 container
// and returns the output directory path (still subject to SafetyScanner before serving!).
// When cacheDir is provided, it is mounted at /root/.npm so repeat builds skip redundant downloads.
func (m *Manager) RunStaticBuild(ctx context.Context, sourceDir, installCmd, buildCmd, outputDir, cacheDir string, envVars map[string]string, logFn func(string)) (string, error) {
	if !m.caps.DockerAvailable {
		return "", fmt.Errorf("docker is required to execute untrusted build commands safely")
	}
	if installCmd == "" {
		installCmd = "if [ -f package-lock.json ]; then npm ci --no-audit --no-fund || npm install --no-audit --no-fund; else npm install --no-audit --no-fund; fi"
	}
	if buildCmd == "" {
		buildCmd = "npm run build"
	}
	if outputDir == "" {
		outputDir = "dist"
	}

	bctx, cancel := context.WithTimeout(ctx, m.cfg.BuildTimeout)
	defer cancel()

	script := fmt.Sprintf("set -e\ncd /workspace\n%s\n%s\n", installCmd, buildCmd)
	args := []string{
		"run", "--rm",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges:true",
		"--pids-limit", "256",
		"--memory", "768m",
		"--cpus", "1.0",
		"--volume", sourceDir + ":/workspace",
		"--workdir", "/workspace",
	}
	if cacheDir != "" {
		args = append(args, "--volume", cacheDir+":/root/.npm")
	}
	if m.caps.ActiveRuntime == "runsc" {
		args = append(args, "--runtime", "runsc")
	}
	if len(envVars) > 0 {
		f, err := os.CreateTemp("", "geohost-build-env-*.env")
		if err == nil {
			_ = os.Chmod(f.Name(), 0o600)
			for k, v := range envVars {
				cleanV := strings.ReplaceAll(strings.ReplaceAll(v, "\r", ""), "\n", "")
				_, _ = f.WriteString(k + "=" + cleanV + "\n")
			}
			_ = f.Close()
			defer os.Remove(f.Name())
			args = append(args, "--env-file", f.Name())
		}
	}
	args = append(args, "node:20-alpine", "sh", "-c", script)

	cmd := exec.CommandContext(bctx, "docker", args...)
	if err := runStreaming(cmd, logFn); err != nil {
		return "", fmt.Errorf("static build failed: %w", err)
	}

	// Verify output directory stays inside sourceDir
	cleanOut := filepath.Clean(outputDir)
	if strings.HasPrefix(cleanOut, "..") || filepath.IsAbs(cleanOut) {
		return "", fmt.Errorf("invalid output directory %q", outputDir)
	}
	outAbs := filepath.Join(sourceDir, cleanOut)
	if info, err := os.Stat(outAbs); err != nil || !info.IsDir() {
		return "", fmt.Errorf("build output directory %q was not produced", outputDir)
	}
	return outAbs, nil
}

type logWriter struct {
	fn func(string)
}

func (lw logWriter) Write(p []byte) (int, error) {
	if lw.fn != nil {
		lw.fn(string(p))
	}
	return len(p), nil
}

func runStreaming(cmd *exec.Cmd, logFn func(string)) error {
	w := logWriter{fn: logFn}
	cmd.Stdout = w
	cmd.Stderr = w
	return cmd.Run()
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func usesInternalStackDNS(envVars map[string]string) bool {
	if len(envVars) == 0 {
		return false
	}
	return strings.Contains(envVars["DATABASE_URL"], "@postgres:") ||
		strings.Contains(envVars["REDIS_URL"], "@redis:")
}

func (m *Manager) ensureGVisorResolvConf() (string, error) {
	path := strings.TrimSpace(m.cfg.ResolvConfPath)
	if path == "" {
		path = filepath.Join(os.TempDir(), "geohost-gvisor-resolv.conf")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	content := []byte("nameserver 1.1.1.1\nnameserver 8.8.8.8\noptions ndots:0\n")
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, content) {
		_ = os.Chmod(path, 0o644)
		return path, nil
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func isNextStaticExport(dir string) bool {
	for _, cfg := range []string{"next.config.js", "next.config.mjs", "next.config.ts", "next.config.cjs"} {
		data, err := os.ReadFile(filepath.Join(dir, cfg))
		if err != nil {
			continue
		}
		s := strings.ToLower(string(data))
		if strings.Contains(s, "'export'") || strings.Contains(s, `"export"`) {
			if strings.Contains(s, "output") {
				return true
			}
		}
	}
	return false
}

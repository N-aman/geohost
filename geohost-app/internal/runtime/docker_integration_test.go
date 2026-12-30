//go:build docker_integration

package runtime

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestDockerContainerBuildRunProbeAndStop(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	srcDir := t.TempDir()
	srvBin := filepath.Join(srcDir, "app")
	srvGo := filepath.Join(srcDir, "main.go")
	code := `package main
import ("fmt"; "net/http"; "os")
func main() {
	port := os.Getenv("PORT"); if port == "" { port = "3000" }
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "geohost-docker-ok")
	})
	_ = http.ListenAndServe(":"+port, nil)
}`
	if err := os.WriteFile(srvGo, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", srvBin, srvGo)
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build fixture app: %v\n%s", err, out)
	}
	dockerfile := "FROM scratch\nCOPY app /app\nUSER 10001:10001\nEXPOSE 3000\nENTRYPOINT [\"/app\"]\n"
	if err := os.WriteFile(filepath.Join(srcDir, "Dockerfile"), []byte(dockerfile), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(Config{
		Enabled:      true,
		Network:      "geohost-it-net",
		Runtime:      "runc",
		MemoryMB:     128,
		CPUs:         "0.5",
		PIDsLimit:    64,
		BuildTimeout: 90 * time.Second,
	})
	caps := mgr.Capabilities()
	if !caps.DockerAvailable {
		t.Fatalf("expected DockerAvailable=true, got %+v", caps)
	}

	imgTag := "geohost-it-fixture:test"
	defer func() {
		_ = exec.Command("docker", "rmi", "-f", imgTag).Run()
		_ = exec.Command("docker", "network", "rm", "geohost-it-net").Run()
	}()

	if err := mgr.BuildImage(ctx, imgTag, srcDir, nil); err != nil {
		t.Fatalf("BuildImage: %v", err)
	}
	hostPort := freeTCPPort(t)
	cid, err := mgr.RunContainer(ctx, imgTag, BuildAndRunOptions{
		ProjectID:     9999,
		DeploymentID:  1,
		SourceDir:     srcDir,
		ContainerPort: 3000,
		HostPort:      hostPort,
		EnvVars:       map[string]string{"PORT": "3000"},
	})
	if err != nil {
		t.Fatalf("RunContainer: %v", err)
	}
	defer func() { _ = mgr.StopAndRemove(context.Background(), cid) }()

	url := fmt.Sprintf("http://127.0.0.1:%d/", hostPort)
	var body string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				body = string(b)
				break
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	if body != "geohost-docker-ok" {
		t.Fatalf("unexpected container response from %s: %q", url, body)
	}

	inspOut, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.Config.User}}|{{.HostConfig.PidsLimit}}|{{.HostConfig.ReadonlyRootfs}}", cid).Output()
	if err != nil {
		t.Fatalf("docker inspect: %v", err)
	}
	line := strings.TrimSpace(string(inspOut))
	if !strings.HasPrefix(line, "10001") {
		t.Fatalf("expected non-root UID 10001, got %q", line)
	}
	t.Logf("container verified: id=%s port=%d inspect=%s", cid[:12], hostPort, line)
}

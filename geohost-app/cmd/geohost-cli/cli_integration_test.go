package main

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackTarGzExcludesSecretsAndDeps(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>ok</h1>"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=nope"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, ".env.example"), []byte("SECRET=changeme"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("git"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "node_modules", "pkg"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "node_modules", "pkg", "index.js"), []byte("js"), 0o644)

	raw, err := packTarGz(dir)
	if err != nil {
		t.Fatalf("packTarGz: %v", err)
	}
	gr, err := gzip.NewReader(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	seen := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		seen[hdr.Name] = true
	}
	if !seen["index.html"] || !seen[".env.example"] {
		t.Fatalf("missing expected files: %+v", seen)
	}
	for _, forbidden := range []string{".env", ".git/config", "node_modules/pkg/index.js"} {
		if seen[forbidden] {
			t.Fatalf("archive leaked forbidden file %q: %+v", forbidden, seen)
		}
	}
}

func TestCLIBinaryAgainstMockAPI(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "geohost-cli")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build geohost-cli: %v\n%s", err, out)
	}

	var gotDeploy, gotAuth bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh_live_testtoken" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		gotAuth = true
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects":
			_, _ = w.Write([]byte(`[{"id":1,"subdomain":"demo","status":"approved"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/deploy/archive":
			gotDeploy = true
			_, _ = w.Write([]byte(`{"project_id":1,"subdomain":"demo","status":"pending"}`))
		case r.URL.Path == "/api/v1/projects/1/env":
			_, _ = w.Write([]byte(`{"ok":true,"keys":["FOO"]}`))
		case r.URL.Path == "/api/v1/projects/1/env/FOO":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.URL.Path == "/api/v1/projects/1/systems":
			_, _ = w.Write([]byte(`{"breaker":{"state":"closed"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	siteDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(siteDir, "index.html"), []byte("<!doctype html><h1>CLI</h1>"), 0o644)

	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "GEOHOST_URL="+srv.URL, "GEOHOST_TOKEN=gh_live_testtoken")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cli %v failed: %v\n%s", args, err, out)
		}
		return string(out)
	}

	if out := run("list"); !strings.Contains(out, "demo") {
		t.Fatalf("unexpected list output: %s", out)
	}
	_ = run("deploy", siteDir, "--subdomain", "demo", "--type", "static")
	_ = run("env", "list", "1")
	_ = run("env", "set", "1", "FOO=bar")
	_ = run("env", "rm", "1", "FOO")
	_ = run("breaker", "status", "1")

	if !gotAuth || !gotDeploy {
		t.Fatalf("expected auth=%v deploy=%v", gotAuth, gotDeploy)
	}
}

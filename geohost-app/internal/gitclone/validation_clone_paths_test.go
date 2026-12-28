package gitclone

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGitcloneValidationEdgeCases(t *testing.T) {
	if !IsBlockedIP(nil) {
		t.Fatal("expected nil IP blocked")
	}

	badURLs := []string{
		"",
		"https://github.com/a\nb",
		"https://github.com/a b",
		"https://",
		"https://app.localhost/repo",
		"https://svc.internal/repo",
		"https://github.com",
		"https://github.com/",
		"://bad-syntax",
	}
	for _, u := range badURLs {
		if _, err := ValidateGitURL(u); err == nil {
			t.Errorf("expected ValidateGitURL(%q) error", u)
		}
	}

	badBranches := []string{"main/", "a//b", "a\\b", "bad*glob"}
	for _, b := range badBranches {
		if err := ValidateBranch(b); err == nil {
			t.Errorf("expected ValidateBranch(%q) error", b)
		}
	}

	ctx := context.Background()
	if err := VerifyPublicHost(ctx, "8.8.8.8"); err != nil {
		t.Fatalf("expected 8.8.8.8 allowed, got %v", err)
	}
	if err := VerifyPublicHost(ctx, "127.0.0.1"); err == nil {
		t.Fatal("expected 127.0.0.1 blocked")
	}
	if err := VerifyPublicHost(ctx, "localhost"); err == nil {
		t.Fatal("expected localhost blocked")
	}
	if err := VerifyPublicHost(ctx, "does-not-exist.invalid.example"); err == nil {
		t.Fatal("expected DNS failure for invalid domain")
	}
}

func TestReadHeadCommitAndClonePaths(t *testing.T) {
	_ = GitAvailable()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Non-git dir returns empty SHA/msg
	if sha, msg := readHeadCommit(ctx, t.TempDir()); sha != "" || msg != "" {
		t.Fatalf("expected empty commit info, got sha=%q msg=%q", sha, msg)
	}

	// Real local temp git repo to exercise readHeadCommit truncation logic
	if GitAvailable() {
		repo := t.TempDir()
		longMsg := strings.Repeat("commit-subject-", 15)
		run := func(args ...string) {
			t.Helper()
			cmd := exec.CommandContext(ctx, "git", args...)
			cmd.Dir = repo
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com",
				"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com",
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v failed: %v (%s)", args, err, out)
			}
		}
		run("init")
		_ = os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi"), 0o644)
		run("add", "README.md")
		run("commit", "-m", longMsg)
		sha, msg := readHeadCommit(ctx, repo)
		if len(sha) != 12 {
			t.Fatalf("expected 12-char short SHA, got %q", sha)
		}
		if len(msg) != 140 {
			t.Fatalf("expected 140-char truncated subject, got len=%d", len(msg))
		}
	}

	// Clone rejection paths
	dest := filepath.Join(t.TempDir(), "out")
	if _, err := Clone(ctx, Options{RepoURL: "http://github.com/a/b", DestDir: dest}); err == nil {
		t.Fatal("expected http scheme rejected")
	}
	if _, err := Clone(ctx, Options{RepoURL: "https://github.com/a/b", Branch: "--bad", DestDir: dest}); err == nil {
		t.Fatal("expected bad branch rejected")
	}
	if _, err := Clone(ctx, Options{RepoURL: "https://localhost/a/b", DestDir: dest}); err == nil {
		t.Fatal("expected localhost SSRF rejected")
	}
	// SSRF DNS check path
	if _, err := Clone(ctx, Options{RepoURL: "https://no-such-host.invalid.example/a/b", DestDir: dest}); err == nil {
		t.Fatal("expected DNS SSRF error")
	}
	// SkipDNSCheck with github.com exercises AuthToken header + redaction on failure
	if GitAvailable() {
		tok := "gho_supersecret_token_value"
		_, err := Clone(ctx, Options{
			RepoURL:      "https://github.com/invalid-owner-xyz-geohost/missing-repo-xyz.git",
			DestDir:      filepath.Join(t.TempDir(), "clonefail"),
			AuthToken:    tok,
			SkipDNSCheck: true,
			Timeout:      5 * time.Second,
		})
		if err != nil && strings.Contains(err.Error(), tok) {
			t.Fatalf("auth token leaked in error: %v", err)
		}
	}
}

package gitclone

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFinalizeClonedRepoSecurityAndLimits(t *testing.T) {
	// 1) Normal repo with real local git commit metadata
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>ok</h1>"), 0o644)
	_ = exec.Command("git", "-C", dir, "init").Run()
	_ = exec.Command("git", "-C", dir, "config", "user.email", "t@example.com").Run()
	_ = exec.Command("git", "-C", dir, "config", "user.name", "T").Run()
	_ = exec.Command("git", "-C", dir, "add", ".").Run()
	_ = exec.Command("git", "-C", dir, "commit", "-m", "init commit").Run()

	res, err := finalizeClonedRepo(context.Background(), dir, 1024*1024)
	if err != nil || res.FileCount != 1 {
		t.Fatalf("finalizeClonedRepo failed: res=%+v err=%v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); !os.IsNotExist(err) {
		t.Fatal("expected .git stripped after finalize")
	}

	// 2) Size cap exceeded
	bigDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(bigDir, "big.bin"), make([]byte, 200), 0o644)
	if _, err := finalizeClonedRepo(context.Background(), bigDir, 50); err == nil {
		t.Fatal("expected size cap rejection")
	}

	// 3) Symlink rejected
	symDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(symDir, "a.txt"), []byte("hi"), 0o644)
	if err := os.Symlink(filepath.Join(symDir, "a.txt"), filepath.Join(symDir, "link")); err == nil {
		if _, err := finalizeClonedRepo(context.Background(), symDir, 1024); err == nil {
			t.Fatal("expected symlink rejection")
		}
	}
}

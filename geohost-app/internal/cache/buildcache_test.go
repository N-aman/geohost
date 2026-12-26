package cache

import (
	"os"
	"path/filepath"
	"testing"
)

func TestComputeLockfileKeyAndBuildCacheHit(t *testing.T) {
	src := t.TempDir()
	_ = os.WriteFile(filepath.Join(src, "package-lock.json"), []byte(`{"name":"demo","lockfileVersion":3}`), 0o644)

	key1, ok := ComputeLockfileKey(src)
	if !ok || key1.Ecosystem != "node" || key1.Lockfile != "package-lock.json" {
		t.Fatalf("unexpected cache key: %+v ok=%v", key1, ok)
	}

	bc := NewBuildCache(t.TempDir(), 1024*1024)
	dir, hit1 := bc.DirFor(key1)
	if hit1 {
		t.Fatal("expected initial cache miss")
	}
	_ = os.WriteFile(filepath.Join(dir, "marker"), []byte("cached"), 0o644)

	_, hit2 := bc.DirFor(key1)
	if !hit2 {
		t.Fatal("expected second lookup to be a cache hit")
	}

	// Mutating lockfile must change hash
	_ = os.WriteFile(filepath.Join(src, "package-lock.json"), []byte(`{"name":"demo-v2","lockfileVersion":3}`), 0o644)
	key2, _ := ComputeLockfileKey(src)
	if key1.Hash == key2.Hash {
		t.Fatal("expected lockfile change to invalidate hash")
	}
}

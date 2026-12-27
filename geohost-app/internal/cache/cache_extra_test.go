package cache

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLRUCacheEvictionExpiryAndBuildCache(t *testing.T) {
	c := NewLRUCache(2)
	c.Set("a", 1, time.Hour)
	c.Set("b", 2, time.Hour)
	// Touch "a" so "b" becomes LRU
	if v, ok := c.Get("a"); !ok || v.(int) != 1 {
		t.Fatalf("expected a=1")
	}
	c.Set("c", 3, time.Hour)
	if _, ok := c.Get("b"); ok {
		t.Fatalf("expected LRU entry b evicted")
	}
	// TTL expiry
	c.Set("exp", 9, 20*time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	if _, ok := c.Get("exp"); ok {
		t.Fatalf("expected expired entry removed")
	}

	// BuildCache lockfile hashing + hit/miss + prune
	src := t.TempDir()
	_ = os.WriteFile(filepath.Join(src, "package-lock.json"), []byte(`{"name":"demo"}`), 0o644)
	key, ok := ComputeLockfileKey(src)
	if !ok || key.Ecosystem != "node" || key.String() == "" {
		t.Fatalf("unexpected lockfile key: ok=%v key=%+v", ok, key)
	}

	bc := NewBuildCache(t.TempDir(), 50)
	dir, hit := bc.DirFor(key)
	if hit {
		t.Fatalf("expected initial miss")
	}
	_ = os.WriteFile(filepath.Join(dir, "blob"), make([]byte, 120), 0o644)
	if _, hit2 := bc.DirFor(key); !hit2 {
		t.Fatalf("expected hit on second lookup")
	}
	bc.Prune()
}

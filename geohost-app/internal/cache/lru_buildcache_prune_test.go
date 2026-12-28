package cache

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLRUCacheAndBuildCachePrune(t *testing.T) {
	c := NewLRUCache(2)
	c.Set("a", 1, time.Minute)
	c.Set("a", 2, time.Minute) // update existing
	if v, ok := c.Get("a"); !ok || v != 2 {
		t.Fatalf("expected updated value 2, got %v %v", v, ok)
	}
	c.Remove("a")
	if _, ok := c.Get("a"); ok {
		t.Fatal("expected removed key gone")
	}
	c.Remove("missing")

	// BuildCache.Prune evicts oldest directory when over MaxBytes
	root := t.TempDir()
	bc := NewBuildCache(root, 10)
	d1 := filepath.Join(root, "node", "old")
	d2 := filepath.Join(root, "node", "new")
	_ = os.MkdirAll(d1, 0o755)
	_ = os.MkdirAll(d2, 0o755)
	_ = os.WriteFile(filepath.Join(d1, "f"), make([]byte, 8), 0o600)
	_ = os.WriteFile(filepath.Join(d2, "f"), make([]byte, 8), 0o600)
	old := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(d1, old, old)
	bc.Prune()
	if _, err := os.Stat(d1); !os.IsNotExist(err) {
		t.Fatalf("expected oldest dir pruned, err=%v", err)
	}
	// Missing root dir no-op
	NewBuildCache(filepath.Join(t.TempDir(), "none"), 10).Prune()
}

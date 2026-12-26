// Package cache also provides a content-addressable build cache keyed by
// SHA-256 hash of dependency lockfiles (package-lock.json, requirements.txt,
// go.sum, etc.) so repeat builds skip redundant downloads and finish fast.
package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type BuildCacheKey struct {
	Ecosystem string `json:"ecosystem"`
	Hash      string `json:"hash"`
	Lockfile  string `json:"lockfile"`
}

// ComputeLockfileKey hashes the first recognized dependency lockfile in sourceDir.
func ComputeLockfileKey(sourceDir string) (BuildCacheKey, bool) {
	candidates := []struct {
		eco  string
		file string
	}{
		{"node", "package-lock.json"},
		{"node", "pnpm-lock.yaml"},
		{"node", "yarn.lock"},
		{"python", "requirements.txt"},
		{"go", "go.sum"},
		{"node", "package.json"},
	}
	for _, c := range candidates {
		p := filepath.Join(sourceDir, c.file)
		data, err := os.ReadFile(p)
		if err != nil || len(data) == 0 {
			continue
		}
		sum := sha256.Sum256(append([]byte(c.eco+":"+c.file+":"), data...))
		return BuildCacheKey{
			Ecosystem: c.eco,
			Hash:      hex.EncodeToString(sum[:])[:24],
			Lockfile:  c.file,
		}, true
	}
	return BuildCacheKey{}, false
}

// BuildCache manages on-disk content-addressable build cache directories with LRU eviction.
type BuildCache struct {
	RootDir  string
	MaxBytes int64
}

func NewBuildCache(rootDir string, maxBytes int64) *BuildCache {
	if maxBytes <= 0 {
		maxBytes = 2 * 1024 * 1024 * 1024 // 2GB default cap
	}
	_ = os.MkdirAll(rootDir, 0o755)
	return &BuildCache{RootDir: rootDir, MaxBytes: maxBytes}
}

// DirFor returns the cache directory path for key and reports whether it already exists (hit).
func (bc *BuildCache) DirFor(key BuildCacheKey) (path string, hit bool) {
	dir := filepath.Join(bc.RootDir, key.Ecosystem, key.Hash)
	info, err := os.Stat(dir)
	if err == nil && info.IsDir() {
		now := time.Now()
		_ = os.Chtimes(dir, now, now) // touch for LRU
		return dir, true
	}
	_ = os.MkdirAll(dir, 0o755)
	return dir, false
}

// CacheID returns a human-readable identifier like "node:abc123...".
func (k BuildCacheKey) String() string {
	return fmt.Sprintf("%s:%s (%s)", k.Ecosystem, k.Hash, k.Lockfile)
}

// Prune evicts oldest cache directories when total size exceeds MaxBytes.
func (bc *BuildCache) Prune() {
	type entry struct {
		path    string
		modTime time.Time
		size    int64
	}
	var entries []entry
	var total int64

	ecos, err := os.ReadDir(bc.RootDir)
	if err != nil {
		return
	}
	for _, eco := range ecos {
		if !eco.IsDir() {
			continue
		}
		ecoPath := filepath.Join(bc.RootDir, eco.Name())
		items, err := os.ReadDir(ecoPath)
		if err != nil {
			continue
		}
		for _, it := range items {
			if !it.IsDir() {
				continue
			}
			p := filepath.Join(ecoPath, it.Name())
			sz := dirSize(p)
			info, _ := it.Info()
			mt := time.Now()
			if info != nil {
				mt = info.ModTime()
			}
			entries = append(entries, entry{path: p, modTime: mt, size: sz})
			total += sz
		}
	}
	if total <= bc.MaxBytes {
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].modTime.Before(entries[j].modTime)
	})
	for _, e := range entries {
		if total <= bc.MaxBytes {
			break
		}
		_ = os.RemoveAll(e.path)
		total -= e.size
	}
}

func dirSize(path string) int64 {
	var total int64
	_ = filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

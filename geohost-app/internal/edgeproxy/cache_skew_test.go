package edgeproxy

import "testing"

func TestAssetCacheSkewProtectionRetainsHashedChunks(t *testing.T) {
	c := NewAssetCache()
	c.Set("7:/_next/static/chunk-abc.js", []byte("js"), "application/javascript", "public, immutable", `"1"`)
	c.Set("7:/assets/app-xyz.css", []byte("css"), "text/css", "public, immutable", `"2"`)
	c.Set("7:/index.html", []byte("<html>"), "text/html", "public, max-age=60", `"3"`)

	c.InvalidateForRollingDeploy("7:")

	if _, ok := c.Get("7:/_next/static/chunk-abc.js"); !ok {
		t.Fatal("expected /_next/static/ chunk to survive rolling deploy invalidation")
	}
	if _, ok := c.Get("7:/assets/app-xyz.css"); !ok {
		t.Fatal("expected /assets/ chunk to survive rolling deploy invalidation")
	}
	if _, ok := c.Get("7:/index.html"); ok {
		t.Fatal("expected non-immutable /index.html to be evicted on deploy invalidation")
	}
	var nilCache *AssetCache
	nilCache.InvalidateForRollingDeploy("7:")
}

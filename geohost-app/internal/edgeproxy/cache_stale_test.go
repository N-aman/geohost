package edgeproxy

import (
	"testing"
	"time"
)

func TestAssetCacheStaleIfError(t *testing.T) {
	c := NewAssetCache()
	c.Set("1:/_next/static/app.js", []byte("console.log(1)"), "application/javascript", "public, max-age=60", `"abc"`)
	c.mu.Lock()
	item := c.entries["1:/_next/static/app.js"]
	item.expiresAt = time.Now().Add(-1 * time.Minute)
	c.entries["1:/_next/static/app.js"] = item
	c.mu.Unlock()

	if _, ok := c.Get("1:/_next/static/app.js"); ok {
		t.Fatal("expired asset must not be returned as fresh HIT")
	}
	stale, ok := c.GetStale("1:/_next/static/app.js")
	if !ok || string(stale.body) != "console.log(1)" {
		t.Fatalf("expected stale asset for stale-if-error, got ok=%v body=%q", ok, string(stale.body))
	}

	c.mu.Lock()
	item = c.entries["1:/_next/static/app.js"]
	item.expiresAt = time.Now().Add(-edgeCacheStaleGrace - time.Minute)
	c.entries["1:/_next/static/app.js"] = item
	c.mu.Unlock()

	if _, ok := c.GetStale("1:/_next/static/app.js"); ok {
		t.Fatal("asset past stale grace must not be served")
	}
}

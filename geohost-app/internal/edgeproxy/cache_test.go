package edgeproxy

import "testing"

func TestAssetCache(t *testing.T) {
	c := NewAssetCache()
	if !IsCacheableAsset("/_next/static/css/app.css", "") {
		t.Fatalf("expected /_next/static asset to be cacheable")
	}
	if !IsCacheableAsset("/api/data", "public, max-age=31536000, immutable") {
		t.Fatalf("expected immutable response to be cacheable")
	}
	if IsCacheableAsset("/api/quote", "no-store") {
		t.Fatalf("dynamic API must not be cached")
	}

	// Poisoned HTML for a .css path must never be cached
	c.Set("1:/_next/static/css/bad.css", []byte("<h1>oops</h1>"), "text/html", "max-age=3600", "")
	if _, ok := c.Get("1:/_next/static/css/bad.css"); ok {
		t.Fatalf("must refuse to cache text/html under .css path")
	}

	// Valid asset caches and invalidates cleanly
	c.Set("1:/_next/static/css/ok.css", []byte("body{color:red}"), "text/css", "public, immutable", `"abc"`)
	got, ok := c.Get("1:/_next/static/css/ok.css")
	if !ok || string(got.body) != "body{color:red}" || got.etag != `"abc"` {
		t.Fatalf("unexpected cached asset: ok=%v got=%+v", ok, got)
	}
	c.InvalidateProject("1:")
	if _, ok := c.Get("1:/_next/static/css/ok.css"); ok {
		t.Fatalf("expected asset to be evicted on invalidate")
	}

	// Auto-ETag generation + RFC 9110 If-None-Match matching
	c.Set("1:/_next/static/js/app.js", []byte("console.log(1)"), "application/javascript", "public, immutable", "")
	auto, ok := c.Get("1:/_next/static/js/app.js")
	if !ok || auto.etag == "" {
		t.Fatalf("expected auto-generated ETag, got ok=%v etag=%q", ok, auto.etag)
	}
	if !MatchesIfNoneMatch(auto.etag, auto.etag) {
		t.Fatalf("expected exact ETag match")
	}
	if !MatchesIfNoneMatch("W/"+auto.etag, auto.etag) {
		t.Fatalf("expected weak ETag match")
	}
	if !MatchesIfNoneMatch(`"other", `+auto.etag, auto.etag) {
		t.Fatalf("expected comma-separated ETag match")
	}
	if !MatchesIfNoneMatch("*", auto.etag) {
		t.Fatalf("expected wildcard ETag match")
	}
	if MatchesIfNoneMatch(`"nope"`, auto.etag) {
		t.Fatalf("expected non-matching ETag to return false")
	}
}

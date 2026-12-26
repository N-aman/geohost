package edgeproxy

import "testing"

func TestMetricsRingPercentilesAndTopPaths(t *testing.T) {
	mr := NewMetricsRing()
	for i := 1; i <= 100; i++ {
		mr.Record(1, "/", 200, int64(i), 1024, false, false)
	}
	mr.Record(1, "/_next/static/css/a.css", 200, 1, 2048, true, true)
	mr.Record(1, "/_next/static/css/b.css", 200, 15, 2048, false, true)
	mr.Record(1, "/api/fail", 503, 250, 128, false, false)

	snap := mr.Snapshot(1)
	if snap.TotalRequests != 103 {
		t.Fatalf("expected 103 total requests, got %d", snap.TotalRequests)
	}
	if snap.Status2xx != 102 || snap.Status5xx != 1 {
		t.Fatalf("unexpected status split: %+v", snap)
	}
	if snap.CacheHits != 1 || snap.CacheMisses != 1 || snap.CacheHitRatio != 0.5 {
		t.Fatalf("unexpected cache stats: hits=%d misses=%d ratio=%v", snap.CacheHits, snap.CacheMisses, snap.CacheHitRatio)
	}
	if snap.P50MS <= 0 || snap.P95MS < snap.P50MS || snap.P99MS < snap.P95MS {
		t.Fatalf("invalid percentiles: p50=%d p95=%d p99=%d", snap.P50MS, snap.P95MS, snap.P99MS)
	}
	if len(snap.TopPaths) == 0 || snap.TopPaths[0].Path != "/" || snap.TopPaths[0].Requests != 100 {
		t.Fatalf("unexpected top paths: %+v", snap.TopPaths)
	}
}

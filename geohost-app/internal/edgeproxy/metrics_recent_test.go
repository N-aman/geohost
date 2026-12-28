package edgeproxy

import (
	"testing"
	"time"
)

func TestMetricsRingAggregateRecentFiltersOldErrors(t *testing.T) {
	mr := NewMetricsRing()
	mr.Record(1, "/old", 502, 50, 0, false, false)
	mr.mu.Lock()
	mr.buckets[1][0].ts = time.Now().Add(-15 * time.Minute)
	mr.mu.Unlock()

	mr.Record(1, "/ok", 200, 12, 100, false, true)

	all := mr.AggregateAll()
	if all.TotalRequests != 2 || all.Status5xx != 1 {
		t.Fatalf("expected all to include old 502, got %+v", all)
	}
	recent := mr.AggregateRecent(5 * time.Minute)
	if recent.TotalRequests != 1 || recent.Status5xx != 0 || recent.Status2xx != 1 {
		t.Fatalf("expected recent 5m window to exclude old 502, got %+v", recent)
	}
}

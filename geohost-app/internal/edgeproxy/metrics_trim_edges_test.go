package edgeproxy

import (
	"testing"
	"time"
)

func TestTrimSamplesAndMetricsRecordEdges(t *testing.T) {
	now := time.Now()
	list := []canarySample{
		{ts: now.Add(-10 * time.Minute)},
		{ts: now.Add(-5 * time.Minute)},
		{ts: now},
	}
	trimmed := trimSamples(list, now.Add(-2*time.Minute))
	if len(trimmed) != 1 {
		t.Fatalf("expected 1 remaining sample, got %d", len(trimmed))
	}
	empty := trimSamples(list, now.Add(time.Minute))
	if len(empty) != 0 {
		t.Fatalf("expected 0 remaining samples, got %d", len(empty))
	}
	keepAll := trimSamples(list, now.Add(-time.Hour))
	if len(keepAll) != 3 {
		t.Fatalf("expected all 3 retained, got %d", len(keepAll))
	}

	mr := NewMetricsRing()
	for i := 0; i < 6; i++ {
		mr.Record(1, "/a", 200+i*100, 10, 50, false, false)
	}
	mr.Record(1, "", 502, 120, 0, false, false)
	agg := mr.AggregateRecent(5 * time.Minute)
	if agg.TotalRequests < 7 || agg.Status5xx == 0 {
		t.Fatalf("unexpected aggregate: %+v", agg)
	}
}

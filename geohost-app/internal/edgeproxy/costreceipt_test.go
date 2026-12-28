package edgeproxy

import "testing"

func TestEstimateMonthlyCost(t *testing.T) {
	ce := EstimateMonthlyCost(5_000_000, 150*1024*1024*1024, true)
	if ce.GeoHostUSD != 0 || !ce.HardCapProtected {
		t.Fatalf("unexpected geohost fields: %+v", ce)
	}
	if ce.EstVercelUSD <= 0 || ce.EstFlyUSD <= 0 || ce.EstRailwayUSD <= 0 {
		t.Fatalf("expected positive competitor estimates: %+v", ce)
	}
	neg := EstimateMonthlyCost(-1, -1, false)
	if neg.Requests != 0 || neg.EgressGB != 0 {
		t.Fatalf("expected clamped negatives: %+v", neg)
	}
}

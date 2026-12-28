package edgeproxy

import "math"

// CostEstimate gives a transparent, illustrative monthly comparison of a project's
// traffic against typical published PaaS overage pricing (labeled as estimates!).
type CostEstimate struct {
	Requests           int64   `json:"requests"`
	EgressGB           float64 `json:"egress_gb"`
	GeoHostUSD         float64 `json:"geohost_usd"`
	EstVercelUSD       float64 `json:"est_vercel_usd"`
	EstFlyUSD          float64 `json:"est_fly_usd"`
	EstRailwayUSD      float64 `json:"est_railway_usd"`
	Disclaimer         string  `json:"disclaimer"`
	HardCapProtected   bool    `json:"hard_cap_protected"`
}

// EstimateMonthlyCost computes an illustrative cost comparison for transparency receipts.
func EstimateMonthlyCost(requests int64, egressBytes int64, hardCapOn bool) CostEstimate {
	if requests < 0 {
		requests = 0
	}
	if egressBytes < 0 {
		egressBytes = 0
	}
	gb := float64(egressBytes) / (1024 * 1024 * 1024)
	round2 := func(v float64) float64 { return math.Round(v*100) / 100 }

	// Conservative illustrative formulas (overage beyond typical hobby/base allocations):
	vercel := 0.0
	if requests > 1_000_000 {
		vercel += float64(requests-1_000_000) / 1_000_000 * 0.60
	}
	if gb > 100 {
		vercel += (gb - 100) * 0.15
	}
	fly := 5.0 + gb*0.02
	railway := 5.0 + gb*0.05

	return CostEstimate{
		Requests:         requests,
		EgressGB:         round2(gb),
		GeoHostUSD:       0,
		EstVercelUSD:     round2(vercel),
		EstFlyUSD:        round2(fly),
		EstRailwayUSD:    round2(railway),
		HardCapProtected: hardCapOn,
		Disclaimer:       "Illustrative estimate based on typical published rates; actual vendor bills vary by plan/region.",
	}
}

package edgeproxy

import (
	"sort"
	"sync"
	"time"
)

const maxMetricSamplesPerProject = 500

type metricSample struct {
	path      string
	status    int
	latencyMS int64
	bytes     int64
	cacheHit  bool
	ts        time.Time
}

type PathMetric struct {
	Path      string `json:"path"`
	Requests  int    `json:"requests"`
	Errors    int    `json:"errors"`
	AvgMS     int64  `json:"avg_ms"`
}

// ProjectMetrics summarizes real-time edge proxy latency, status split, cache hit ratio, and top paths.
type ProjectMetrics struct {
	SampleWindow  int          `json:"sample_window"`
	TotalRequests int          `json:"total_requests"`
	Status2xx     int          `json:"status_2xx"`
	Status3xx     int          `json:"status_3xx"`
	Status4xx     int          `json:"status_4xx"`
	Status5xx     int          `json:"status_5xx"`
	CacheHits     int          `json:"cache_hits"`
	CacheMisses   int          `json:"cache_misses"`
	CacheHitRatio float64      `json:"cache_hit_ratio"`
	AvgMS         int64        `json:"avg_ms"`
	P50MS         int64        `json:"p50_ms"`
	P95MS         int64        `json:"p95_ms"`
	P99MS         int64        `json:"p99_ms"`
	BytesOut      int64        `json:"bytes_out"`
	TopPaths      []PathMetric `json:"top_paths"`
}

// MetricsRing tracks bounded per-project telemetry entirely in memory with zero DB write overhead.
type MetricsRing struct {
	mu      sync.RWMutex
	buckets map[int64][]metricSample
}

func NewMetricsRing() *MetricsRing {
	return &MetricsRing{buckets: make(map[int64][]metricSample)}
}

func (mr *MetricsRing) Record(projectID int64, path string, status int, latencyMS, bytes int64, cacheHit bool, cacheEligible bool) {
	if mr == nil || projectID <= 0 {
		return
	}
	if status <= 0 {
		status = 200
	}
	if len(path) > 120 {
		path = path[:120]
	}
	mr.mu.Lock()
	defer mr.mu.Unlock()
	list := mr.buckets[projectID]
	s := metricSample{
		path:      path,
		status:    status,
		latencyMS: latencyMS,
		bytes:     bytes,
		cacheHit:  cacheHit,
		ts:        time.Now().UTC(),
	}
	list = append(list, s)
	if len(list) > maxMetricSamplesPerProject {
		list = list[len(list)-maxMetricSamplesPerProject:]
	}
	mr.buckets[projectID] = list
}

func (mr *MetricsRing) Snapshot(projectID int64) ProjectMetrics {
	out := ProjectMetrics{
		SampleWindow: maxMetricSamplesPerProject,
		TopPaths:     []PathMetric{},
	}
	if mr == nil {
		return out
	}
	mr.mu.RLock()
	src := mr.buckets[projectID]
	samples := make([]metricSample, len(src))
	copy(samples, src)
	mr.mu.RUnlock()

	if len(samples) == 0 {
		return out
	}

	latencies := make([]int64, 0, len(samples))
	var sumLat int64
	type pathAgg struct {
		count  int
		errors int
		sumMS  int64
	}
	byPath := make(map[string]*pathAgg)

	for _, s := range samples {
		out.TotalRequests++
		out.BytesOut += s.bytes
		latencies = append(latencies, s.latencyMS)
		sumLat += s.latencyMS
		switch {
		case s.status >= 500:
			out.Status5xx++
		case s.status >= 400:
			out.Status4xx++
		case s.status >= 300:
			out.Status3xx++
		default:
			out.Status2xx++
		}
		if s.cacheHit {
			out.CacheHits++
		} else if IsCacheableAsset(s.path, "") {
			out.CacheMisses++
		}
		pa, ok := byPath[s.path]
		if !ok {
			pa = &pathAgg{}
			byPath[s.path] = pa
		}
		pa.count++
		pa.sumMS += s.latencyMS
		if s.status >= 400 {
			pa.errors++
		}
	}

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	out.AvgMS = sumLat / int64(len(latencies))
	out.P50MS = percentile(latencies, 50)
	out.P95MS = percentile(latencies, 95)
	out.P99MS = percentile(latencies, 99)

	if denom := out.CacheHits + out.CacheMisses; denom > 0 {
		out.CacheHitRatio = float64(out.CacheHits) / float64(denom)
	}

	top := make([]PathMetric, 0, len(byPath))
	for p, pa := range byPath {
		top = append(top, PathMetric{
			Path:     p,
			Requests: pa.count,
			Errors:   pa.errors,
			AvgMS:    pa.sumMS / int64(pa.count),
		})
	}
	sort.Slice(top, func(i, j int) bool {
		if top[i].Requests != top[j].Requests {
			return top[i].Requests > top[j].Requests
		}
		return top[i].AvgMS > top[j].AvgMS
	})
	if len(top) > 8 {
		top = top[:8]
	}
	out.TopPaths = top
	return out
}

// AggregateRecent summarizes telemetry samples recorded within the last window
// (used by alerting so old recovered 5xx bursts do not fire indefinitely).
func (mr *MetricsRing) AggregateRecent(window time.Duration) ProjectMetrics {
	out := ProjectMetrics{TopPaths: []PathMetric{}}
	if mr == nil {
		return out
	}
	cutoff := time.Now().Add(-window)
	mr.mu.RLock()
	defer mr.mu.RUnlock()
	for _, list := range mr.buckets {
		for _, s := range list {
			if window > 0 && s.ts.Before(cutoff) {
				continue
			}
			out.TotalRequests++
			out.BytesOut += s.bytes
			switch {
			case s.status >= 500:
				out.Status5xx++
			case s.status >= 400:
				out.Status4xx++
			case s.status >= 300:
				out.Status3xx++
			default:
				out.Status2xx++
			}
		}
	}
	out.SampleWindow = out.TotalRequests
	return out
}

func (mr *MetricsRing) AggregateAll() ProjectMetrics {
	out := ProjectMetrics{TopPaths: []PathMetric{}}
	if mr == nil {
		return out
	}
	mr.mu.RLock()
	defer mr.mu.RUnlock()
	for _, list := range mr.buckets {
		for _, s := range list {
			out.TotalRequests++
			out.BytesOut += s.bytes
			switch {
			case s.status >= 500:
				out.Status5xx++
			case s.status >= 400:
				out.Status4xx++
			case s.status >= 300:
				out.Status3xx++
			default:
				out.Status2xx++
			}
			if s.cacheHit {
				out.CacheHits++
			} else if IsCacheableAsset(s.path, "") {
				out.CacheMisses++
			}
		}
	}
	return out
}

func percentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := (len(sorted)*p + 99) / 100
	if idx > 0 {
		idx--
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

package edgeproxy

import (
	"net/http"
	"strings"
	"sync"

	"geohost/internal/deploy"
)

// RoutingStore holds compiled geohost.toml redirect & custom header rules per project
// in memory for microsecond-scale edge evaluation with zero DB reads per request.
type RoutingStore struct {
	mu      sync.RWMutex
	configs map[int64]*deploy.GeoHostConfig
}

func NewRoutingStore() *RoutingStore {
	return &RoutingStore{configs: make(map[int64]*deploy.GeoHostConfig)}
}

func (rs *RoutingStore) Set(projectID int64, cfg *deploy.GeoHostConfig) {
	if rs == nil || projectID <= 0 {
		return
	}
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if cfg == nil {
		delete(rs.configs, projectID)
		return
	}
	rs.configs[projectID] = cfg
}

func (rs *RoutingStore) Get(projectID int64) *deploy.GeoHostConfig {
	if rs == nil || projectID <= 0 {
		return nil
	}
	rs.mu.RLock()
	cfg := rs.configs[projectID]
	rs.mu.RUnlock()
	return cfg
}

// MatchRedirect checks configured redirect rules and returns (destination, status, matched).
func (rs *RoutingStore) MatchRedirect(projectID int64, reqPath string) (string, int, bool) {
	cfg := rs.Get(projectID)
	if cfg == nil || len(cfg.Redirects) == 0 {
		return "", 0, false
	}
	for _, r := range cfg.Redirects {
		if splat, ok := matchRulePattern(r.From, reqPath); ok {
			dest := strings.ReplaceAll(r.To, ":splat", splat)
			status := r.Status
			if status == 0 {
				status = http.StatusFound
			}
			return dest, status, true
		}
	}
	return "", 0, false
}

// ApplyCustomHeaders applies all matching [[headers]] rules onto respHdr.
func (rs *RoutingStore) ApplyCustomHeaders(projectID int64, reqPath string, respHdr http.Header) {
	if respHdr == nil {
		return
	}
	cfg := rs.Get(projectID)
	if cfg == nil || len(cfg.Headers) == 0 {
		return
	}
	for _, rule := range cfg.Headers {
		if _, ok := matchRulePattern(rule.Path, reqPath); ok {
			for k, v := range rule.Headers {
				respHdr.Set(k, v)
			}
		}
	}
}

func matchRulePattern(pattern, path string) (string, bool) {
	if pattern == path {
		return "", true
	}
	if strings.HasSuffix(pattern, "*") {
		prefix := strings.TrimSuffix(pattern, "*")
		if strings.HasPrefix(path, prefix) {
			return strings.TrimPrefix(path, prefix), true
		}
	}
	return "", false
}

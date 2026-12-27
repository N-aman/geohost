// Package cluster implements GeoHost's multi-node / multi-region worker
// registry and deterministic placement scheduler for remote geohost-agent nodes.
package cluster

import (
	"sort"
	"sync"
	"time"
)

const heartbeatOfflineAfter = 45 * time.Second

// NodeInfo describes a single compute node participating in a GeoHost cluster.
type NodeInfo struct {
	NodeID            string    `json:"node_id"`
	Region            string    `json:"region"`
	Role              string    `json:"role"` // "control-plane" | "worker"
	PublicIP          string    `json:"public_ip,omitempty"`
	Arch              string    `json:"arch"`
	NumCPU            int       `json:"num_cpu"`
	MemTotalMB        int64     `json:"mem_total_mb"`
	MemFreeMB         int64     `json:"mem_free_mb"`
	DiskFreeMB        int64     `json:"disk_free_mb"`
	DockerAvailable   bool      `json:"docker_available"`
	GVisorAvailable   bool      `json:"gvisor_available"`
	RunningContainers int       `json:"running_containers"`
	AgentVersion      string    `json:"agent_version"`
	Status            string    `json:"status"` // "healthy" | "offline"
	LastSeen          time.Time `json:"last_seen"`
}

// Registry maintains live cluster node state and picks optimal placement targets.
type Registry struct {
	mu    sync.RWMutex
	nodes map[string]NodeInfo
}

func NewRegistry() *Registry {
	return &Registry{nodes: make(map[string]NodeInfo)}
}

// UpsertHeartbeat updates or registers a worker/control-plane node.
func (r *Registry) UpsertHeartbeat(n NodeInfo) NodeInfo {
	if r == nil || n.NodeID == "" {
		return n
	}
	if n.Region == "" {
		n.Region = "unknown"
	}
	if n.Role == "" {
		n.Role = "worker"
	}
	n.LastSeen = time.Now().UTC()
	n.Status = "healthy"
	r.mu.Lock()
	r.nodes[n.NodeID] = n
	r.mu.Unlock()
	return n
}

// List returns all known nodes with live health computed against heartbeat TTL.
func (r *Registry) List() []NodeInfo {
	if r == nil {
		return []NodeInfo{}
	}
	now := time.Now().UTC()
	r.mu.RLock()
	out := make([]NodeInfo, 0, len(r.nodes))
	for _, n := range r.nodes {
		if n.Role != "control-plane" && now.Sub(n.LastSeen) > heartbeatOfflineAfter {
			n.Status = "offline"
		} else {
			n.Status = "healthy"
		}
		out = append(out, n)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Role != out[j].Role {
			return out[i].Role == "control-plane"
		}
		return out[i].NodeID < out[j].NodeID
	})
	return out
}

// SelectNode chooses the best healthy node for workload placement, preferring
// preferRegion and breaking ties by highest available RAM.
func (r *Registry) SelectNode(preferRegion string, requireGVisor bool) (NodeInfo, bool) {
	nodes := r.List()
	var best NodeInfo
	found := false
	bestScore := -1
	for _, n := range nodes {
		if n.Status != "healthy" || !n.DockerAvailable {
			continue
		}
		if requireGVisor && !n.GVisorAvailable {
			continue
		}
		score := int(n.MemFreeMB)
		if preferRegion != "" && n.Region == preferRegion {
			score += 100000
		}
		if score > bestScore {
			bestScore = score
			best = n
			found = true
		}
	}
	return best, found
}

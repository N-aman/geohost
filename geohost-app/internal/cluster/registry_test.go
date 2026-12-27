package cluster

import (
	"testing"
	"time"
)

func TestRegistryHeartbeatAndPlacement(t *testing.T) {
	r := NewRegistry()
	r.UpsertHeartbeat(NodeInfo{
		NodeID:          "in-mumbai-1",
		Region:          "ap-mumbai-1",
		Role:            "control-plane",
		MemFreeMB:       4096,
		DockerAvailable: true,
		GVisorAvailable: true,
	})
	r.UpsertHeartbeat(NodeInfo{
		NodeID:          "eu-frankfurt-1",
		Region:          "eu-frankfurt-1",
		Role:            "worker",
		MemFreeMB:       8192,
		DockerAvailable: true,
		GVisorAvailable: true,
	})

	// Region preference wins
	picked, ok := r.SelectNode("ap-mumbai-1", true)
	if !ok || picked.NodeID != "in-mumbai-1" {
		t.Fatalf("expected ap-mumbai-1 node, got %+v ok=%v", picked, ok)
	}
	// Without preference, higher free RAM wins
	picked2, ok := r.SelectNode("", true)
	if !ok || picked2.NodeID != "eu-frankfurt-1" {
		t.Fatalf("expected eu-frankfurt-1 node, got %+v ok=%v", picked2, ok)
	}

	// Stale worker heartbeat marks offline
	r.mu.Lock()
	stale := r.nodes["eu-frankfurt-1"]
	stale.LastSeen = time.Now().UTC().Add(-2 * time.Minute)
	r.nodes["eu-frankfurt-1"] = stale
	r.mu.Unlock()

	picked3, ok := r.SelectNode("", true)
	if !ok || picked3.NodeID != "in-mumbai-1" {
		t.Fatalf("expected failover to healthy control-plane, got %+v", picked3)
	}
}

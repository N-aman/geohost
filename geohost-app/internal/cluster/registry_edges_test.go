package cluster

import "testing"

func TestClusterRegistryEdgeCases(t *testing.T) {
	var nilReg *Registry
	if got := nilReg.UpsertHeartbeat(NodeInfo{NodeID: "x"}); got.NodeID != "x" {
		t.Fatalf("unexpected nil UpsertHeartbeat: %+v", got)
	}
	if list := nilReg.List(); len(list) != 0 {
		t.Fatalf("expected empty nil List, got %v", list)
	}

	r := NewRegistry()
	if got := r.UpsertHeartbeat(NodeInfo{}); got.NodeID != "" {
		t.Fatal("expected empty NodeID no-op")
	}
	// Default region/role + two workers to hit NodeID tie-break sort
	n1 := r.UpsertHeartbeat(NodeInfo{NodeID: "worker-b", DockerAvailable: true, GVisorAvailable: false, MemFreeMB: 512})
	if n1.Region != "unknown" || n1.Role != "worker" {
		t.Fatalf("expected defaults, got %+v", n1)
	}
	r.UpsertHeartbeat(NodeInfo{NodeID: "worker-a", DockerAvailable: true, GVisorAvailable: true, MemFreeMB: 256})
	list := r.List()
	if len(list) != 2 || list[0].NodeID != "worker-a" {
		t.Fatalf("expected sorted workers, got %+v", list)
	}
	// requireGVisor skips worker-b
	best, ok := r.SelectNode("", true)
	if !ok || best.NodeID != "worker-a" {
		t.Fatalf("expected worker-a with gVisor, got %+v ok=%v", best, ok)
	}
}

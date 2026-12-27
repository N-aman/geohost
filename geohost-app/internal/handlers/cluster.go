package handlers

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"os"
	goruntime "runtime"
	"strings"

	"geohost/internal/cluster"
	"geohost/internal/runtime"
)

// ClusterHeartbeatHandler authenticates remote geohost-agent workers using
// constant-time X-GeoHost-Agent-Token verification and updates the live registry.
func ClusterHeartbeatHandler(reg *cluster.Registry) http.HandlerFunc {
	expected := strings.TrimSpace(os.Getenv("GEOHOST_AGENT_TOKEN"))
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if expected == "" {
			WriteJSONError(w, http.StatusServiceUnavailable, "GEOHOST_AGENT_TOKEN not configured on control plane")
			return
		}
		got := strings.TrimSpace(r.Header.Get("X-GeoHost-Agent-Token"))
		if len(got) != len(expected) || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			WriteJSONError(w, http.StatusUnauthorized, "invalid agent token")
			return
		}
		var node cluster.NodeInfo
		if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&node); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if node.NodeID == "" {
			WriteJSONError(w, http.StatusBadRequest, "node_id required")
			return
		}
		node.Role = "worker"
		updated := reg.UpsertHeartbeat(node)
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "node": updated})
	}
}

// AdminClusterHandler exposes live multi-region cluster topology and join instructions.
func AdminClusterHandler(reg *cluster.Registry, rt *runtime.Manager, dataDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		// Refresh built-in control-plane node with real host stats
		mem := readMemInfo()
		disk := readDiskInfo(dataDir)
		caps := rt.Capabilities()
		memTotalMB := mem["total_bytes"] / (1024 * 1024)
		memFreeMB := mem["available_bytes"] / (1024 * 1024)
		diskFreeMB := int64(disk["free_bytes"] / (1024 * 1024))
		reg.UpsertHeartbeat(cluster.NodeInfo{
			NodeID:          "local-primary",
			Region:          "oracle-primary",
			Role:            "control-plane",
			Arch:            goruntime.GOARCH,
			NumCPU:          goruntime.NumCPU(),
			MemTotalMB:      memTotalMB,
			MemFreeMB:       memFreeMB,
			DiskFreeMB:      diskFreeMB,
			DockerAvailable: caps.DockerAvailable,
			GVisorAvailable: caps.GVisorAvailable,
			AgentVersion:    "geohost-control/v8.0",
		})
		WriteJSON(w, http.StatusOK, map[string]any{
			"nodes":           reg.List(),
			"token_configured": strings.TrimSpace(os.Getenv("GEOHOST_AGENT_TOKEN")) != "",
			"join_command":    "GEOHOST_CONTROL_URL=https://geohost.site GEOHOST_AGENT_TOKEN=<secret> GEOHOST_NODE_ID=eu-worker-1 GEOHOST_REGION=eu-frankfurt-1 ./geohost-agent",
		})
	}
}

// Command geohost-agent is the remote multi-region worker daemon that joins
// any Linux VPS to a GeoHost control plane, streams live resource heartbeats,
// and exposes a local health endpoint.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	goruntime "runtime"
	"strings"
	"syscall"
	"time"

	"geohost/internal/cluster"
)

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func collectNodeInfo(nodeID, region string) cluster.NodeInfo {
	info := cluster.NodeInfo{
		NodeID:       nodeID,
		Region:       region,
		Role:         "worker",
		Arch:         goruntime.GOARCH,
		NumCPU:       goruntime.NumCPU(),
		AgentVersion: "geohost-agent/v1",
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err == nil {
		info.DiskFreeMB = int64((st.Bavail * uint64(st.Bsize)) / (1024 * 1024))
	}
	if memRaw, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(memRaw), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			var kb int64
			for _, ch := range fields[1] {
				if ch >= '0' && ch <= '9' {
					kb = kb*10 + int64(ch-'0')
				}
			}
			switch fields[0] {
			case "MemTotal:":
				info.MemTotalMB = kb / 1024
			case "MemAvailable:":
				info.MemFreeMB = kb / 1024
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "docker", "info", "--format", "{{json .Runtimes}}").Output(); err == nil {
		info.DockerAvailable = true
		info.GVisorAvailable = strings.Contains(string(out), `"runsc"`)
	}
	if out, err := exec.CommandContext(ctx, "docker", "ps", "-q").Output(); err == nil {
		s := strings.TrimSpace(string(out))
		if s != "" {
			info.RunningContainers = len(strings.Split(s, "\n"))
		}
	}
	return info
}

func main() {
	controlURL := strings.TrimRight(envOr("GEOHOST_CONTROL_URL", "https://geohost.site"), "/")
	token := envOr("GEOHOST_AGENT_TOKEN", "")
	nodeID := envOr("GEOHOST_NODE_ID", "worker-1")
	region := envOr("GEOHOST_REGION", "unknown")
	healthAddr := envOr("GEOHOST_AGENT_LISTEN", "127.0.0.1:9091")

	if token == "" {
		slog.Error("GEOHOST_AGENT_TOKEN is required to authenticate with the GeoHost control plane")
		os.Exit(1)
	}

	go func() {
		mux := http.NewServeMux()
		mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(collectNodeInfo(nodeID, region))
		})
		_ = http.ListenAndServe(healthAddr, mux)
	}()

	client := &http.Client{Timeout: 8 * time.Second}
	send := func() {
		payload, _ := json.Marshal(collectNodeInfo(nodeID, region))
		req, err := http.NewRequest(http.MethodPost, controlURL+"/api/v1/cluster/heartbeat", bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GeoHost-Agent-Token", token)
		resp, err := client.Do(req)
		if err != nil {
			slog.Warn("heartbeat failed", "err", err)
			return
		}
		_ = resp.Body.Close()
		slog.Info("heartbeat sent", "control_url", controlURL, "status", resp.StatusCode)
	}

	slog.Info("geohost-agent starting", "node", nodeID, "region", region, "control_url", controlURL)
	send()
	ticker := time.NewTicker(15 * time.Second)
	for range ticker.C {
		send()
	}
}

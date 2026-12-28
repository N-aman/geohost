package handlers

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"geohost/internal/runtime"
)

var serverStartedAt = time.Now().UTC()

// SystemHealthHandler returns live host, runtime, service, storage, and backup
// telemetry for the Admin console (read-only, zero privileged shell escalation).
func SystemHealthHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		var memStats goruntime.MemStats
		goruntime.ReadMemStats(&memStats)

		services := make(map[string]string)
		for _, svc := range []string{"geohost", "caddy", "nginx", "docker", "clamav-daemon", "fail2ban", "cloudflared"} {
			services[svc] = checkSystemdService(ctx, svc)
		}

		memInfo := readMemInfo()
		diskInfo := readDiskInfo(deps.DataDir)
		loadAvg := readLoadAvg()

		dbSize := fileSizeBytes(filepath.Join(deps.DataDir, "geohost.db"))
		walSize := fileSizeBytes(filepath.Join(deps.DataDir, "geohost.db-wal"))
		latestBackup, latestBackupSize, latestBackupAgeHours := inspectLatestBackup(filepath.Join(filepath.Dir(deps.DataDir), "backups"))

		var runningContainers, imageCount int
		if deps.Runtime != nil && deps.Runtime.Capabilities().DockerAvailable {
			runningContainers = countLinesCmd(ctx, "docker", "ps", "-q")
			imageCount = countLinesCmd(ctx, "docker", "images", "-q")
		}

		projectCounts := map[string]int{}
		if deps.DB != nil {
			rows, err := deps.DB.Conn().Query(`SELECT status, COUNT(*) FROM projects GROUP BY status`)
			if err == nil {
				for rows.Next() {
					var st string
					var cnt int
					if rows.Scan(&st, &cnt) == nil {
						projectCounts[st] = cnt
					}
				}
				_ = rows.Close()
			}
		}

		var caps any
		if deps.Runtime != nil {
			caps = deps.Runtime.Capabilities()
		}

		pressure := runtime.ReadHostPressure(deps.DataDir, 2*1024*1024*1024)

		WriteJSON(w, http.StatusOK, map[string]any{
			"timestamp":      time.Now().UTC(),
			"uptime_seconds": int64(time.Since(serverStartedAt).Seconds()),
			"go": map[string]any{
				"version":     goruntime.Version(),
				"num_cpu":     goruntime.NumCPU(),
				"goroutines":  goruntime.NumGoroutine(),
				"heap_alloc":  memStats.HeapAlloc,
				"sys_memory":  memStats.Sys,
			},
			"load_avg": loadAvg,
			"memory":   memInfo,
			"disk":     diskInfo,
			"pressure": pressure,
			"services": services,
			"docker": map[string]any{
				"capabilities":       caps,
				"running_containers": runningContainers,
				"image_count":        imageCount,
			},
			"runsc_checkpoint_probe": map[string]any{
				"version":            "release-20261226.0",
				"cold_boot_ms":       376,
				"checkpoint_ms":      76,
				"checkpoint_size_mb": 1.6,
				"in_place_restore":   false,
				"note":               "gVisor checkpoint works in 76ms (1.6MB compressed); dockerd removes the task OCI bundle on exit so direct runsc restore requires standalone bundle management.",
			},
			"database": map[string]any{
				"db_bytes":               dbSize,
				"wal_bytes":              walSize,
				"latest_backup":          latestBackup,
				"latest_backup_bytes":    latestBackupSize,
				"latest_backup_age_hrs":  latestBackupAgeHours,
			},
			"projects": projectCounts,
		})
	}
}

func checkSystemdService(ctx context.Context, name string) string {
	out, err := exec.CommandContext(ctx, "systemctl", "is-active", name).Output()
	state := strings.TrimSpace(string(out))
	if state == "" && err != nil {
		return "unknown"
	}
	return state
}

func countLinesCmd(ctx context.Context, name string, args ...string) int {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return 0
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return 0
	}
	return len(strings.Split(s, "\n"))
}

func readLoadAvg() string {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "n/a"
	}
	fields := strings.Fields(string(data))
	if len(fields) >= 3 {
		return strings.Join(fields[:3], " / ")
	}
	return strings.TrimSpace(string(data))
}

func readMemInfo() map[string]int64 {
	res := map[string]int64{}
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return res
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) < 2 {
			continue
		}
		k := strings.TrimSuffix(parts[0], ":")
		v, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			continue
		}
		switch k {
		case "MemTotal":
			res["total_bytes"] = v * 1024
		case "MemAvailable":
			res["available_bytes"] = v * 1024
		case "SwapTotal":
			res["swap_total_bytes"] = v * 1024
		case "SwapFree":
			res["swap_free_bytes"] = v * 1024
		}
	}
	if res["total_bytes"] > 0 {
		res["used_bytes"] = res["total_bytes"] - res["available_bytes"]
	}
	if res["swap_total_bytes"] > 0 {
		res["swap_used_bytes"] = res["swap_total_bytes"] - res["swap_free_bytes"]
	}
	return res
}

func readDiskInfo(path string) map[string]uint64 {
	res := map[string]uint64{}
	var st syscall.Statfs_t
	if path == "" {
		path = "/"
	}
	if err := syscall.Statfs(path, &st); err != nil {
		return res
	}
	total := st.Blocks * uint64(st.Bsize)
	avail := st.Bavail * uint64(st.Bsize)
	res["total_bytes"] = total
	res["avail_bytes"] = avail
	if total >= avail {
		res["used_bytes"] = total - avail
	}
	return res
}

func fileSizeBytes(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

func inspectLatestBackup(dir string) (string, int64, float64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", 0, -1
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "geohost-") && strings.HasSuffix(e.Name(), ".db.gz") {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return "", 0, -1
	}
	sort.Strings(names)
	latest := names[len(names)-1]
	info, err := os.Stat(filepath.Join(dir, latest))
	if err != nil {
		return latest, 0, -1
	}
	return latest, info.Size(), time.Since(info.ModTime()).Hours()
}

// DockerPruneHandler lets admins reclaim old/dangling images, exited containers,
// and stale BuildKit cache directly from the System Health console.
func DockerPruneHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()

		// Never prune managed GeoHost containers (autosleep leaves idle app containers in Exited state).
		outC, _ := exec.CommandContext(ctx, "docker", "container", "prune", "-f", "--filter", "until=1h", "--filter", "label!=geohost.project_id").CombinedOutput()
		outI, _ := exec.CommandContext(ctx, "docker", "image", "prune", "-f").CombinedOutput()
		outB, _ := exec.CommandContext(ctx, "docker", "builder", "prune", "-f", "--filter", "until=48h").CombinedOutput()

		removedTags := 0
		if deps.DB != nil && deps.Runtime != nil {
			if projects, err := deps.DB.ListProjectsByStatus("approved"); err == nil {
				for _, p := range projects {
					if p.ProjectType == "dynamic" {
						var keep []string
						if p.StoragePath != "" {
							keep = append(keep, p.StoragePath)
						}
						if sys, _ := deps.DB.GetSystemsConfig(p.ID); sys != nil && sys.CanaryDeploymentID > 0 {
							keep = append(keep, "geohost/app-"+strconv.FormatInt(p.ID, 10)+":"+strconv.FormatInt(sys.CanaryDeploymentID, 10))
						}
						if rm, err := deps.Runtime.PruneProjectImages(ctx, p.ID, 2, keep...); err == nil {
							removedTags += len(rm)
						}
					}
				}
			}
		}

		actor := GetUserIDFromContext(r)
		deps.DB.RecordAuditLog(nil, "admin.docker_prune", &actor, "removed_tags="+strconv.Itoa(removedTags))
		WriteJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"removed_tags": removedTags,
			"containers":   strings.TrimSpace(string(outC)),
			"images":       strings.TrimSpace(string(outI)),
			"builder":      strings.TrimSpace(string(outB)),
		})
	}
}

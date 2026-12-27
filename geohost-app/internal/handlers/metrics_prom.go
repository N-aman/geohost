package handlers

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"os"
	goruntime "runtime"
	"strings"
	"time"

	"geohost/internal/db"
	"geohost/internal/edgeproxy"
	"geohost/internal/runtime"
)

var serverStartTime = time.Now()

type MetricsDeps struct {
	DB          *db.DB
	DBPath      string
	DataDir     string
	EdgeMetrics *edgeproxy.MetricsRing
	CrashLoop   *runtime.CrashLoopGuard
}

// InternalPrometheusHandler serves Prometheus metrics strictly to loopback callers
// or requests presenting Authorization: Bearer $GEOHOST_METRICS_TOKEN.
func InternalPrometheusHandler(deps MetricsDeps) http.HandlerFunc {
	token := strings.TrimSpace(os.Getenv("GEOHOST_METRICS_TOKEN"))
	next := AdminPrometheusHandler(deps)
	return func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "Bearer ") {
				got := strings.TrimPrefix(auth, "Bearer ")
				if subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1 {
					next(w, r)
					return
				}
			}
		}
		if isLoopbackRemote(r.RemoteAddr) && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("CF-Connecting-IP") == "" {
			next(w, r)
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
	}
}

// AdminPrometheusHandler renders live GeoHost metrics in Prometheus text exposition format (0.0.4).
func AdminPrometheusHandler(deps MetricsDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		var mem goruntime.MemStats
		goruntime.ReadMemStats(&mem)

		fmt.Fprintln(&b, "# HELP geohost_up GeoHost control plane availability.")
		fmt.Fprintln(&b, "# TYPE geohost_up gauge")
		fmt.Fprintln(&b, "geohost_up 1")

		fmt.Fprintln(&b, "# HELP geohost_uptime_seconds Seconds since process start.")
		fmt.Fprintln(&b, "# TYPE geohost_uptime_seconds counter")
		fmt.Fprintf(&b, "geohost_uptime_seconds %.2f\n", time.Since(serverStartTime).Seconds())

		fmt.Fprintln(&b, "# HELP geohost_go_goroutines Number of active goroutines.")
		fmt.Fprintln(&b, "# TYPE geohost_go_goroutines gauge")
		fmt.Fprintf(&b, "geohost_go_goroutines %d\n", goruntime.NumGoroutine())

		fmt.Fprintln(&b, "# HELP geohost_go_heap_alloc_bytes Allocated heap bytes.")
		fmt.Fprintln(&b, "# TYPE geohost_go_heap_alloc_bytes gauge")
		fmt.Fprintf(&b, "geohost_go_heap_alloc_bytes %d\n", mem.HeapAlloc)

		fmt.Fprintln(&b, "# HELP geohost_go_heap_sys_bytes Heap bytes obtained from OS.")
		fmt.Fprintln(&b, "# TYPE geohost_go_heap_sys_bytes gauge")
		fmt.Fprintf(&b, "geohost_go_heap_sys_bytes %d\n", mem.HeapSys)

		if deps.DBPath != "" {
			if fi, err := os.Stat(deps.DBPath); err == nil {
				fmt.Fprintln(&b, "# HELP geohost_db_size_bytes Primary SQLite database file size.")
				fmt.Fprintln(&b, "# TYPE geohost_db_size_bytes gauge")
				fmt.Fprintf(&b, "geohost_db_size_bytes %d\n", fi.Size())
			}
		}

		// Projects & deployments by status
		if deps.DB != nil {
			conn := deps.DB.Conn()
			fmt.Fprintln(&b, "# HELP geohost_projects_total Total projects by approval status.")
			fmt.Fprintln(&b, "# TYPE geohost_projects_total gauge")
			if rows, err := conn.Query(`SELECT status, COUNT(*) FROM projects GROUP BY status`); err == nil {
				for rows.Next() {
					var st string
					var cnt int
					if rows.Scan(&st, &cnt) == nil {
						fmt.Fprintf(&b, "geohost_projects_total{status=%q} %d\n", st, cnt)
					}
				}
				rows.Close()
			}

			fmt.Fprintln(&b, "# HELP geohost_active_containers Running dynamic project containers.")
			fmt.Fprintln(&b, "# TYPE geohost_active_containers gauge")
			var activeContainers int
			_ = conn.QueryRow(`SELECT COUNT(*) FROM projects WHERE project_type = 'dynamic' AND runtime_status = 'running'`).Scan(&activeContainers)
			fmt.Fprintf(&b, "geohost_active_containers %d\n", activeContainers)

			fmt.Fprintln(&b, "# HELP geohost_deployments_total Total deployments by status.")
			fmt.Fprintln(&b, "# TYPE geohost_deployments_total gauge")
			if rows, err := conn.Query(`SELECT status, COUNT(*) FROM deployments GROUP BY status`); err == nil {
				for rows.Next() {
					var st string
					var cnt int
					if rows.Scan(&st, &cnt) == nil {
						fmt.Fprintf(&b, "geohost_deployments_total{status=%q} %d\n", st, cnt)
					}
				}
				rows.Close()
			}
		}

		// Crash-loop guard open projects
		openCrash := 0
		if deps.CrashLoop != nil {
			for _, st := range deps.CrashLoop.Snapshot() {
				if st.State == "open" {
					openCrash++
				}
			}
		}
		fmt.Fprintln(&b, "# HELP geohost_crash_loop_open_projects Projects currently blocked by crash-loop backoff.")
		fmt.Fprintln(&b, "# TYPE geohost_crash_loop_open_projects gauge")
		fmt.Fprintf(&b, "geohost_crash_loop_open_projects %d\n", openCrash)

		// Linux PSI pressure metrics
		psi := runtime.ReadHostPressure(deps.DataDir, 0)
		if psi.Available {
			fmt.Fprintln(&b, "# HELP geohost_psi_mem_some_avg10 Linux PSI memory some avg10 percentage.")
			fmt.Fprintln(&b, "# TYPE geohost_psi_mem_some_avg10 gauge")
			fmt.Fprintf(&b, "geohost_psi_mem_some_avg10 %.4f\n", psi.MemSomeAvg10)
			fmt.Fprintln(&b, "# HELP geohost_psi_mem_full_avg10 Linux PSI memory full avg10 percentage.")
			fmt.Fprintln(&b, "# TYPE geohost_psi_mem_full_avg10 gauge")
			fmt.Fprintf(&b, "geohost_psi_mem_full_avg10 %.4f\n", psi.MemFullAvg10)
			fmt.Fprintln(&b, "# HELP geohost_psi_cpu_some_avg10 Linux PSI CPU some avg10 percentage.")
			fmt.Fprintln(&b, "# TYPE geohost_psi_cpu_some_avg10 gauge")
			fmt.Fprintf(&b, "geohost_psi_cpu_some_avg10 %.4f\n", psi.CPUSomeAvg10)
		}

		// Edge proxy bounded window aggregates
		if deps.EdgeMetrics != nil {
			agg := deps.EdgeMetrics.AggregateAll()
			fmt.Fprintln(&b, "# HELP geohost_edge_window_requests Requests in current in-memory telemetry window.")
			fmt.Fprintln(&b, "# TYPE geohost_edge_window_requests gauge")
			fmt.Fprintf(&b, "geohost_edge_window_requests %d\n", agg.TotalRequests)
			fmt.Fprintln(&b, "# HELP geohost_edge_window_cache_hits Asset cache hits in current window.")
			fmt.Fprintln(&b, "# TYPE geohost_edge_window_cache_hits gauge")
			fmt.Fprintf(&b, "geohost_edge_window_cache_hits %d\n", agg.CacheHits)
			fmt.Fprintln(&b, "# HELP geohost_edge_window_cache_misses Asset cache misses in current window.")
			fmt.Fprintln(&b, "# TYPE geohost_edge_window_cache_misses gauge")
			fmt.Fprintf(&b, "geohost_edge_window_cache_misses %d\n", agg.CacheMisses)
			fmt.Fprintln(&b, "# HELP geohost_edge_window_5xx 5xx responses in current window.")
			fmt.Fprintln(&b, "# TYPE geohost_edge_window_5xx gauge")
			fmt.Fprintf(&b, "geohost_edge_window_5xx %d\n", agg.Status5xx)
			fmt.Fprintln(&b, "# HELP geohost_edge_window_bytes_out Outbound bytes in current window.")
			fmt.Fprintln(&b, "# TYPE geohost_edge_window_bytes_out gauge")
			fmt.Fprintf(&b, "geohost_edge_window_bytes_out %d\n", agg.BytesOut)
		}

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(b.String()))
	}
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

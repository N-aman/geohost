package runtime

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// PressureSnapshot captures Linux Pressure Stall Information (PSI) metrics
// from /proc/pressure/{memory,cpu} plus free disk space on the build partition.
type PressureSnapshot struct {
	Available       bool    `json:"available"`
	MemSomeAvg10    float64 `json:"mem_some_avg10"`
	MemSomeAvg60    float64 `json:"mem_some_avg60"`
	MemFullAvg10    float64 `json:"mem_full_avg10"`
	CPUSomeAvg10    float64 `json:"cpu_some_avg10"`
	CPUSomeAvg60    float64 `json:"cpu_some_avg60"`
	DiskFreeBytes   uint64  `json:"disk_free_bytes"`
	DiskFreeMB      uint64  `json:"disk_free_mb"`
	AdmitBuilds     bool    `json:"admit_builds"`
	AdmissionReason string  `json:"admission_reason"`
}

// ParsePSI parses a single Linux /proc/pressure/* file into (someAvg10, someAvg60, fullAvg10).
func ParsePSI(content string) (some10, some60, full10 float64) {
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		kind := fields[0]
		for _, f := range fields[1:] {
			k, v, ok := strings.Cut(f, "=")
			if !ok {
				continue
			}
			val, err := strconv.ParseFloat(v, 64)
			if err != nil {
				continue
			}
			switch {
			case kind == "some" && k == "avg10":
				some10 = val
			case kind == "some" && k == "avg60":
				some60 = val
			case kind == "full" && k == "avg10":
				full10 = val
			}
		}
	}
	return some10, some60, full10
}

// EvaluateBuildAdmission applies blast-radius thresholds so heavy builds cannot
// starve live tenant containers or OOM the host control plane.
func EvaluateBuildAdmission(snap PressureSnapshot, minDiskFreeBytes uint64) PressureSnapshot {
	snap.AdmitBuilds = true
	snap.AdmissionReason = "OK: host pressure within safe thresholds"
	if snap.MemFullAvg10 >= 15.0 {
		snap.AdmitBuilds = false
		snap.AdmissionReason = fmt.Sprintf("memory full stall %.1f%% >= 15.0%% (shedding new builds to protect live apps)", snap.MemFullAvg10)
		return snap
	}
	if snap.MemSomeAvg10 >= 40.0 {
		snap.AdmitBuilds = false
		snap.AdmissionReason = fmt.Sprintf("memory contention %.1f%% >= 40.0%% (delaying new builds)", snap.MemSomeAvg10)
		return snap
	}
	if snap.CPUSomeAvg10 >= 85.0 {
		snap.AdmitBuilds = false
		snap.AdmissionReason = fmt.Sprintf("CPU pressure %.1f%% >= 85.0%% (protecting neighbor latency)", snap.CPUSomeAvg10)
		return snap
	}
	if minDiskFreeBytes > 0 && snap.DiskFreeBytes > 0 && snap.DiskFreeBytes < minDiskFreeBytes {
		snap.AdmitBuilds = false
		snap.AdmissionReason = fmt.Sprintf("low disk headroom %d MB < %d MB minimum", snap.DiskFreeMB, minDiskFreeBytes/(1024*1024))
		return snap
	}
	return snap
}

// ReadHostPressure reads live /proc/pressure/{memory,cpu} and filesystem free space.
func ReadHostPressure(dataDir string, minDiskFreeBytes uint64) PressureSnapshot {
	var snap PressureSnapshot
	if memRaw, err := os.ReadFile("/proc/pressure/memory"); err == nil {
		snap.Available = true
		snap.MemSomeAvg10, snap.MemSomeAvg60, snap.MemFullAvg10 = ParsePSI(string(memRaw))
	}
	if cpuRaw, err := os.ReadFile("/proc/pressure/cpu"); err == nil {
		snap.Available = true
		snap.CPUSomeAvg10, snap.CPUSomeAvg60, _ = ParsePSI(string(cpuRaw))
	}
	if dataDir == "" {
		dataDir = "/"
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(dataDir, &st); err == nil {
		snap.DiskFreeBytes = st.Bavail * uint64(st.Bsize)
		snap.DiskFreeMB = snap.DiskFreeBytes / (1024 * 1024)
	}
	return EvaluateBuildAdmission(snap, minDiskFreeBytes)
}

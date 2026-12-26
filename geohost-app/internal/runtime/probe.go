package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// RouteProbeResult captures the outcome of a single synthetic HTTP check.
type RouteProbeResult struct {
	Path        string `json:"path"`
	Status      int    `json:"status"`
	LatencyMS   int64  `json:"latency_ms"`
	ContentType string `json:"content_type,omitempty"`
	Title       string `json:"title,omitempty"`
	ErrorHint   string `json:"error_hint,omitempty"`
	OK          bool   `json:"ok"`
}

// SyntheticProbeReport summarizes post-deploy or on-demand HTTP health probes.
type SyntheticProbeReport struct {
	CheckedAt time.Time          `json:"checked_at"`
	OK        bool               `json:"ok"`
	Summary   string             `json:"summary"`
	Routes    []RouteProbeResult `json:"routes"`
}

var htmlTitleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// RunSyntheticProbe performs read-only HTTP checks against "/" and common health
// endpoints on 127.0.0.1:<port> so broken SSR/503 responses are surfaced immediately.
func RunSyntheticProbe(ctx context.Context, port int) SyntheticProbeReport {
	report := SyntheticProbeReport{
		CheckedAt: time.Now().UTC(),
		OK:        false,
		Routes:    make([]RouteProbeResult, 0, 3),
	}
	if port <= 0 {
		report.Summary = "No upstream runtime port assigned"
		return report
	}

	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// Always probe root "/"
	rootRes := probeOne(ctx, client, port, "/")
	report.Routes = append(report.Routes, rootRes)
	report.OK = rootRes.OK

	// Probe common health routes (include only if endpoint exists, i.e., status != 404)
	for _, path := range []string{"/api/health", "/health", "/healthz"} {
		res := probeOne(ctx, client, port, path)
		if res.Status == http.StatusNotFound || (res.Status == 0 && res.ErrorHint != "") {
			continue
		}
		report.Routes = append(report.Routes, res)
		if !res.OK {
			report.OK = false
		}
		break
	}

	if rootRes.OK {
		report.Summary = fmt.Sprintf("Healthy: / returned %d in %dms", rootRes.Status, rootRes.LatencyMS)
		for _, r := range report.Routes[1:] {
			if !r.OK {
				report.Summary = fmt.Sprintf("Degraded: %s returned %d", r.Path, r.Status)
				if r.ErrorHint != "" {
					report.Summary += " (" + r.ErrorHint + ")"
				}
				break
			}
		}
	} else if rootRes.Status > 0 {
		report.Summary = fmt.Sprintf("Warning: / returned HTTP %d", rootRes.Status)
		if rootRes.ErrorHint != "" {
			report.Summary += " (" + rootRes.ErrorHint + ")"
		}
	} else {
		report.Summary = "Unreachable: " + rootRes.ErrorHint
	}
	return report
}

func probeOne(ctx context.Context, client *http.Client, port int, path string) RouteProbeResult {
	res := RouteProbeResult{Path: path}
	url := fmt.Sprintf("http://127.0.0.1:%d%s", port, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		res.ErrorHint = err.Error()
		return res
	}
	start := time.Now()
	resp, err := client.Do(req)
	res.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		res.ErrorHint = err.Error()
		return res
	}
	defer resp.Body.Close()

	res.Status = resp.StatusCode
	res.ContentType = resp.Header.Get("Content-Type")
	res.OK = resp.StatusCode >= 200 && resp.StatusCode < 400

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	bodyStr := string(body)

	if strings.Contains(strings.ToLower(res.ContentType), "text/html") {
		if m := htmlTitleRe.FindStringSubmatch(bodyStr); len(m) > 1 {
			t := strings.TrimSpace(strings.ReplaceAll(m[1], "\n", " "))
			if len(t) > 100 {
				t = t[:100]
			}
			res.Title = t
		}
	}

	if !res.OK {
		if strings.Contains(strings.ToLower(res.ContentType), "application/json") {
			var obj map[string]any
			if json.Unmarshal(body, &obj) == nil {
				for _, k := range []string{"error", "message", "detail"} {
					if v, ok := obj[k].(string); ok && strings.TrimSpace(v) != "" {
						res.ErrorHint = truncateStr(strings.TrimSpace(v), 120)
						break
					}
				}
			}
		} else if res.Title != "" {
			res.ErrorHint = res.Title
		}
	}
	return res
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

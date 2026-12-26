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
	CheckedAt     time.Time          `json:"checked_at"`
	OK            bool               `json:"ok"`
	Summary       string             `json:"summary"`
	AssetsChecked int                `json:"assets_checked"`
	AssetsFailed  int                `json:"assets_failed"`
	BlankScreen   bool               `json:"blank_screen"`
	Routes        []RouteProbeResult `json:"routes"`
}

var (
	htmlTitleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	scriptTagRe = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`)
	styleTagRe  = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`)
	htmlTagRe   = regexp.MustCompile(`(?s)<[^>]+>`)
	assetHrefRe = regexp.MustCompile(`(?i)<link[^>]+rel=["']stylesheet["'][^>]+href=["'](/[^"']+)["']`)
	assetSrcRe  = regexp.MustCompile(`(?i)<script[^>]+src=["'](/[^"']+)["']`)
)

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

	// Always probe root "/" + verify SSR integrity & referenced same-origin assets
	rootRes, rootBody := probeOneWithBody(ctx, client, port, "/")
	report.Routes = append(report.Routes, rootRes)
	report.OK = rootRes.OK

	if rootRes.OK && strings.Contains(strings.ToLower(rootRes.ContentType), "text/html") && len(rootBody) > 0 {
		bodyText := scriptTagRe.ReplaceAllString(rootBody, " ")
		bodyText = styleTagRe.ReplaceAllString(bodyText, " ")
		bodyText = htmlTagRe.ReplaceAllString(bodyText, " ")
		if len(strings.TrimSpace(bodyText)) == 0 {
			report.BlankScreen = true
			report.OK = false
		}
		if strings.Contains(rootBody, "__next_error__") || strings.Contains(rootBody, "NEXT_HTTP_ERROR_FALLBACK") {
			report.OK = false
			if rootRes.ErrorHint == "" {
				report.Routes[0].ErrorHint = "Next.js error boundary rendered"
			}
		}
		seen := map[string]bool{}
		var assets []string
		for _, re := range []*regexp.Regexp{assetHrefRe, assetSrcRe} {
			for _, m := range re.FindAllStringSubmatch(rootBody, -1) {
				if len(m) > 1 && !strings.HasPrefix(m[1], "//") && !seen[m[1]] {
					seen[m[1]] = true
					assets = append(assets, m[1])
					if len(assets) >= 12 {
						break
					}
				}
			}
		}
		for _, a := range assets {
			ares := probeOne(ctx, client, port, a)
			report.AssetsChecked++
			if !ares.OK {
				report.AssetsFailed++
				report.OK = false
			} else if strings.HasSuffix(strings.ToLower(a), ".css") && strings.Contains(strings.ToLower(ares.ContentType), "text/html") {
				report.AssetsFailed++
				report.OK = false
			} else if strings.HasSuffix(strings.ToLower(a), ".js") && strings.Contains(strings.ToLower(ares.ContentType), "text/html") {
				report.AssetsFailed++
				report.OK = false
			}
		}
	}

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

	if report.BlankScreen {
		report.Summary = "Warning: / rendered empty visible HTML (possible blank screen / failed SSR)"
	} else if report.AssetsFailed > 0 {
		report.Summary = fmt.Sprintf("Degraded: %d/%d static CSS/JS asset(s) failed or returned wrong MIME", report.AssetsFailed, report.AssetsChecked)
	} else if rootRes.OK {
		report.Summary = fmt.Sprintf("Healthy: / returned %d in %dms", rootRes.Status, rootRes.LatencyMS)
		if report.AssetsChecked > 0 {
			report.Summary += fmt.Sprintf(" (%d/%d assets OK)", report.AssetsChecked, report.AssetsChecked)
		}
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
	res, _ := probeOneWithBody(ctx, client, port, path)
	return res
}

func probeOneWithBody(ctx context.Context, client *http.Client, port int, path string) (RouteProbeResult, string) {
	res := RouteProbeResult{Path: path}
	url := fmt.Sprintf("http://127.0.0.1:%d%s", port, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		res.ErrorHint = err.Error()
		return res, ""
	}
	start := time.Now()
	resp, err := client.Do(req)
	res.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		res.ErrorHint = err.Error()
		return res, ""
	}
	defer resp.Body.Close()

	res.Status = resp.StatusCode
	res.ContentType = resp.Header.Get("Content-Type")
	res.OK = resp.StatusCode >= 200 && resp.StatusCode < 400

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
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
	return res, bodyStr
}

func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

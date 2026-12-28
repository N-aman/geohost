// Package edgeproxy implements the GeoHost v4.0 dynamic edge proxy sitting
// behind Nginx for dynamic containers and local tunnels. It provides:
//   - Hard real-time RPM & egress bandwidth circuit breakers with exact byte metering
//   - Scale-to-zero cold-start interception with singleflight container wake-up
//   - Weighted Canary traffic splitting (stable vs canary track)
//   - ngrok-style local CLI reverse tunnel forwarding
package edgeproxy

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"geohost/internal/breaker"
	"geohost/internal/db"
	"geohost/internal/deploy"
	"geohost/internal/runtime"
)

type Proxy struct {
	DB      *db.DB
	Runtime *runtime.Manager
	Breaker *breaker.Manager
	Tunnels *runtime.TunnelHub
	Errors  *ErrorRing
	Assets  *AssetCache
	Metrics *MetricsRing
	Canary     *CanaryController
	Capture    *CaptureStore
	AutoBeacon *AutoBeaconStore
	CrashLoop  *runtime.CrashLoopGuard
	Routing    *RoutingStore
	Bulkhead   *Bulkhead
	SF         *Singleflight
	DataDir    string

	transport *http.Transport
	touchMu   sync.Mutex
	lastTouch map[int64]time.Time
	wakeMu    sync.Mutex
	waking    map[int64]*wakeCall
	baseDom   string
}

type wakeCall struct {
	done chan struct{}
	err  error
}

// newPooledTransport builds a shared loopback-tuned HTTP transport with keepalive
// connection reuse so dynamic requests avoid per-request socket/dial overhead.
func newPooledTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   3 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	return &http.Transport{
		Proxy:                 nil, // Direct loopback only; never route through HTTP_PROXY
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   64,
		MaxConnsPerHost:       128,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

func New(database *db.DB, rt *runtime.Manager, brk *breaker.Manager, tunnels *runtime.TunnelHub, baseDomain string) *Proxy {
	p := &Proxy{
		DB:         database,
		Runtime:    rt,
		Breaker:    brk,
		Tunnels:    tunnels,
		Errors:     NewErrorRing(),
		Assets:     NewAssetCache(),
		Metrics:    NewMetricsRing(),
		Canary:     NewCanaryController(),
		Capture:    NewCaptureStore(),
		AutoBeacon: NewAutoBeaconStore(),
		CrashLoop:  runtime.NewCrashLoopGuard(),
		Routing:    NewRoutingStore(),
		Bulkhead:   NewBulkhead(defaultMaxInflightPerProject),
		SF:         NewSingleflight(),
		transport:  newPooledTransport(),
		lastTouch:  make(map[int64]time.Time),
		waking:     make(map[int64]*wakeCall),
		baseDom:    strings.ToLower(strings.TrimSpace(baseDomain)),
	}
	// Restore persisted breaker egress/trip state on startup
	if seeds, err := database.ListAllBreakerSeeds(); err == nil {
		for _, s := range seeds {
			brk.Seed(s.ProjectID, s.EgressBytesTotal, s.BreakerTripped, s.BreakerTripReason)
		}
	}
	// Restore persisted opt-in capture toggles
	if ids, err := database.ListCaptureEnabledProjects(); err == nil {
		for _, id := range ids {
			p.Capture.SetEnabled(id, true)
		}
	}
	// Restore persisted one-click auto-beacon toggles
	if ids, err := database.ListAutoBeaconProjects(); err == nil {
		for _, id := range ids {
			p.AutoBeacon.SetEnabled(id, true)
		}
	}
	// Restore persisted geohost.toml redirect/header rules
	if cfgs, err := database.ListProjectsWithConfigTOML(); err == nil {
		for id, raw := range cfgs {
			if parsed, perr := deploy.ParseGeoHostTOML(raw); perr == nil {
				p.Routing.Set(id, parsed)
			}
		}
	}
	return p
}

type countingWriter struct {
	http.ResponseWriter
	bytes  int64
	status int
}

func (cw *countingWriter) WriteHeader(code int) {
	cw.status = code
	cw.ResponseWriter.WriteHeader(code)
}

func (cw *countingWriter) Write(p []byte) (int, error) {
	if cw.status == 0 {
		cw.status = http.StatusOK
	}
	n, err := cw.ResponseWriter.Write(p)
	atomic.AddInt64(&cw.bytes, int64(n))
	return n, err
}

func (cw *countingWriter) Flush() {
	if fl, ok := cw.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

// ServeHTTP handles dynamic requests forwarded from Nginx via /_edge/proxy/{projectID}/...
// or tunnel requests forwarded via X-Original-Host.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reqID := EnsureRequestID(r)
	w.Header().Set("X-Request-Id", reqID)
	// Strip spoofable internal control headers that must never be trusted from inbound traffic
	SanitizeInboundHeaders(r.Header)

	origHost := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Host")))
	if origHost == "" {
		origHost = strings.ToLower(strings.TrimSpace(r.Host))
	}
	if idx := strings.Index(origHost, ":"); idx > 0 {
		origHost = origHost[:idx]
	}

	// 1. Check active ngrok-style local CLI tunnel first
	if p.Tunnels != nil && strings.HasSuffix(origHost, "."+p.baseDom) {
		sub := strings.TrimSuffix(origHost, "."+p.baseDom)
		if p.Tunnels.Forward(sub, w, r, 30*time.Second) {
			return
		}
	}

	// 2. Resolve project ID from Nginx X-Project-Id header or query/host
	projectID, _ := strconv.ParseInt(r.Header.Get("X-Project-Id"), 10, 64)
	if projectID <= 0 {
		if route, err := p.resolveHost(origHost); err == nil && route != nil {
			projectID = route.ID
		}
	}
	if projectID <= 0 {
		http.Error(w, "project not found", http.StatusBadGateway)
		return
	}

	project, err := p.DB.GetProjectDetail(projectID)
	if err != nil || project == nil {
		http.Error(w, "project not found", http.StatusNotFound)
		return
	}
	if project.Status != "approved" {
		http.Error(w, "project offline", http.StatusForbidden)
		return
	}

	sysCfg, _ := p.DB.GetSystemsConfig(projectID)
	if sysCfg == nil {
		sysCfg = &db.SystemsConfig{ProjectID: projectID, BreakerAction: "fallback"}
	}
	pol := breaker.Policy{
		MaxRequestsPerMin: sysCfg.MaxRequestsPerMin,
		MaxEgressMB:       sysCfg.MaxEgressMB,
		Action:            sysCfg.BreakerAction,
	}

	// 3. Real-Time Cost / RPM / Egress Circuit Breaker check
	if p.Breaker != nil {
		allow := p.Breaker.CheckAndCount(projectID, pol)
		if !allow.Allowed {
			if allow.NewlyTripped {
				snap := p.Breaker.Snapshot(projectID)
				p.DB.SaveBreakerState(projectID, snap.EgressBytes, true, allow.Reason)
				p.DB.RecordAuditLog(&projectID, "breaker.tripped", nil, allow.Reason)
				if pol.Action == "suspend" && project.RuntimeContainerID != "" && p.Runtime != nil {
					go func(cid string) {
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						_ = p.Runtime.StopContainer(ctx, cid)
						_ = p.DB.SetProjectRuntime(projectID, cid, project.RuntimePort, "stopped")
					}(project.RuntimeContainerID)
				}
			}
			serveCircuitBreakerResponse(w, allow.StatusCode, project.Subdomain, allow.Reason, pol.Action)
			return
		}
	}

	// 3b. geohost.toml edge redirect rules (instant edge response, zero container hit)
	if p.Routing != nil {
		if dest, status, matched := p.Routing.MatchRedirect(projectID, r.URL.Path); matched {
			w.Header().Set("X-GeoHost-Redirect", "rule")
			ApplyResponseHardening(w.Header())
			http.Redirect(w, r, dest, status)
			if p.Metrics != nil {
				p.Metrics.Record(projectID, r.URL.Path, status, 0, 0, false, false)
			}
			return
		}
	}

	// 3c. Static site with geohost.toml custom headers: apply headers in memory,
	// then hand body transfer right back to Nginx sendfile() via X-Accel-Redirect.
	if project.ProjectType != "dynamic" {
		p.serveStaticAccel(w, r, project)
		return
	}

	// 4. Per-project concurrency bulkhead (isolates slow/wedged containers from neighbors)
	if p.Bulkhead != nil {
		allowed, release := p.Bulkhead.Acquire(projectID)
		if !allowed {
			w.Header().Set("Retry-After", "1")
			w.Header().Set("X-GeoHost-Edge-Error", "concurrency_limit")
			ApplyResponseHardening(w.Header())
			http.Error(w, "project concurrency limit reached; retry shortly", http.StatusServiceUnavailable)
			return
		}
		defer release()
	}

	// 4b. Scale-to-Zero Cold Start Wake-Up (singleflight coalescing + crash-loop backoff guard)
	if (project.RuntimeStatus == "sleeping" || project.RuntimeStatus == "paused") && project.RuntimeContainerID != "" && p.Runtime != nil {
		if allowed, retryAfter, _ := p.CrashLoop.ShouldAllowRestart(projectID); !allowed {
			secs := int(retryAfter.Seconds()) + 1
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			w.Header().Set("X-GeoHost-Edge-Error", "crash_loop_backoff")
			ApplyResponseHardening(w.Header())
			http.Error(w, "container temporarily backed off after repeated wake failures", http.StatusServiceUnavailable)
			return
		}
		isLeader, err := p.wakeContainer(r.Context(), project)
		if err != nil {
			slog.Warn("edgeproxy cold-start wake failed", "project_id", projectID, "err", err)
			if isLeader {
				if runtime.IsContainerNotFound(err) {
					_ = p.DB.SetProjectRuntime(projectID, "", project.RuntimePort, "missing")
					p.DB.RecordAuditLog(&projectID, "runtime.container_missing", nil, err.Error())
				}
				if tripped, st := p.CrashLoop.RecordFailure(projectID, err); tripped {
					p.DB.RecordAuditLog(&projectID, "runtime.crash_loop_open", nil, fmt.Sprintf("failures=%d err=%s", st.Failures, st.LastError))
				}
			}
			http.Error(w, "failed waking idle container", http.StatusBadGateway)
			return
		}
		if isLeader {
			p.CrashLoop.RecordSuccess(projectID)
		}
		w.Header().Set("X-GeoHost-Cold-Start", project.RuntimeStatus+"->woke")
	}

	// Throttled idle activity update (at most 1 SQLite write per project per 30s —
	// eliminates unbounded per-request goroutine storms and SQLITE_BUSY contention).
	p.maybeTouchProject(projectID)

	// 5. Canary Traffic Splitting (weighted routing between stable & canary)
	targetPort := project.RuntimePort
	track := "stable"
	canaryForced := false
	if sysCfg.CanaryPort > 0 && sysCfg.CanaryWeight > 0 {
		if cookie, err := r.Cookie("geohost_canary"); err == nil && cookie.Value == "1" {
			targetPort = sysCfg.CanaryPort
			track = "canary"
			canaryForced = true
		} else if r.Header.Get("X-GeoHost-Canary") == "1" {
			targetPort = sysCfg.CanaryPort
			track = "canary"
			canaryForced = true
		} else if rand.Intn(100) < sysCfg.CanaryWeight {
			targetPort = sysCfg.CanaryPort
			track = "canary"
		}
	}
	if targetPort <= 0 {
		http.Error(w, "dynamic container upstream unavailable", http.StatusBadGateway)
		return
	}

	targetURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", targetPort))
	if err != nil {
		http.Error(w, "invalid upstream target", http.StatusInternalServerError)
		return
	}

	// Safe read-only shadow mirroring (GET/HEAD/OPTIONS only) when canary track is live
	if p.Canary != nil && track == "stable" && sysCfg.CanaryPort > 0 && sysCfg.CanaryWeight > 0 {
		if shadowURL, sErr := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", sysCfg.CanaryPort)); sErr == nil {
			p.Canary.MaybeMirror(projectID, shadowURL, origHost, r)
		}
	}

	// 6. Edge Asset Cache HIT check for immutable GET assets (skip authenticated requests to prevent cross-user leaks)
	cacheKey := ""
	reqHasAuth := r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != ""
	if r.Method == http.MethodGet && !reqHasAuth && p.Assets != nil && IsCacheableAsset(r.URL.Path, "") {
		cacheKey = fmt.Sprintf("%d:%s", projectID, r.URL.Path)
		if item, ok := p.Assets.Get(cacheKey); ok {
			p.serveCachedAsset(w, r, projectID, track, item, "HIT")
			return
		}
		// Singleflight coalescing on cache miss: concurrent identical GETs share one upstream fetch.
		if p.SF != nil {
			sfVal, sfErr, shared := p.SF.Do(cacheKey, func() ([]byte, error) {
				if item, ok := p.Assets.Get(cacheKey); ok {
					return item.body, nil
				}
				sfCtx, sfCancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer sfCancel()
				fetchReq, err := http.NewRequestWithContext(sfCtx, http.MethodGet, targetURL.String()+r.URL.RequestURI(), nil)
				if err != nil {
					return nil, err
				}
				fetchReq.Host = origHost
				fetchReq.Header.Set("X-Forwarded-Host", origHost)
				fetchReq.Header.Set("X-Request-Id", reqID)
				client := &http.Client{Transport: p.transport, Timeout: 15 * time.Second}
				resp, err := client.Do(fetchReq)
				if err != nil {
					return nil, err
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Encoding") != "" ||
					strings.Contains(strings.ToLower(resp.Header.Get("Cache-Control")), "private") ||
					strings.Contains(strings.ToLower(resp.Header.Get("Cache-Control")), "no-store") ||
					resp.Header.Get("Set-Cookie") != "" {
					return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
				}
				body, err := io.ReadAll(io.LimitReader(resp.Body, maxEdgeCacheEntryBytes+1))
				if err != nil || len(body) > maxEdgeCacheEntryBytes {
					return nil, fmt.Errorf("asset exceeds cache cap")
				}
				p.Assets.Set(cacheKey, body, resp.Header.Get("Content-Type"), resp.Header.Get("Cache-Control"), resp.Header.Get("ETag"))
				return body, nil
			})
			if sfErr == nil && len(sfVal) > 0 {
				if item, ok := p.Assets.Get(cacheKey); ok {
					label := "MISS"
					if shared {
						label = "COALESCED"
					}
					p.serveCachedAsset(w, r, projectID, track, item, label)
					return
				}
			}
			// stale-if-error fallback when upstream failed or returned 5xx
			if sfErr != nil {
				if stale, ok := p.Assets.GetStale(cacheKey); ok {
					p.serveCachedAsset(w, r, projectID, track, stale, "STALE-IF-ERROR")
					return
				}
			}
		}
	}

	// 7. Reverse proxy with exact egress byte metering, asset caching, opt-in capture, and 4xx/5xx error ring
	reqStart := time.Now()
	autoBeaconOn := p.AutoBeacon != nil && p.AutoBeacon.IsEnabled(projectID) && r.Method == http.MethodGet
	captureOn := p.Capture != nil && p.Capture.IsEnabled(projectID)
	var capReqBody string
	var capReqTrunc bool
	if captureOn && r.Body != nil {
		rawReq, rErr := io.ReadAll(io.LimitReader(r.Body, maxCaptureReqBody+1))
		if rErr == nil {
			origReqBody := r.Body
			if len(rawReq) > maxCaptureReqBody {
				capReqBody = string(rawReq[:maxCaptureReqBody])
				capReqTrunc = true
				r.Body = struct {
					io.Reader
					io.Closer
				}{Reader: io.MultiReader(bytes.NewReader(rawReq), origReqBody), Closer: origReqBody}
			} else {
				capReqBody = string(rawReq)
				_ = origReqBody.Close()
				r.Body = io.NopCloser(bytes.NewReader(rawReq))
			}
		}
	}
	var capRespBuf bytes.Buffer
	var capRespHdr http.Header
	cw := &countingWriter{ResponseWriter: w}
	rp := httputil.NewSingleHostReverseProxy(targetURL)
	if p.transport != nil {
		rp.Transport = p.transport
	}
	// Flush immediately so SSE (text/event-stream) and AI token streams never stall in buffers.
	rp.FlushInterval = -1
	origDirector := rp.Director
	rp.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = origHost
		req.Header.Set("X-Forwarded-Host", origHost)
		req.Header.Set("X-Request-Id", reqID)
		req.Header.Set("X-GeoHost-Track", track)
		if autoBeaconOn {
			// Request uncompressed HTML over loopback so injection needs zero CPU decompression;
			// Cloudflare Tunnel compresses responses at the edge for end users.
			req.Header.Del("Accept-Encoding")
		}
	}
	rp.ModifyResponse = func(resp *http.Response) error {
		resp.Header.Set("X-GeoHost-Track", track)
		// Avoid duplicating X-Request-Id since httputil copies resp.Header via Add onto w.Header().
		resp.Header.Del("X-Request-Id")
		ApplyResponseHardening(resp.Header)
		ApplyEdgeCacheHints(r.URL.Path, resp.Header)
		if p.Routing != nil {
			p.Routing.ApplyCustomHeaders(projectID, r.URL.Path, resp.Header)
		}
		if autoBeaconOn && resp.StatusCode == http.StatusOK && resp.Header.Get("Content-Encoding") == "" &&
			strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
			htmlBody, hErr := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
			if hErr == nil && len(htmlBody) <= 4*1024*1024 {
				_ = resp.Body.Close()
				injected, didInject := InjectBeaconHTML(htmlBody, project.Subdomain)
				if didInject {
					resp.Header.Set("X-GeoHost-Beacon", "injected")
				}
				resp.Body = io.NopCloser(bytes.NewReader(injected))
				resp.ContentLength = int64(len(injected))
				resp.Header.Set("Content-Length", strconv.Itoa(len(injected)))
				resp.Header.Del("Transfer-Encoding")
			} else if hErr == nil {
				origB := resp.Body
				resp.Body = struct {
					io.Reader
					io.Closer
				}{Reader: io.MultiReader(bytes.NewReader(htmlBody), origB), Closer: origB}
			}
		}
		if captureOn {
			capRespHdr = resp.Header.Clone()
			ct := strings.ToLower(resp.Header.Get("Content-Type"))
			if resp.Header.Get("Content-Encoding") == "" &&
				(strings.Contains(ct, "json") || strings.Contains(ct, "text/") || strings.Contains(ct, "xml") || strings.Contains(ct, "javascript")) {
				peek, pErr := io.ReadAll(io.LimitReader(resp.Body, maxCaptureRespBody+1))
				if pErr == nil {
					if len(peek) > maxCaptureRespBody {
						capRespBuf.Write(peek[:maxCaptureRespBody])
					} else {
						capRespBuf.Write(peek)
					}
					origRespBody := resp.Body
					resp.Body = struct {
						io.Reader
						io.Closer
					}{Reader: io.MultiReader(bytes.NewReader(peek), origRespBody), Closer: origRespBody}
				}
			}
		}
		respCC := strings.ToLower(resp.Header.Get("Cache-Control"))
		respPrivate := strings.Contains(respCC, "private") || strings.Contains(respCC, "no-store") ||
			resp.Header.Get("Set-Cookie") != ""
		if r.Method == http.MethodGet && !reqHasAuth && !respPrivate && resp.StatusCode == http.StatusOK && p.Assets != nil &&
			resp.Header.Get("Content-Encoding") == "" &&
			IsCacheableAsset(r.URL.Path, resp.Header.Get("Cache-Control")) &&
			(resp.ContentLength == -1 || (resp.ContentLength > 0 && resp.ContentLength <= maxEdgeCacheEntryBytes)) {
			body, err := io.ReadAll(io.LimitReader(resp.Body, maxEdgeCacheEntryBytes+1))
			if err == nil && len(body) <= maxEdgeCacheEntryBytes {
				_ = resp.Body.Close()
				key := cacheKey
				if key == "" {
					key = fmt.Sprintf("%d:%s", projectID, r.URL.Path)
				}
				p.Assets.Set(key, body, resp.Header.Get("Content-Type"), resp.Header.Get("Cache-Control"), resp.Header.Get("ETag"))
				resp.Header.Set("X-GeoHost-Edge-Cache", "MISS")
				resp.Body = io.NopCloser(bytes.NewReader(body))
				resp.ContentLength = int64(len(body))
				resp.Header.Del("Transfer-Encoding")
			} else {
				// Exceeds per-entry cap: stream full body seamlessly without truncation
				origBody := resp.Body
				resp.Body = struct {
					io.Reader
					io.Closer
				}{
					Reader: io.MultiReader(bytes.NewReader(body), origBody),
					Closer: origBody,
				}
			}
		}
		return nil
	}
	var lastProxyErr error
	shouldRetry := false
	rp.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, proxyErr error) {
		lastProxyErr = proxyErr
		if !shouldRetry && isTransientDialErr(proxyErr) && isIdempotentMethod(req.Method) {
			shouldRetry = true
			return
		}
		cw.status = http.StatusBadGateway
		rw.Header().Set("X-GeoHost-Edge-Error", "upstream_unreachable")
		http.Error(rw, "upstream unreachable", http.StatusBadGateway)
	}
	rp.ServeHTTP(cw, r)
	if shouldRetry && lastProxyErr != nil {
		// Cold-start / restart wake race: briefly wait for TCP readiness (and kick container
		// start if Docker stopped it behind our back) before retrying the idempotent request once.
		if allowed, retryAfter, _ := p.CrashLoop.ShouldAllowRestart(projectID); !allowed {
			secs := int(retryAfter.Seconds()) + 1
			cw.status = http.StatusServiceUnavailable
			w.Header().Set("Retry-After", strconv.Itoa(secs))
			w.Header().Set("X-GeoHost-Edge-Error", "crash_loop_backoff")
			http.Error(w, "container temporarily backed off after repeated failures", http.StatusServiceUnavailable)
		} else {
			slog.Warn("edgeproxy transient dial error; waiting for upstream readiness", "project_id", projectID, "port", targetPort, "err", lastProxyErr)
			if project.RuntimeContainerID != "" && p.Runtime != nil && track == "stable" {
				if startErr := p.Runtime.StartContainer(r.Context(), project.RuntimeContainerID); startErr != nil {
					slog.Warn("edgeproxy retry start failed", "project_id", projectID, "err", startErr)
					if runtime.IsContainerNotFound(startErr) {
						_ = p.DB.SetProjectRuntime(projectID, "", project.RuntimePort, "missing")
						p.DB.RecordAuditLog(&projectID, "runtime.container_missing", nil, startErr.Error())
					}
					lastProxyErr = startErr
				}
			}
			if waitPortReady(r.Context(), targetPort, 15*time.Second) {
				p.CrashLoop.RecordSuccess(projectID)
				shouldRetry = false
				lastProxyErr = nil
				cw.status = 0
				rp.ErrorHandler = func(rw http.ResponseWriter, _ *http.Request, proxyErr error) {
					cw.status = http.StatusBadGateway
					rw.Header().Set("X-GeoHost-Edge-Error", "upstream_unreachable")
					http.Error(rw, "upstream unreachable", http.StatusBadGateway)
				}
				rp.ServeHTTP(cw, r)
			} else {
				if tripped, st := p.CrashLoop.RecordFailure(projectID, lastProxyErr); tripped {
					p.DB.RecordAuditLog(&projectID, "runtime.crash_loop_open", nil, fmt.Sprintf("failures=%d err=%s", st.Failures, st.LastError))
				}
				cw.status = http.StatusBadGateway
				w.Header().Set("X-GeoHost-Edge-Error", "upstream_wake_timeout")
				http.Error(w, "upstream waking timeout", http.StatusBadGateway)
			}
		}
	}

	// Record anonymized 4xx/5xx error metadata + bounded real-time latency/path metrics
	sent := atomic.LoadInt64(&cw.bytes)
	latMS := time.Since(reqStart).Milliseconds()
	if captureOn {
		p.Capture.Record(CapturedRequest{
			ProjectID:     projectID,
			Method:        r.Method,
			Path:          r.URL.Path,
			Query:         r.URL.RawQuery,
			Host:          origHost,
			Track:         track,
			ReqHeaders:    CaptureHTTPHeaders(r.Header),
			ReqBody:       capReqBody,
			ReqTruncated:  capReqTrunc,
			ReqContentTyp: r.Header.Get("Content-Type"),
			Status:        cw.status,
			LatencyMS:     latMS,
			RespHeaders:   CaptureHTTPHeaders(capRespHdr),
			RespBody:      capRespBuf.String(),
			RespBytes:     sent,
		})
	}
	if p.Metrics != nil {
		p.Metrics.Record(projectID, r.URL.Path, cw.status, latMS, sent, false, cacheKey != "")
	}
	// Closed-loop autonomous canary error-budget evaluator (exclude manually forced canary hits
	// so anonymous header/cookie probes cannot trip auto-rollback).
	if p.Canary != nil && !canaryForced {
		if shouldRollback, why := p.Canary.Record(projectID, track, cw.status); shouldRollback {
			go func(pid int64, reason string) {
				zero := 0
				_ = p.DB.UpdateSystemsConfig(pid, db.SystemsConfigUpdate{CanaryWeight: &zero})
				p.DB.RecordAuditLog(&pid, "canary.auto_rollback", nil, reason)
				slog.Warn("edgeproxy canary auto-rollback", "project_id", pid, "reason", reason)
			}(projectID, why)
		}
	}
	if p.Errors != nil && cw.status >= 400 {
		p.Errors.Record(projectID, ErrorEvent{
			Timestamp: time.Now().UTC(),
			Method:    r.Method,
			Path:      sanitizeRequestPath(r.URL),
			Status:    cw.status,
			LatencyMS: latMS,
			Bytes:     sent,
			Track:     track,
			UserAgent: r.Header.Get("User-Agent"),
		})
	}

	// Record egress bytes after response finishes
	if p.Breaker != nil {
		if sent > 0 {
			tripped, total := p.Breaker.RecordEgress(projectID, sent, pol)
			if tripped {
				p.DB.SaveBreakerState(projectID, total, true, "Hard egress bandwidth cap exceeded")
				p.DB.RecordAuditLog(&projectID, "breaker.tripped", nil, fmt.Sprintf("egress_bytes=%d", total))
			} else if total%(256*1024) < sent {
				// Persist periodically every ~256KB to minimize SQLite write contention
				go p.DB.SaveBreakerState(projectID, total, false, "")
			}
		}
	}
}

func (p *Proxy) wakeContainer(ctx context.Context, project *db.ProjectDetail) (bool, error) {
	p.wakeMu.Lock()
	if wc, ok := p.waking[project.ID]; ok {
		p.wakeMu.Unlock()
		select {
		case <-wc.done:
			return false, wc.err
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	wc := &wakeCall{done: make(chan struct{})}
	p.waking[project.ID] = wc
	p.wakeMu.Unlock()

	defer func() {
		p.wakeMu.Lock()
		delete(p.waking, project.ID)
		p.wakeMu.Unlock()
		close(wc.done)
	}()

	wctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if project.RuntimeStatus == "paused" {
		slog.Info("edgeproxy unpausing cgroup-frozen container", "container_id", project.RuntimeContainerID, "subdomain", project.Subdomain, "project_id", project.ID)
		if err := p.Runtime.UnpauseContainer(wctx, project.RuntimeContainerID); err != nil {
			wc.err = err
			return true, err
		}
	} else {
		slog.Info("edgeproxy waking sleeping container", "container_id", project.RuntimeContainerID, "subdomain", project.Subdomain, "project_id", project.ID)
		if err := p.Runtime.StartContainer(wctx, project.RuntimeContainerID); err != nil {
			wc.err = err
			return true, err
		}
		if err := runtime.WaitHealthy(wctx, project.RuntimePort, 25*time.Second); err != nil {
			wc.err = err
			return true, err
		}
	}
	_ = p.DB.SetProjectRuntime(project.ID, project.RuntimeContainerID, project.RuntimePort, "running")
	p.DB.TouchProjectRequest(project.ID)
	p.DB.RecordAuditLog(&project.ID, "runtime.cold_start_wake", nil, project.RuntimeStatus+"->running "+project.RuntimeContainerID)
	return true, nil
}

func (p *Proxy) resolveHost(host string) (*db.ResolvedRoute, error) {
	if strings.HasSuffix(host, "."+p.baseDom) {
		sub := strings.TrimSuffix(host, "."+p.baseDom)
		return p.DB.ResolveBySubdomain(sub)
	}
	return p.DB.ResolveByCustomDomain(host)
}

// serveStaticAccel resolves a safe path inside a static project's approved release,
// applies geohost.toml custom headers + security hardening, and delegates file transfer
// to Nginx sendfile() via X-Accel-Redirect (zero Go file I/O, zero Nginx reload).
func (p *Proxy) serveStaticAccel(w http.ResponseWriter, r *http.Request, project *db.ProjectDetail) {
	relDir := strings.Trim(strings.ReplaceAll(project.StoragePath, "\\", "/"), "/")
	if relDir == "" || strings.Contains(relDir, "..") {
		http.Error(w, "invalid release path", http.StatusInternalServerError)
		return
	}
	cleanURL := path.Clean("/" + r.URL.Path)
	if cleanURL == "/" {
		cleanURL = "/index.html"
	}
	// Verify file exists when DataDir is configured so directories & SPA routes resolve cleanly.
	if p.DataDir != "" {
		base := filepath.Join(p.DataDir, "approved", filepath.FromSlash(relDir))
		realBase, baseErr := filepath.EvalSymlinks(base)
		if baseErr != nil {
			realBase = base
		}
		target := filepath.Join(base, filepath.FromSlash(strings.TrimPrefix(cleanURL, "/")))
		if !strings.HasPrefix(target, base+string(filepath.Separator)) && target != base {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if fi, err := os.Stat(target); err == nil && fi.IsDir() {
			cleanURL = path.Join(cleanURL, "index.html")
			target = filepath.Join(base, filepath.FromSlash(strings.TrimPrefix(cleanURL, "/")))
		}
		if _, err := os.Stat(target); err != nil {
			if project.SPAFallback {
				cleanURL = "/index.html"
				target = filepath.Join(base, "index.html")
			} else {
				http.NotFound(w, r)
				return
			}
		}
		if realTarget, err := filepath.EvalSymlinks(target); err == nil {
			if realTarget != realBase && !strings.HasPrefix(realTarget, realBase+string(filepath.Separator)) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
	}
	if p.Routing != nil {
		p.Routing.ApplyCustomHeaders(project.ID, r.URL.Path, w.Header())
	}
	w.Header().Set("X-GeoHost-Static-Rules", "applied")
	ApplyResponseHardening(w.Header())
	w.Header().Set("X-Accel-Redirect", "/__internal_static/"+relDir+cleanURL)
	w.WriteHeader(http.StatusOK)
	if p.Metrics != nil {
		p.Metrics.Record(project.ID, r.URL.Path, http.StatusOK, 0, 0, false, false)
	}
}

// maybeTouchProject throttles idle-activity DB updates to at most once per 30s per project.
func (p *Proxy) serveCachedAsset(w http.ResponseWriter, r *http.Request, projectID int64, track string, item cachedAsset, cacheLabel string) {
	if item.contentType != "" {
		w.Header().Set("Content-Type", item.contentType)
	}
	if item.cacheControl != "" {
		w.Header().Set("Cache-Control", item.cacheControl)
	}
	if item.etag != "" {
		w.Header().Set("ETag", item.etag)
	}
	w.Header().Set("X-GeoHost-Track", track)
	ApplyEdgeCacheHints(r.URL.Path, w.Header())
	ApplyResponseHardening(w.Header())
	if p.Routing != nil {
		p.Routing.ApplyCustomHeaders(projectID, r.URL.Path, w.Header())
	}
	if cacheLabel == "HIT" && MatchesIfNoneMatch(r.Header.Get("If-None-Match"), item.etag) {
		w.Header().Set("X-GeoHost-Edge-Cache", "HIT-304")
		w.WriteHeader(http.StatusNotModified)
		if p.Metrics != nil {
			p.Metrics.Record(projectID, r.URL.Path, http.StatusNotModified, 0, 0, true, true)
		}
		return
	}
	w.Header().Set("X-GeoHost-Edge-Cache", cacheLabel)
	w.WriteHeader(http.StatusOK)
	n, _ := w.Write(item.body)
	if p.Metrics != nil {
		p.Metrics.Record(projectID, r.URL.Path, http.StatusOK, 0, int64(n), cacheLabel != "MISS", true)
	}
}

func (p *Proxy) maybeTouchProject(projectID int64) {
	if p == nil || p.DB == nil || projectID <= 0 {
		return
	}
	now := time.Now()
	p.touchMu.Lock()
	if last, ok := p.lastTouch[projectID]; ok && now.Sub(last) < 30*time.Second {
		p.touchMu.Unlock()
		return
	}
	p.lastTouch[projectID] = now
	p.touchMu.Unlock()
	go p.DB.TouchProjectRequest(projectID)
}

// CloseIdleConnections releases pooled keepalive sockets during graceful shutdown.
func (p *Proxy) CloseIdleConnections() {
	if p != nil && p.transport != nil {
		p.transport.CloseIdleConnections()
	}
}

func serveCircuitBreakerResponse(w http.ResponseWriter, status int, subdomain, reason, action string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-GeoHost-Circuit-Breaker", "active")
	ApplyResponseHardening(w.Header())
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>GeoHost Circuit Breaker</title>
<style>body{margin:0;background:#111110;color:#f5f5ee;font-family:system-ui,sans-serif;display:grid;place-items:center;min-height:100vh}
.card{max-width:460px;padding:28px;border:1px solid #383d37;border-radius:8px;background:#161716}
h1{font-size:18px;margin:0 0 8px;color:#f59e0b}p{font-size:13px;color:#a0a59e;line-height:1.5;margin:0}</style></head>
<body><div class="card"><h1>Traffic Circuit Breaker Triggered (%d)</h1>
<p><strong>%s</strong> hit its configured hard protection threshold (%s). Action: <code>%s</code>. No runaway overages occurred — the site owner can reset the breaker in the GeoHost dashboard.</p></div></body></html>`,
		status, html.EscapeString(subdomain), html.EscapeString(reason), html.EscapeString(action))
}

// EnsureRequestID returns a validated X-Request-Id from the request or generates a
// fresh 128-bit hex correlation ID when absent or containing unsafe characters.
func EnsureRequestID(r *http.Request) string {
	cur := strings.TrimSpace(r.Header.Get("X-Request-Id"))
	if isValidRequestID(cur) {
		return cur
	}
	var b [16]byte
	if _, err := crand.Read(b[:]); err == nil {
		id := hex.EncodeToString(b[:])
		r.Header.Set("X-Request-Id", id)
		return id
	}
	id := strconv.FormatInt(time.Now().UnixNano(), 16)
	r.Header.Set("X-Request-Id", id)
	return id
}

func isValidRequestID(s string) bool {
	if len(s) < 8 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// SanitizeInboundHeaders strips internal proxy control headers that external clients
// must not spoof (replay suppression, shadow suppression, forced track label).
func SanitizeInboundHeaders(h http.Header) {
	if h == nil {
		return
	}
	h.Del("X-GeoHost-Replay")
	h.Del("X-GeoHost-Shadow")
	h.Del("X-GeoHost-Track")
}

// ApplyResponseHardening removes leaking upstream stack fingerprints and sets
// baseline transport/privacy security headers without overriding stricter app headers.
func ApplyResponseHardening(h http.Header) {
	if h == nil {
		return
	}
	h.Del("X-Powered-By")
	h.Del("Server")
	if h.Get("Strict-Transport-Security") == "" {
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
	if h.Get("X-Content-Type-Options") == "" {
		h.Set("X-Content-Type-Options", "nosniff")
	}
	if h.Get("Referrer-Policy") == "" {
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	}
	if h.Get("Permissions-Policy") == "" {
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
	}
}

func isIdempotentMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

func isTransientDialErr(err error) bool {
	if err == nil {
		return false
	}
	if err == io.EOF {
		return true
	}
	var sysErr syscall.Errno
	if ok := asErrno(err, &sysErr); ok {
		if sysErr == syscall.ECONNREFUSED || sysErr == syscall.ECONNRESET {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "connection reset by peer") ||
		strings.Contains(msg, "eof")
}

func asErrno(err error, target *syscall.Errno) bool {
	for err != nil {
		if se, ok := err.(syscall.Errno); ok {
			*target = se
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// waitPortReady polls http://127.0.0.1:<port>/ until the app itself answers HTTP
// (avoiding false-positive TCP connects against docker-proxy while runsc/Next.js is still booting).
func waitPortReady(ctx context.Context, port int, maxWait time.Duration) bool {
	if port <= 0 {
		return false
	}
	target := fmt.Sprintf("http://127.0.0.1:%d/", port)
	deadline := time.Now().Add(maxWait)
	backoff := 60 * time.Millisecond
	client := &http.Client{
		Timeout: 400 * time.Millisecond,
		Transport: &http.Transport{
			DisableKeepAlives: true,
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	for time.Now().Before(deadline) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err == nil {
			resp, derr := client.Do(req)
			if derr == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(backoff):
		}
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}
	return false
}

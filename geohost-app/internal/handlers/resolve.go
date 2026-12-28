package handlers

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"geohost/internal/analytics"
	"geohost/internal/cache"
	"geohost/internal/db"
	"geohost/internal/edgeproxy"
	"geohost/internal/ratelimit"
	"geohost/internal/runtime"
)

type ResolveDeps struct {
	DB          *db.DB
	Collector   *analytics.Collector
	Cache       *cache.LRUCache
	Limiter     *ratelimit.IPTokenBucketLimiter
	Tunnels     *runtime.TunnelHub
	EdgeRouting *edgeproxy.RoutingStore
	BaseDomain  string
}

// ResolveHandler implements high-concurrency subdomain AND custom-domain resolution
// for Nginx auth_request, supporting both static zero-Go-IO serving and dynamic
// containerized reverse proxying.
func ResolveHandler(deps ResolveDeps) http.HandlerFunc {
	baseDomain := strings.ToLower(strings.TrimSpace(deps.BaseDomain))
	if baseDomain == "" {
		baseDomain = "geohost.site"
	}

	return func(w http.ResponseWriter, r *http.Request) {
		clientIP := r.Header.Get("CF-Connecting-IP")
		if clientIP == "" {
			clientIP = r.Header.Get("X-Forwarded-For")
			if clientIP == "" {
				clientIP = r.RemoteAddr
			}
		}

		// 1. Algorithmic Token-Bucket Rate Limiter
		if deps.Limiter != nil && !deps.Limiter.Allow(clientIP) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}

		rawHost := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Original-Host")))
		if rawHost == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		// Strip optional port
		if idx := strings.Index(rawHost, ":"); idx > 0 {
			rawHost = rawHost[:idx]
		}

		isCustomDomain := false
		lookupKey := rawHost
		cacheKey := "subdomain:" + rawHost

		if strings.Contains(rawHost, ".") {
			suffix := "." + baseDomain
			if strings.HasSuffix(rawHost, suffix) {
				sub := strings.TrimSuffix(rawHost, suffix)
				if !db.ValidSubdomain(sub) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				lookupKey = sub
				cacheKey = "subdomain:" + sub
			} else {
				if !db.ValidCustomDomain(rawHost) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				isCustomDomain = true
				cacheKey = "domain:" + rawHost
			}
		} else if !db.ValidSubdomain(rawHost) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		// 1b. Active ngrok-style local CLI tunnel takes precedence for unallocated/tunnel subdomains
		if !isCustomDomain && deps.Tunnels != nil {
			if _, live := deps.Tunnels.Get(lookupKey); live {
				w.Header().Set("X-Project-Id", "0")
				w.Header().Set("X-Project-Type", "dynamic")
				w.Header().Set("X-Upstream-Port", "8081")
				w.WriteHeader(http.StatusOK)
				return
			}
		}

		// 2. High-speed O(1) LRU Cache lookup
		var route *db.ResolvedRoute
		if deps.Cache != nil {
			if val, ok := deps.Cache.Get(cacheKey); ok {
				if cached, ok := val.(*db.ResolvedRoute); ok {
					route = cached
				}
			}
		}

		// Cache miss: query SQLite database
		if route == nil {
			var err error
			if isCustomDomain {
				route, err = deps.DB.ResolveByCustomDomain(lookupKey)
			} else {
				route, err = deps.DB.ResolveBySubdomain(lookupKey)
			}
			if err != nil {
				slog.Error("resolve lookup error", "lookup", lookupKey, "err", err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if route == nil {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if deps.Cache != nil {
				deps.Cache.Set(cacheKey, route, 2*time.Minute)
			}
		}

		if route.Status != "approved" {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		// 3. Collect privacy-safe traffic analytics asynchronously
		if deps.Collector != nil {
			path := r.Header.Get("X-Original-URI")
			if path == "" {
				path = "/"
			}
			deps.Collector.Track(analytics.EventInput{
				ProjectID: route.ID,
				IP:        clientIP,
				Path:      path,
				Referrer:  r.Header.Get("X-Referer"),
				Country:        r.Header.Get("CF-IPCountry"),
				UserAgent:      r.Header.Get("X-User-Agent"),
				AcceptLanguage: r.Header.Get("X-Accept-Language"),
			})
		}

		projectType := route.ProjectType
		if projectType == "" {
			projectType = "static"
		}

		// Return routing directives to Nginx auth_request
		w.Header().Set("X-Project-Id", strconv.FormatInt(route.ID, 10))
		w.Header().Set("X-Project-Type", projectType)

		if projectType == "dynamic" {
			if route.RuntimePort <= 0 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			// Route dynamic traffic through the Go Edge Proxy (127.0.0.1:8081)
			// for Scale-to-Zero cold starts, Canary splitting, and Egress Circuit Breakers.
			w.Header().Set("X-Upstream-Port", "8081")
		} else {
			// If a static project has active geohost.toml rules (redirects/headers),
			// route through edgeproxy which applies rules in memory and hands file I/O
			// right back to Nginx sendfile() via X-Accel-Redirect (zero Nginx reload).
			if deps.EdgeRouting != nil {
				if cfg := deps.EdgeRouting.Get(route.ID); cfg != nil && (len(cfg.Redirects) > 0 || len(cfg.Headers) > 0) {
					w.Header().Set("X-Project-Type", "dynamic")
					w.Header().Set("X-Upstream-Port", "8081")
					w.WriteHeader(http.StatusOK)
					return
				}
			}
			relDir := route.StoragePath
			if relDir == "" {
				relDir = strconv.FormatInt(route.ID, 10)
			}
			// Ensure forward slashes for Nginx root directive
			w.Header().Set("X-Release-Dir", strings.ReplaceAll(relDir, "\\", "/"))
			if route.SPAFallback {
				w.Header().Set("X-Spa-Fallback", "1")
			} else {
				w.Header().Set("X-Spa-Fallback", "0")
			}
		}
		w.WriteHeader(http.StatusOK)
	}
}

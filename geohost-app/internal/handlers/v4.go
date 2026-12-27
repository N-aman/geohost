package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"geohost/internal/breaker"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/runtime"
)

type V4Deps struct {
	API     APIv1Deps
	Breaker *breaker.Manager
	Tunnels *runtime.TunnelHub
}

// SystemsHandler handles GET/PATCH /api/v1/projects/{id}/systems
func SystemsHandler(deps V4Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := deps.API.DB.GetSystemsConfig(p.ID)
		if err != nil || cfg == nil {
			WriteJSONError(w, http.StatusNotFound, "project systems config not found")
			return
		}
		var snap breaker.Snapshot
		if deps.Breaker != nil {
			snap = deps.Breaker.Snapshot(p.ID)
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"config":  cfg,
			"breaker": snap,
		})

	case http.MethodPatch, http.MethodPost:
		var req struct {
			IdleSleepMinutes  *int    `json:"idle_sleep_minutes"`
			SleepMode         *string `json:"sleep_mode"`
			MaxRequestsPerMin *int    `json:"max_requests_per_min"`
			MaxEgressMB       *int64  `json:"max_egress_mb"`
			BreakerAction     *string `json:"breaker_action"`
			CanaryWeight      *int    `json:"canary_weight"`
			EgressMode        *string `json:"egress_mode"`
			EgressAllowlist   *string `json:"egress_allowlist"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		err := deps.API.DB.UpdateSystemsConfig(p.ID, db.SystemsConfigUpdate{
			IdleSleepMinutes:  req.IdleSleepMinutes,
			SleepMode:         req.SleepMode,
			MaxRequestsPerMin: req.MaxRequestsPerMin,
			MaxEgressMB:       req.MaxEgressMB,
			BreakerAction:     req.BreakerAction,
			CanaryWeight:      req.CanaryWeight,
			EgressMode:        req.EgressMode,
			EgressAllowlist:   req.EgressAllowlist,
		})
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed updating systems config")
			return
		}

		// Live-apply egress policy if dynamic container is running
		var appliedIPs []string
		var egressErr string
		if p.ProjectType == "dynamic" && p.RuntimeContainerID != "" && (req.EgressMode != nil || req.EgressAllowlist != nil) {
			cfg, _ := deps.API.DB.GetSystemsConfig(p.ID)
			if cfg != nil {
				domains := splitAllowlist(cfg.EgressAllowlist)
				ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
				ips, err := deps.API.Runtime.ApplyEgressPolicy(ctx, p.RuntimeContainerID, cfg.EgressMode, domains)
				cancel()
				appliedIPs = ips
				if err != nil {
					egressErr = err.Error()
				}
			}
		}

		deps.API.DB.RecordAuditLog(&p.ID, "systems.updated", &uid, "")
		updated, _ := deps.API.DB.GetSystemsConfig(p.ID)
		WriteJSON(w, http.StatusOK, map[string]any{
			"config":              updated,
			"egress_resolved_ips": appliedIPs,
			"egress_note":         egressErr,
		})

	default:
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func BreakerResetHandler(deps V4Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail) {
	if r.Method != http.MethodPost {
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if deps.Breaker != nil {
		deps.Breaker.Reset(p.ID)
	}
	deps.API.DB.SaveBreakerState(p.ID, 0, false, "")
	deps.API.DB.RecordAuditLog(&p.ID, "breaker.reset", &uid, "")
	WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// CanaryHandler promotes an earlier deployment image as a live canary track alongside stable.
func CanaryHandler(deps V4Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail) {
	if r.Method != http.MethodPost {
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if p.ProjectType != "dynamic" {
		WriteJSONError(w, http.StatusBadRequest, "canary routing is available for dynamic containerized projects")
		return
	}
	var req struct {
		DeploymentID int64 `json:"deployment_id"`
		Weight       int   `json:"weight"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Weight <= 0 || req.DeploymentID <= 0 {
		// Disable canary & clean up old canary container
		if cfg, _ := deps.API.DB.GetSystemsConfig(p.ID); cfg != nil && cfg.CanaryContainerID != "" {
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			_ = deps.API.Runtime.StopAndRemove(ctx, cfg.CanaryContainerID)
			cancel()
		}
		_ = deps.API.DB.SetCanaryTarget(p.ID, 0, "", 0, 0)
		deps.API.DB.RecordAuditLog(&p.ID, "canary.disabled", &uid, "")
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "canary_weight": 0})
		return
	}
	if req.Weight > 100 {
		req.Weight = 100
	}
	dep, err := deps.API.DB.GetDeployment(req.DeploymentID)
	if err != nil || dep == nil || dep.ProjectID != p.ID || dep.ReleasePath == "" {
		WriteJSONError(w, http.StatusBadRequest, "target deployment not found or has no image")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	port, err := deps.API.DB.AllocateFreePort(deps.API.Cfg.PortRangeStart, deps.API.Cfg.PortRangeEnd, p.RuntimePort)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	envVars, _ := deps.API.Deployer.DecryptProjectEnvVars(p.ID)
	cid, err := deps.API.Runtime.RunContainer(ctx, dep.ReleasePath, runtime.BuildAndRunOptions{
		ProjectID:     p.ID,
		DeploymentID:  dep.ID + 100000, // unique container name for canary track
		ContainerPort: p.ContainerPort,
		HostPort:      port,
		EnvVars:       envVars,
	})
	if err != nil {
		WriteJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := runtime.WaitHealthy(ctx, port, 25*time.Second); err != nil {
		_ = deps.API.Runtime.StopAndRemove(ctx, cid)
		WriteJSONError(w, http.StatusBadGateway, "canary failed health check: "+err.Error())
		return
	}
	if oldCfg, _ := deps.API.DB.GetSystemsConfig(p.ID); oldCfg != nil && oldCfg.CanaryContainerID != "" {
		_ = deps.API.Runtime.StopAndRemove(ctx, oldCfg.CanaryContainerID)
	}
	_ = deps.API.DB.SetCanaryTarget(p.ID, dep.ID, cid, port, req.Weight)
	deps.API.DB.RecordAuditLog(&p.ID, "canary.enabled", &uid, fmt.Sprintf("deploy=%d weight=%d%% port=%d", dep.ID, req.Weight, port))
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "canary_container_id": cid, "canary_port": port, "canary_weight": req.Weight})
}

// PreviewsHandler lists active ephemeral PR preview environments for a project.
func PreviewsHandler(deps V4Deps, w http.ResponseWriter, r *http.Request, p *db.ProjectDetail) {
	list, err := deps.API.DB.ListPreviews(p.ID)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "failed loading previews")
		return
	}
	WriteJSON(w, http.StatusOK, list)
}

// ServicesHandler manages co-located private PostgreSQL 16 / Redis 7 stack sidecars.
func ServicesHandler(deps V4Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, tail []string) {
	if len(tail) > 0 && tail[0] == "backup" && r.Method == http.MethodPost {
		svc, err := deps.API.DB.GetProjectService(p.ID, "postgres")
		if err != nil || svc == nil {
			WriteJSONError(w, http.StatusBadRequest, "no PostgreSQL service attached to this project")
			return
		}
		// Unified backup directory matching deploy/manager.go and both restore handlers
		backupDir := filepath.Join(deps.API.Cfg.DataDir, "stacks", strconv.FormatInt(p.ID, 10), "backups")
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		outPath, sz, err := deps.API.Runtime.SnapshotPostgres(ctx, p.ID, svc.ContainerID, svc.DBName, backupDir)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		bk, _ := deps.API.DB.RecordProjectBackup(p.ID, "postgres", filepath.Base(outPath), sz)
		deps.API.DB.RecordAuditLog(&p.ID, "stack.backup_created", &uid, fmt.Sprintf("file=%s bytes=%d", filepath.Base(outPath), sz))
		WriteJSON(w, http.StatusCreated, bk)
		return
	}

	switch r.Method {
	case http.MethodGet:
		svcs, err := deps.API.DB.ListProjectServices(p.ID)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed listing services")
			return
		}
		backups, _ := deps.API.DB.ListProjectBackups(p.ID)
		WriteJSON(w, http.StatusOK, map[string]any{"services": svcs, "backups": backups})

	case http.MethodPost:
		var req struct {
			ServiceType string `json:"service_type"` // "postgres" | "redis"
			DBName      string `json:"db_name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		svcType := strings.ToLower(strings.TrimSpace(req.ServiceType))
		if svcType != "postgres" && svcType != "redis" {
			WriteJSONError(w, http.StatusBadRequest, "service_type must be 'postgres' or 'redis'")
			return
		}
		pw, err := gecrypto.RandomHex(16)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed generating credentials")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		res, err := deps.API.Runtime.ProvisionService(ctx, runtime.ServiceSpec{
			ProjectID: p.ID, ServiceType: svcType, Password: pw, DBName: req.DBName, DataDir: deps.API.Cfg.DataDir,
		})
		if err != nil {
			WriteJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		// Attach active app container to the same private project bridge network
		if p.RuntimeContainerID != "" {
			deps.API.Runtime.AttachContainerToNetwork(ctx, p.RuntimeContainerID, res.NetworkName)
		}
		encURL, _ := deps.API.Box.Encrypt(res.InternalURL)
		_ = deps.API.DB.UpsertProjectService(db.ProjectService{
			ProjectID: p.ID, ServiceType: svcType, ContainerID: res.ContainerID,
			ContainerName: res.ContainerName, NetworkName: res.NetworkName, DBName: req.DBName, Status: "running",
		}, encURL)

		// Auto-inject DATABASE_URL or REDIS_URL into the encrypted secrets vault
		envKey := "DATABASE_URL"
		if svcType == "redis" {
			envKey = "REDIS_URL"
		}
		_ = deps.API.DB.UpsertEnvVar(p.ID, envKey, encURL, true)
		deps.API.DB.RecordAuditLog(&p.ID, "stack.service_provisioned", &uid, fmt.Sprintf("type=%s container=%s env=%s", svcType, res.ContainerID, envKey))
		WriteJSON(w, http.StatusCreated, map[string]any{
			"ok": true, "service_type": svcType, "container_id": res.ContainerID,
			"network": res.NetworkName, "injected_env": envKey,
		})

	case http.MethodDelete:
		if len(tail) == 0 {
			WriteJSONError(w, http.StatusBadRequest, "service type required")
			return
		}
		svcType := strings.ToLower(tail[0])
		svc, _ := deps.API.DB.GetProjectService(p.ID, svcType)
		if svc != nil && svc.ContainerID != "" {
			ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			_ = deps.API.Runtime.StopAndRemove(ctx, svc.ContainerID)
			cancel()
		}
		_ = deps.API.DB.DeleteProjectService(p.ID, svcType)
		deps.API.DB.RecordAuditLog(&p.ID, "stack.service_removed", &uid, "type="+svcType)
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// VerifyCustomDomainAskHandler serves GET /internal/verify-custom-domain?domain=...
// for Caddy On-Demand TLS "ask" checks on DNS-only (grey-cloud) custom domains.
// SECURITY:
//   - Loopback callers only (prevents external enumeration / probing)
//   - Rejects baseDomain and *.baseDomain (keeps control plane & wildcards strictly behind Tunnel)
//   - Global sliding-window rate limiter + 30s negative cache (defeats SNI-spray DB/ACME exhaustion)
//   - Returns 200 ONLY when the domain is verified AND its owning project is approved
func VerifyCustomDomainAskHandler(database *db.DB, baseDomain string) http.HandlerFunc {
	base := strings.ToLower(strings.TrimSpace(baseDomain))
	var (
		mu       sync.Mutex
		negCache = make(map[string]time.Time)
		winStart = time.Now()
		winCount = 0
	)
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackAddr(r.RemoteAddr) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		now := time.Now()
		mu.Lock()
		if now.Sub(winStart) >= time.Second {
			winStart = now
			winCount = 0
		}
		winCount++
		if winCount > 60 {
			mu.Unlock()
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		mu.Unlock()

		domain := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("domain")))
		if !db.ValidCustomDomain(domain) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if base != "" && (domain == base || strings.HasSuffix(domain, "."+base)) {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		mu.Lock()
		if exp, ok := negCache[domain]; ok {
			if now.Before(exp) {
				mu.Unlock()
				w.WriteHeader(http.StatusForbidden)
				return
			}
			delete(negCache, domain)
		}
		mu.Unlock()

		route, err := database.ResolveByCustomDomain(domain)
		if err != nil || route == nil || route.Status != "approved" {
			mu.Lock()
			if len(negCache) >= 10000 {
				negCache = make(map[string]time.Time)
			}
			negCache[domain] = now.Add(30 * time.Second)
			mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
}

func isLoopbackAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ProvisionDomainSSLHandler checks domain verification and guides automated TLS
// via Caddy On-Demand TLS (DNS-only) or Cloudflare for SaaS (proxied tunnel).
func ProvisionDomainSSLHandler(deps V4Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, domainID int64) {
	cd, err := deps.API.DB.GetCustomDomain(domainID)
	if err != nil || cd == nil || cd.ProjectID != p.ID {
		WriteJSONError(w, http.StatusNotFound, "domain not found")
		return
	}
	if cd.Status != "verified" {
		WriteJSONError(w, http.StatusBadRequest, "verify domain DNS ownership before enabling TLS")
		return
	}
	_ = deps.API.DB.UpdateDomainSSLStatus(domainID, "ready", nil)
	deps.API.DB.RecordAuditLog(&p.ID, "domain.ssl_authorized", &uid, cd.Domain)
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"domain":       cd.Domain,
		"ssl_status":   "ready",
		"ask_endpoint": fmt.Sprintf("%s/internal/verify-custom-domain?domain=%s", deps.API.Cfg.PublicURL, cd.Domain),
		"note":         "Authorized for zero-reload Caddy On-Demand TLS (DNS-only CNAME) or Cloudflare for SaaS (when proxied behind Tunnel).",
	})
}

// --- Tunnel Control API (ngrok-style local port forwarding via CLI) ---

func TunnelPollHandler(deps V4Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		sub := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("subdomain")))
		if !db.ValidSubdomain(sub) {
			WriteJSONError(w, http.StatusBadRequest, "valid subdomain required")
			return
		}
		// Never allow hijacking an existing real project subdomain
		if existing, _ := deps.API.DB.GetProjectBySubdomain(sub); existing != nil {
			WriteJSONError(w, http.StatusConflict, "subdomain is already claimed by a deployed project")
			return
		}
		req, ok := deps.Tunnels.PollNext(sub, uid)
		if !ok {
			WriteJSONError(w, http.StatusConflict, "tunnel subdomain is in use by another user")
			return
		}
		if req == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		WriteJSON(w, http.StatusOK, req)
	}
}

func TunnelRespondHandler(deps V4Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		sub := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("subdomain")))
		if err := deps.Tunnels.SubmitResponse(sub, uid, r.Body); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func TunnelCloseHandler(deps V4Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		sub := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("subdomain")))
		deps.Tunnels.Close(sub, uid)
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func TunnelListHandler(deps V4Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		list := deps.Tunnels.ListByOwner(uid)
		if list == nil {
			list = []string{}
		}
		WriteJSON(w, http.StatusOK, list)
	}
}

func splitAllowlist(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == '\r' || r == ' ' || r == ';'
	}) {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

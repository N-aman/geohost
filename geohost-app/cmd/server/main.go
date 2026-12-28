package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"geohost/internal/alerts"
	"geohost/internal/analytics"
	"geohost/internal/backup"
	"geohost/internal/breaker"
	"geohost/internal/cache"
	"geohost/internal/cluster"
	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/deploy"
	"geohost/internal/diag"
	"geohost/internal/edgeproxy"
	ghclient "geohost/internal/github"
	"geohost/internal/handlers"
	"geohost/internal/ratelimit"
	"geohost/internal/runtime"
	"geohost/internal/scanner"
)

func main() {
	logLevel := new(slog.LevelVar)
	logLevel.Set(slog.LevelInfo)
	if strings.EqualFold(os.Getenv("GEOHOST_LOG_LEVEL"), "debug") {
		logLevel.Set(slog.LevelDebug)
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel})))

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config error: %v", err)
	}

	database, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("database error: %v", err)
	}
	defer database.Close()

	box, err := gecrypto.NewSecretBox(cfg.EncryptionKey)
	if err != nil {
		log.Fatalf("crypto error: %v", err)
	}

	// Core concurrency & security subsystems
	cacheInstance := cache.NewLRUCache(4000)
	limiter := ratelimit.NewIPLimiter(100, 50)
	collector := analytics.NewCollector(database, 2000, cfg.AnalyticsSecret)
	defer collector.Close()
	scannerInstance := scanner.NewSafetyScanner()

	runtimeMgr := runtime.NewManager(runtime.Config{
		Enabled:        cfg.EnableDocker,
		Network:        cfg.DockerNetwork,
		Runtime:        cfg.DockerRuntime,
		MemoryMB:       cfg.ContainerMemMB,
		CPUs:           cfg.ContainerCPUs,
		PIDsLimit:      cfg.ContainerPIDs,
		BuildTimeout:   cfg.BuildTimeout,
		ResolvConfPath: filepath.Join(filepath.Dir(cfg.DBPath), "gvisor-resolv.conf"),
	})
	gh := ghclient.NewClient(cfg.GitHubClientID, cfg.GitHubClientSecret, cfg.GitHubRedirectURL)
	deployer := deploy.NewManager(database, cfg, box, cacheInstance, scannerInstance, runtimeMgr, gh)
	breakerMgr := breaker.NewManager()
	tunnelHub := runtime.NewTunnelHub()
	debugMgr := runtime.NewDebugShellManager(runtimeMgr)
	dnsPin := runtime.NewDNSPinGuard()
	snapMgr := runtime.NewSnapshotManager(cfg.DataDir)
	clusterReg := cluster.NewRegistry()
	edgeProxy := edgeproxy.New(database, runtimeMgr, breakerMgr, tunnelHub, cfg.BaseDomain)
	edgeProxy.DataDir = cfg.DataDir
	deployer.OnConfigApplied = edgeProxy.Routing.Set

	// Background Scale-to-Zero idle container reaper + DNS-drift egress reconciler + Debug Shell TTL reaper
	reaperCtx, cancelReaper := context.WithCancel(context.Background())
	defer cancelReaper()
	deployer.StartAutoSleepReaper(reaperCtx)
	deployer.StartEgressReconciler(reaperCtx)
	deployer.StartCronScheduler(reaperCtx)
	deployer.StartDebugSnapshotReaper(reaperCtx)
	debugMgr.StartReaper(reaperCtx)
	database.StartRetentionScheduler(reaperCtx, db.DefaultRetentionPolicy())
	diag.StartDriftReconciler(reaperCtx, database, 15*time.Minute, func(rep diag.ReconcileReport) {
		if len(rep.MissingContainers) > 0 || len(rep.OrphanProjects) > 0 {
			_ = database.RecordOpsEvent("drift_reconciler", nil, "warning",
				fmt.Sprintf("drift detected: %d missing container(s), %d orphan(s)", len(rep.MissingContainers), len(rep.OrphanProjects)),
				fmt.Sprintf("checked=%d missing=%v orphans=%v", rep.CheckedProjects, rep.MissingContainers, rep.OrphanProjects))
		}
	})
	if cfg.EnableDocker {
		runtime.StartFlightRecorder(reaperCtx, func(ev runtime.DockerEvent) {
			if ev.Action == "oom" || ev.Action == "die" {
				if cid := ev.Actor.ID; cid != "" {
					if len(cid) > 12 {
						cid = cid[:12]
					}
					detail := fmt.Sprintf("container=%s project=%s exit=%s", cid, ev.Actor.Attributes["geohost.project_id"], ev.Actor.Attributes["exitCode"])
					database.RecordAuditLog(nil, "runtime.flight_recorder_"+ev.Action, nil, detail)
					sev := "warning"
					if ev.Action == "oom" {
						sev = "critical"
					}
					_ = database.RecordOpsEvent("flight_recorder", nil, sev, "container "+ev.Action, detail)
				}
			}
		})
	}

	// Periodic platform status uptime sampler (every 5 minutes) for 30/90-day uptime bars.
	go func() {
		recordSample := func() {
			t0 := time.Now()
			dbOK := database.Conn().Ping() == nil
			dockerOK := !cfg.EnableDocker || runtimeMgr.Capabilities().DockerAvailable
			status := "operational"
			if !dbOK {
				status = "outage"
			} else if !dockerOK {
				status = "degraded"
			}
			_ = database.RecordStatusSample(status, dbOK, dockerOK, time.Since(t0).Milliseconds())
		}
		recordSample()
		tk := time.NewTicker(5 * time.Minute)
		defer tk.Stop()
		for {
			select {
			case <-reaperCtx.Done():
				return
			case <-tk.C:
				recordSample()
			}
		}
	}()

	backupDir := filepath.Join(filepath.Dir(cfg.DataDir), "backups")
	if os.Getenv("GEOHOST_BACKUP_DIR") != "" {
		backupDir = os.Getenv("GEOHOST_BACKUP_DIR")
	}
	backupSecret := os.Getenv("GEOHOST_BACKUP_KEY")
	if backupSecret == "" {
		backupSecret = string(cfg.EncryptionKey)
	}
	backupDeps := handlers.BackupDeps{
		BackupDir:    backupDir,
		BackupSecret: backupSecret,
		S3:           backup.LoadS3ConfigFromEnv(),
	}
	idemStore := handlers.NewIdempotencyStore()
	alertEngine := alerts.NewEngine(
		os.Getenv("GEOHOST_ALERT_WEBHOOK_URL"),
		os.Getenv("GEOHOST_ALERT_WEBHOOK_SECRET"),
	)
	alertEngine.OnRecord = func(a alerts.Alert) {
		resolved := strings.Contains(strings.ToLower(a.Title), "resolved") || strings.Contains(strings.ToLower(a.Detail), "cleared")
		_ = database.RecordAlertHistory(db.AlertHistoryRecord{
			AlertKey:  a.Key,
			Severity:  string(a.Severity),
			Title:     a.Title,
			Detail:    a.Detail,
			Delivered: a.Delivered,
			LastError: a.LastError,
			Resolved:  resolved,
		})
	}
	alertEngine.Start(reaperCtx, func() alerts.SignalSnapshot {
		psi := runtime.ReadHostPressure(cfg.DataDir, 0)
		agg := edgeProxy.Metrics.AggregateRecent(5 * time.Minute)
		openCrash := 0
		var crashDetails []string
		for _, st := range edgeProxy.CrashLoop.Snapshot() {
			if st.State == "open" {
				openCrash++
				label := fmt.Sprintf("#%d", st.ProjectID)
				if pd, err := database.GetProjectByID(st.ProjectID); err == nil && pd != nil && pd.Subdomain != "" {
					label = fmt.Sprintf("%s (#%d)", pd.Subdomain, st.ProjectID)
				}
				if st.LastError != "" {
					errMsg := st.LastError
					if len(errMsg) > 120 {
						errMsg = errMsg[:120]
					}
					label += ": " + errMsg
				}
				crashDetails = append(crashDetails, label)
			}
		}
		ageHrs, hasBackupDir := alerts.LatestBackupAgeHours(backupDir)
		return alerts.SignalSnapshot{
			CrashLoopOpenProjects: openCrash,
			CrashLoopDetail:       strings.Join(crashDetails, "; "),
			PSIMemSomeAvg10:       psi.MemSomeAvg10,
			PSIMemFullAvg10:       psi.MemFullAvg10,
			DiskFreePct:           readDiskFreePct(cfg.DataDir),
			EdgeRequests:          agg.TotalRequests,
			Edge5xx:               agg.Status5xx,
			LatestBackupAgeHours:  ageHrs,
			BackupDirConfigured:   hasBackupDir,
		}
	})

	mux := http.NewServeMux()

	// Health & Capabilities
	mux.HandleFunc("/healthz", handlers.HealthzHandler(database))
	// Caddy On-Demand TLS "ask" endpoint (returns 200 only for verified + approved domains)
	mux.HandleFunc("/internal/verify-custom-domain", handlers.VerifyCustomDomainAskHandler(database, cfg.BaseDomain))
	// Prometheus metrics (loopback-only or Bearer $GEOHOST_METRICS_TOKEN; admin-auth mirror below)
	metricsDeps := handlers.MetricsDeps{
		DB:          database,
		DBPath:      cfg.DBPath,
		DataDir:     cfg.DataDir,
		EdgeMetrics: edgeProxy.Metrics,
		CrashLoop:   edgeProxy.CrashLoop,
	}
	mux.HandleFunc("/internal/metrics", handlers.InternalPrometheusHandler(metricsDeps))

	// 1. Internal Subdomain & Custom-Domain Resolution for Nginx auth_request
	mux.HandleFunc("/resolve", handlers.ResolveHandler(handlers.ResolveDeps{
		DB:          database,
		Collector:   collector,
		Cache:       cacheInstance,
		Limiter:     limiter,
		Tunnels:     tunnelHub,
		EdgeRouting: edgeProxy.Routing,
		BaseDomain:  cfg.BaseDomain,
	}))

	// 2. Archive Upload Endpoint (zip / tar.gz / tgz, static or dynamic)
	mux.HandleFunc("/upload", handlers.UploadHandler(handlers.UploadDeps{
		DB:                database,
		DataDir:           cfg.DataDir,
		MaxUploadBytes:    cfg.MaxUploadBytes,
		MaxExtractedBytes: cfg.MaxExtractedBytes,
		MaxExtractFiles:   cfg.MaxExtractFiles,
		Scanner:           scannerInstance,
		Deployer:          deployer,
	}))

	// 3. Authentication & OAuth Endpoints (per-IP rate-limited using bounded LRU-like bucket sweeper)
	authLimiter := ratelimit.NewIPLimiter(20, 1.0) // burst 20, refill 1 req/s per IP
	withRateLimit := func(lim *ratelimit.IPTokenBucketLimiter, next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ip := r.Header.Get("CF-Connecting-IP")
			if ip == "" {
				ip = r.Header.Get("X-Real-IP")
			}
			if ip == "" {
				ip = r.RemoteAddr
			}
			if !lim.Allow(ip) {
				http.Error(w, "too many requests; please try again shortly", http.StatusTooManyRequests)
				return
			}
			next(w, r)
		}
	}
	mux.HandleFunc("/register", withRateLimit(authLimiter, handlers.RegisterHandler(database)))
	mux.HandleFunc("/signup", withRateLimit(authLimiter, handlers.RegisterHandler(database)))
	mux.HandleFunc("/login", withRateLimit(authLimiter, handlers.LoginHandlerWith2FA(database, box)))
	mux.HandleFunc("/admin/login", withRateLimit(authLimiter, handlers.AdminLoginHandlerWith2FA(database, box)))
	mux.HandleFunc("/auth/password-reset/request", withRateLimit(authLimiter, handlers.PasswordResetRequestHandler(database)))
	mux.HandleFunc("/auth/password-reset/confirm", withRateLimit(authLimiter, handlers.PasswordResetConfirmHandler(database)))
	mux.HandleFunc("/auth/verify-email", withRateLimit(authLimiter, handlers.EmailVerifyConfirmHandler(database)))
	mux.HandleFunc("/auth/google", withRateLimit(authLimiter, handlers.GoogleLoginHandler(database, cfg.GoogleClientID)))
	mux.HandleFunc("/auth/google/client-id", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"client_id": cfg.GoogleClientID})
	})

	ghDeps := handlers.GitHubDeps{
		DB:       database,
		Cfg:      cfg,
		Box:      box,
		GitHub:   gh,
		Deployer: deployer,
	}
	mux.HandleFunc("/auth/github", handlers.GitHubAuthStartHandler(ghDeps))
	mux.HandleFunc("/auth/github/callback", handlers.GitHubAuthCallbackHandler(ghDeps))
	hookLimiter := ratelimit.NewIPLimiter(60, 5.0)
	mux.HandleFunc("/webhooks/github", withRateLimit(hookLimiter, handlers.GitHubWebhookHandler(ghDeps)))
	mux.HandleFunc("/webhooks/github/", withRateLimit(hookLimiter, handlers.GitHubWebhookHandler(ghDeps)))

	mux.HandleFunc("/logout", handlers.LogoutHandler(database))
	mux.HandleFunc("/me", handlers.MeHandler(database))

	// 4. Legacy User Dashboard, Public Gallery & Analytics
	mux.HandleFunc("/my/projects", handlers.RequireAuth(database, handlers.MyProjectsHandler(database)))
	mux.HandleFunc("/my/projects/visibility", handlers.RequireAuth(database, handlers.SetProjectVisibilityHandler(database)))
	mux.HandleFunc("/projects/public", handlers.PublicProjectsHandler(database))
	mux.HandleFunc("/my/analytics", handlers.RequireAuth(database, handlers.AnalyticsHandler(database)))

	// 5. Public Status Lookup (redacted unless owner/admin)
	mux.HandleFunc("/status/", handlers.StatusHandler(database))

	// 6. Full v3 REST API (supports session cookie OR Bearer gh_live_... API tokens)
	apiDeps := handlers.APIv1Deps{
		DB:       database,
		Cfg:      cfg,
		Box:      box,
		Cache:    cacheInstance,
		Deployer: deployer,
		Runtime:  runtimeMgr,
		GitHub:   gh,
		Breaker:    breakerMgr,
		Tunnels:    tunnelHub,
		Debug:      debugMgr,
		EdgeErrors:  edgeProxy.Errors,
		EdgeAssets:  edgeProxy.Assets,
		EdgeMetrics: edgeProxy.Metrics,
		EdgeCanary:  edgeProxy.Canary,
		EdgeCapture: edgeProxy.Capture,
		AutoBeacon:  edgeProxy.AutoBeacon,
		EdgeRouting: edgeProxy.Routing,
		DNSPin:      dnsPin,
		Snapshots:   snapMgr,
	}
	v4Deps := handlers.V4Deps{
		API:     apiDeps,
		Breaker: breakerMgr,
		Tunnels: tunnelHub,
	}
	mux.HandleFunc("/api/v1/tunnel/poll", handlers.RequireAPIAuth(database, "deploy", handlers.TunnelPollHandler(v4Deps)))
	mux.HandleFunc("/api/v1/tunnel/respond", handlers.RequireAPIAuth(database, "deploy", handlers.TunnelRespondHandler(v4Deps)))
	mux.HandleFunc("/api/v1/tunnel/close", handlers.RequireAPIAuth(database, "deploy", handlers.TunnelCloseHandler(v4Deps)))
	mux.HandleFunc("/api/v1/tunnel/list", handlers.RequireAPIAuth(database, "read", handlers.TunnelListHandler(v4Deps)))
	mux.HandleFunc("/api/v1/capabilities", handlers.CapabilitiesHandler(apiDeps))
	mux.HandleFunc("/api/v1/status", handlers.PublicPlatformStatusHandler(database, runtimeMgr))
	mux.HandleFunc("/api/v1/status.xml", handlers.PublicStatusRSSHandler(database, cfg.PublicURL))
	mux.HandleFunc("/api/v1/templates", handlers.PublicTemplatesHandler())
	mux.HandleFunc("/api/v1/bug-share/", handlers.PublicBugShareHandler(database, box))
	mux.HandleFunc("/api/v1/account/2fa", handlers.RequireAuth(database, handlers.AccountTOTPStatusHandler(database)))
	mux.HandleFunc("/api/v1/account/2fa/setup", handlers.RequireAuth(database, handlers.AccountTOTPSetupHandler(database, box)))
	mux.HandleFunc("/api/v1/account/2fa/enable", handlers.RequireAuth(database, handlers.AccountTOTPEnableHandler(database, box)))
	mux.HandleFunc("/api/v1/account/2fa/disable", handlers.RequireAuth(database, handlers.AccountTOTPDisableHandler(database, box)))
	mux.HandleFunc("/api/v1/account/sessions", handlers.RequireAuth(database, handlers.AccountSessionsHandler(database)))
	mux.HandleFunc("/api/v1/account/export", handlers.RequireAuth(database, handlers.AccountExportHandler(database)))
	mux.HandleFunc("/api/v1/account/verify-email", handlers.RequireAuth(database, handlers.EmailVerifyRequestHandler(database)))
	mux.HandleFunc("/api/v1/account", handlers.RequireAuth(database, handlers.AccountDeleteHandler(database)))
	mux.HandleFunc("/api/v1/badge/", handlers.PublicBadgeHandler(database))
	mux.HandleFunc("/api/v1/receipt/", handlers.PublicReceiptHandler(database))
	mux.HandleFunc("/beacon.js", handlers.BeaconScriptHandler())
	mux.HandleFunc("/api/v1/beacon", handlers.BeaconIngestHandler(database, cfg.AnalyticsSecret))
	mux.HandleFunc("/api/v1/cluster/heartbeat", handlers.ClusterHeartbeatHandler(clusterReg))
	mux.HandleFunc("/api/v1/deploy/archive", handlers.UploadHandler(handlers.UploadDeps{
		DB:                database,
		DataDir:           cfg.DataDir,
		MaxUploadBytes:    cfg.MaxUploadBytes,
		MaxExtractedBytes: cfg.MaxExtractedBytes,
		MaxExtractFiles:   cfg.MaxExtractFiles,
		Scanner:           scannerInstance,
		Deployer:          deployer,
	}))
	mux.HandleFunc("/api/v1/deploy/files", handlers.RequireAPIAuth(database, "deploy", idemStore.Wrap(handlers.DeployFilesHandler(apiDeps))))
	mux.HandleFunc("/api/v1/deploy/inline", handlers.RequireAPIAuth(database, "deploy", idemStore.Wrap(handlers.DeployInlineHandler(apiDeps))))
	mux.HandleFunc("/api/v1/deploy/git", handlers.RequireAPIAuth(database, "deploy", idemStore.Wrap(handlers.DeployGitHandler(apiDeps))))
	mux.HandleFunc("/api/v1/deploy/inspect", handlers.RequireAPIAuth(database, "deploy", handlers.InspectRepoHandler(apiDeps)))

	mux.HandleFunc("/api/v1/projects", handlers.RequireAPIAuth(database, "read", handlers.ProjectsListHandler(apiDeps)))
	mux.HandleFunc("/api/v1/projects/", handlers.RequireAPIAuth(database, "read", handlers.ProjectRouterHandler(apiDeps)))
	mux.HandleFunc("/api/v1/deployments/", handlers.RequireAPIAuth(database, "read", handlers.DeploymentRouterHandler(apiDeps)))
	mux.HandleFunc("/api/v1/tokens", handlers.RequireAPIAuth(database, "read", handlers.APITokensHandler(apiDeps)))
	mux.HandleFunc("/api/v1/tokens/", handlers.RequireAPIAuth(database, "read", handlers.APITokensHandler(apiDeps)))

	mux.HandleFunc("/api/v1/github/status", handlers.RequireAPIAuth(database, "read", handlers.GitHubStatusHandler(ghDeps)))
	mux.HandleFunc("/api/v1/github/disconnect", handlers.RequireAPIAuth(database, "read", handlers.GitHubDisconnectHandler(ghDeps)))
	mux.HandleFunc("/api/v1/github/repos", handlers.RequireAPIAuth(database, "read", handlers.GitHubReposHandler(ghDeps)))
	mux.HandleFunc("/api/v1/github/branches", handlers.RequireAPIAuth(database, "read", handlers.GitHubBranchesHandler(ghDeps)))

	// 7. Admin Control Console (cache invalidation + container teardown + audit logs)
	adminDeps := handlers.AdminDeps{
		DB:      database,
		DataDir: cfg.DataDir,
		Cache:   cacheInstance,
		Runtime: runtimeMgr,
	}
	mux.HandleFunc("/api/v1/client-errors", handlers.ClientErrorHandler())
	mux.HandleFunc("/api/v1/import-config", handlers.ImportConfigHandler())
	mux.HandleFunc("/api/v1/vibe-audit", handlers.VibeAuditHandler())
	mux.HandleFunc("/api/v1/cost-receipt", handlers.CostReceiptHandler())
	mux.HandleFunc("/admin/projects", handlers.RequireAdmin(database, handlers.ListProjectsHandler(adminDeps)))
	mux.HandleFunc("/admin/doctor", handlers.RequireAdmin(database, handlers.AdminDoctorHandler(adminDeps, backupDir, func() float64 { return readDiskFreePct(cfg.DataDir) })))
	mux.HandleFunc("/admin/incident-bundle", handlers.RequireAdmin(database, handlers.AdminIncidentBundleHandler(adminDeps, backupDir, func() float64 { return readDiskFreePct(cfg.DataDir) })))
	mux.HandleFunc("/admin/log-level", handlers.RequireAdmin(database, handlers.AdminLogLevelHandler(logLevel)))
	mux.HandleFunc("/admin/debug/pprof/", handlers.RequireAdmin(database, handlers.AdminPprofHandler()))
	mux.HandleFunc("/admin/audit-logs", handlers.RequireAdmin(database, handlers.ListAuditLogsHandler(adminDeps)))
	mux.HandleFunc("/admin/system-health", handlers.RequireAdmin(database, handlers.SystemHealthHandler(adminDeps)))
	mux.HandleFunc("/admin/analytics", handlers.RequireAdmin(database, handlers.AdminAnalyticsHandler(database)))
	mux.HandleFunc("/admin/metrics", handlers.RequireAdmin(database, handlers.AdminPrometheusHandler(metricsDeps)))
	mux.HandleFunc("/admin/alerts", handlers.RequireAdmin(database, handlers.AdminAlertsHandler(alertEngine)))
	mux.HandleFunc("/admin/alerts/history", handlers.RequireAdmin(database, handlers.AdminAlertHistoryHandler(database)))
	mux.HandleFunc("/admin/alerts/test", handlers.RequireAdmin(database, handlers.AdminAlertsTestHandler(alertEngine)))
	mux.HandleFunc("/admin/incidents", handlers.RequireAdmin(database, handlers.AdminIncidentsHandler(database)))
	mux.HandleFunc("/admin/ops-events", handlers.RequireAdmin(database, handlers.AdminOpsEventsHandler(database)))
	mux.HandleFunc("/admin/backups", handlers.RequireAdmin(database, handlers.AdminBackupsListHandler(backupDeps)))
	mux.HandleFunc("/admin/backups/download", handlers.RequireAdmin(database, handlers.AdminBackupDownloadHandler(backupDeps)))
	mux.HandleFunc("/admin/backups/replicate", handlers.RequireAdmin(database, handlers.AdminBackupReplicateHandler(backupDeps)))
	mux.HandleFunc("/admin/cluster", handlers.RequireAdmin(database, handlers.AdminClusterHandler(clusterReg, runtimeMgr, cfg.DataDir)))
	mux.HandleFunc("/admin/docker-prune", handlers.RequireAdmin(database, handlers.DockerPruneHandler(adminDeps)))
	mux.HandleFunc("/admin/dynamic-inspect", handlers.RequireAdmin(database, handlers.DynamicInspectHandler(adminDeps)))
	mux.HandleFunc("/admin/files", handlers.RequireAdmin(database, handlers.ListFilesHandler(adminDeps)))
	mux.HandleFunc("/admin/preview", handlers.RequireAdmin(database, handlers.PreviewFileHandler(adminDeps)))
	mux.HandleFunc("/admin/approve", handlers.RequireAdmin(database, handlers.ApproveHandler(adminDeps)))
	mux.HandleFunc("/admin/reject", handlers.RequireAdmin(database, handlers.RejectHandler(adminDeps)))
	mux.HandleFunc("/admin/suspend", handlers.RequireAdmin(database, handlers.SuspendHandler(adminDeps)))
	mux.HandleFunc("/admin/unsuspend", handlers.RequireAdmin(database, handlers.UnsuspendHandler(adminDeps)))
	mux.HandleFunc("/admin/delete", handlers.RequireAdmin(database, handlers.DeleteHandler(adminDeps)))

	rc := runtimeMgr.Capabilities()
	slog.Info("geohost listening",
		"addr", cfg.ListenAddr,
		"upload_mb", cfg.MaxUploadBytes/(1024*1024),
		"extracted_mb", cfg.MaxExtractedBytes/(1024*1024),
		"docker", rc.DockerAvailable,
		"runtime", rc.ActiveRuntime,
		"github_oauth", gh.Configured(),
	)

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handlers.WideEventMiddleware(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	edgeSrv := &http.Server{
		Addr:              "127.0.0.1:8081",
		Handler:           edgeProxy,
		ReadHeaderTimeout: 15 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		slog.Info("dynamic edge proxy listening", "addr", "127.0.0.1:8081")
		if err := edgeSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("edge proxy error: %v", err)
		}
	}()

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-stop
	slog.Info("geohost shutting down gracefully", "timeout_s", 20)
	cancelReaper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = edgeSrv.Shutdown(ctx)
	edgeProxy.CloseIdleConnections()
	_ = srv.Shutdown(ctx)
	slog.Info("geohost shutdown complete")
}

func readDiskFreePct(dir string) float64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil || st.Blocks == 0 {
		return -1
	}
	return float64(st.Bavail) * 100.0 / float64(st.Blocks)
}

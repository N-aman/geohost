package db

import (
	"testing"
	"time"
)

func TestPlatformProjectSettingsDeploymentsAndEnvVars(t *testing.T) {
	d := setupTestDB(t)

	uid, err := d.CreatePasswordUser("owner@example.com", "StrongPass99", "Owner")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	// ValidEnvKey & ValidCustomDomain
	if !ValidEnvKey("DATABASE_URL") || ValidEnvKey("1BAD") || ValidEnvKey("BAD-KEY") {
		t.Fatal("unexpected ValidEnvKey result")
	}
	if !ValidCustomDomain("app.example.com") || ValidCustomDomain("a.localhost") || ValidCustomDomain("x") {
		t.Fatal("unexpected ValidCustomDomain result")
	}

	// CreateProject (invalid subdomain + valid dynamic project)
	if _, err := d.CreateProject(CreateProjectParams{OwnerID: &uid, Subdomain: "BAD"}); err == nil {
		t.Fatal("expected invalid subdomain rejected")
	}
	pid, err := d.CreateProject(CreateProjectParams{
		OwnerID:      &uid,
		Subdomain:    "api-app",
		ProjectType:  "dynamic",
		RepoFullName: "acme/api-app",
		AutoDeploy:   true,
		IsPublic:     true,
		Status:       "approved",
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	if cnt, err := d.CountProjectsByOwner(uid); err != nil || cnt != 1 {
		t.Fatalf("expected 1 project, got %d err=%v", cnt, err)
	}
	if details, err := d.ListProjectDetailsByOwner(uid); err != nil || len(details) != 1 {
		t.Fatalf("ListProjectDetailsByOwner failed: %v", err)
	}
	if repos, err := d.ListProjectsByRepo("ACME/API-APP"); err != nil || len(repos) != 1 {
		t.Fatalf("ListProjectsByRepo failed: %v", err)
	}
	if p, err := d.GetProjectDetail(pid); err != nil || p == nil || p.ContainerPort != 3000 {
		t.Fatalf("GetProjectDetail failed: %+v err=%v", p, err)
	}
	if p, err := d.GetProjectDetail(99999); err != nil || p != nil {
		t.Fatalf("expected nil for missing project detail, got %+v err=%v", p, err)
	}

	// ResolveBySubdomain
	if _, err := d.ResolveBySubdomain("BAD!"); err == nil {
		t.Fatal("expected error for invalid subdomain resolve")
	}
	if r, err := d.ResolveBySubdomain("api-app"); err != nil || r == nil || r.ProjectType != "dynamic" {
		t.Fatalf("ResolveBySubdomain failed: %+v err=%v", r, err)
	}
	if r, err := d.ResolveBySubdomain("nonexistent"); err != nil || r != nil {
		t.Fatalf("expected nil route for missing subdomain, got %+v err=%v", r, err)
	}

	// UpdateProjectSettings (no-op + all fields)
	if err := d.UpdateProjectSettings(pid, ProjectSettingsUpdate{}); err != nil {
		t.Fatalf("empty UpdateProjectSettings failed: %v", err)
	}
	fBool, tBool := false, true
	branch, rootDir, bCmd, iCmd, sCmd, oDir := "prod", "web", "npm run build", "npm ci", "npm start", "dist"
	cPort := 8080
	if err := d.UpdateProjectSettings(pid, ProjectSettingsUpdate{
		IsPublic: &fBool, RepoBranch: &branch, RootDir: &rootDir,
		BuildCommand: &bCmd, InstallCommand: &iCmd, StartCommand: &sCmd,
		OutputDir: &oDir, ContainerPort: &cPort, AutoDeploy: &tBool, SPAFallback: &fBool,
	}); err != nil {
		t.Fatalf("UpdateProjectSettings failed: %v", err)
	}

	// Webhook & runtime metadata
	if err := d.SetProjectWebhook(pid, "enc-wh", 42); err != nil {
		t.Fatalf("SetProjectWebhook: %v", err)
	}
	if s, err := d.GetProjectWebhookSecretEnc(pid); err != nil || s != "enc-wh" {
		t.Fatalf("GetProjectWebhookSecretEnc: %q err=%v", s, err)
	}
	if err := d.SetProjectRuntime(pid, "cid-1", 12005, "running"); err != nil {
		t.Fatalf("SetProjectRuntime: %v", err)
	}

	// Deployments lifecycle
	depID, err := d.CreateDeployment(Deployment{ProjectID: pid, Source: "git", Status: "queued", CommitSHA: "abc", Branch: "prod", TriggeredBy: &uid})
	if err != nil {
		t.Fatalf("CreateDeployment: %v", err)
	}
	if err := d.UpdateDeploymentStatus(depID, "building", "/tmp/rel", "", 90, `{}`, 123, false); err != nil {
		t.Fatalf("UpdateDeploymentStatus (non-finish): %v", err)
	}
	if err := d.UpdateDeploymentStatus(depID, "live", "/tmp/rel", "", 98, `{}`, 456, true); err != nil {
		t.Fatalf("UpdateDeploymentStatus (finish): %v", err)
	}
	if err := d.SetDeploymentLogs(depID, "line1\nline2"); err != nil {
		t.Fatalf("SetDeploymentLogs: %v", err)
	}
	if err := d.SetProjectActiveRelease(pid, depID, "/tmp/rel", "approved", 456, 98, `{}`); err != nil {
		t.Fatalf("SetProjectActiveRelease: %v", err)
	}
	if dep, err := d.GetDeployment(depID); err != nil || dep == nil || !dep.IsActive || dep.BuildLogs == "" {
		t.Fatalf("GetDeployment unexpected: %+v err=%v", dep, err)
	}
	if dep, err := d.GetDeployment(99999); err != nil || dep != nil {
		t.Fatalf("expected nil missing deployment: %+v err=%v", dep, err)
	}
	if deps, err := d.ListDeployments(pid, 0); err != nil || len(deps) != 1 {
		t.Fatalf("ListDeployments unexpected: %+v err=%v", deps, err)
	}

	// Env vars (valid + invalid + scoped)
	if err := d.UpsertEnvVar(pid, "BAD-KEY", "enc", true); err == nil {
		t.Fatal("expected invalid env key rejected")
	}
	if err := d.UpsertEnvVar(pid, "API_KEY", "enc1", true); err != nil {
		t.Fatalf("UpsertEnvVar: %v", err)
	}
	if err := d.UpsertEnvVarScoped(pid, "NEXT_PUBLIC_URL", "enc2", false, "build"); err != nil {
		t.Fatalf("UpsertEnvVarScoped: %v", err)
	}
	if cnt, err := d.CountEnvVars(pid); err != nil || cnt != 2 {
		t.Fatalf("CountEnvVars = %d err=%v", cnt, err)
	}
	if meta, err := d.ListEnvVarMeta(pid); err != nil || len(meta) != 2 {
		t.Fatalf("ListEnvVarMeta len=%d err=%v", len(meta), err)
	}
	if encs, err := d.GetAllEnvVarsEncrypted(pid); err != nil || len(encs) != 2 {
		t.Fatalf("GetAllEnvVarsEncrypted len=%d err=%v", len(encs), err)
	}
	if err := d.DeleteEnvVar(pid, "API_KEY"); err != nil {
		t.Fatalf("DeleteEnvVar: %v", err)
	}

	// Custom domains
	if _, err := d.AddCustomDomain(pid, "invalid"); err == nil {
		t.Fatal("expected invalid custom domain rejected")
	}
	cd, err := d.AddCustomDomain(pid, "custom.example.com")
	if err != nil || cd.Status != "pending" {
		t.Fatalf("AddCustomDomain: %+v err=%v", cd, err)
	}
	if r, err := d.ResolveByCustomDomain("custom.example.com"); err != nil || r != nil {
		t.Fatalf("expected unverified domain unresolved, got %+v err=%v", r, err)
	}
	if err := d.MarkCustomDomainVerified(cd.ID); err != nil {
		t.Fatalf("MarkCustomDomainVerified: %v", err)
	}
	if r, err := d.ResolveByCustomDomain("custom.example.com"); err != nil || r == nil || r.ID != pid {
		t.Fatalf("expected verified domain resolved, got %+v err=%v", r, err)
	}
	if r, err := d.ResolveByCustomDomain("bad"); err != nil || r != nil {
		t.Fatalf("expected invalid domain resolve nil, got %+v err=%v", r, err)
	}
	exp := time.Now().Add(90 * 24 * time.Hour)
	if err := d.UpdateDomainSSLStatus(cd.ID, "active", &exp); err != nil {
		t.Fatalf("UpdateDomainSSLStatus: %v", err)
	}
	if list, err := d.ListCustomDomains(pid); err != nil || len(list) != 1 {
		t.Fatalf("ListCustomDomains: %+v err=%v", list, err)
	}
	if got, err := d.GetCustomDomain(cd.ID); err != nil || got == nil {
		t.Fatalf("GetCustomDomain: %+v err=%v", got, err)
	}
	if got, err := d.GetCustomDomain(99999); err != nil || got != nil {
		t.Fatalf("expected nil missing custom domain: %+v err=%v", got, err)
	}
	if dom, err := d.DeleteCustomDomain(pid, cd.ID); err != nil || dom != "custom.example.com" {
		t.Fatalf("DeleteCustomDomain: %q err=%v", dom, err)
	}

	// API tokens
	raw, tok, err := d.CreateAPIToken(uid, "ci", "", time.Hour)
	if err != nil || tok.Scopes != "deploy,read" {
		t.Fatalf("CreateAPIToken: %+v err=%v", tok, err)
	}
	if gotUID, scopes, err := d.ValidateAPIToken(raw); err != nil || gotUID != uid || scopes != "deploy,read" {
		t.Fatalf("ValidateAPIToken: uid=%d scopes=%s err=%v", gotUID, scopes, err)
	}
	if _, _, err := d.ValidateAPIToken("bad_prefix"); err != ErrInvalidSession {
		t.Fatalf("expected ErrInvalidSession for bad prefix, got %v", err)
	}
	if list, err := d.ListAPITokens(uid); err != nil || len(list) != 1 {
		t.Fatalf("ListAPITokens: %+v err=%v", list, err)
	}
	if err := d.DeleteAPIToken(uid, tok.ID); err != nil {
		t.Fatalf("DeleteAPIToken: %v", err)
	}

	// GitHub account linking
	ghUID, err := d.FindOrCreateGitHubUser("", "gh-101", "octocat", "Octo Cat", "enc-gh")
	if err != nil || ghUID <= 0 {
		t.Fatalf("FindOrCreateGitHubUser: %v", err)
	}
	if ghUID2, err := d.FindOrCreateGitHubUser("", "gh-101", "octocat", "Octo Cat", "enc-gh2"); err != nil || ghUID2 != ghUID {
		t.Fatalf("repeat FindOrCreateGitHubUser mismatch: %d vs %d err=%v", ghUID2, ghUID, err)
	}
	if err := d.LinkGitHubAccount(uid, "gh-202", "ownergh", "tok-enc"); err != nil {
		t.Fatalf("LinkGitHubAccount: %v", err)
	}
	if conn, err := d.GetGitHubConnection(uid); err != nil || !conn.Connected || conn.Username != "ownergh" {
		t.Fatalf("GetGitHubConnection: %+v err=%v", conn, err)
	}
	if tokEnc, err := d.GetGitHubTokenEnc(uid); err != nil || tokEnc != "tok-enc" {
		t.Fatalf("GetGitHubTokenEnc: %q err=%v", tokEnc, err)
	}
	if err := d.UnlinkGitHubAccount(uid); err != nil {
		t.Fatalf("UnlinkGitHubAccount: %v", err)
	}
	if _, err := d.FindOrCreateGitHubUser("owner@example.com", "gh-999", "other", "Other", "t"); err != nil {
		t.Fatalf("expected unlinked non-admin email linkable: %v", err)
	}
	if _, err := d.FindOrCreateGitHubUser("owner@example.com", "gh-888", "hijack", "Hijack", "t"); err == nil {
		t.Fatal("expected different github id rejected for already-linked email")
	}

	// Force delete project (cleans dependent rows & preserves audit)
	d.RecordAuditLog(&pid, "test.action", &uid, "meta")
	if err := d.DeleteProjectForce(pid); err != nil {
		t.Fatalf("DeleteProjectForce: %v", err)
	}
	if p, _ := d.GetProjectDetail(pid); p != nil {
		t.Fatal("expected project deleted")
	}
}

func TestV4SystemsServicesBackupsCronsAndFlags(t *testing.T) {
	d := setupTestDB(t)
	uid, _ := d.CreatePasswordUser("v4@example.com", "StrongPass99", "V4")
	pid, err := d.CreateProject(CreateProjectParams{
		OwnerID:     &uid,
		Subdomain:   "v4-app",
		ProjectType: "dynamic",
		Status:      "approved",
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	_ = d.SetProjectRuntime(pid, "cid-v4", 12010, "running")

	// Systems config get + empty update + full update
	if cfg, err := d.GetSystemsConfig(99999); err != nil || cfg != nil {
		t.Fatalf("expected nil missing systems config, got %+v err=%v", cfg, err)
	}
	if err := d.UpdateSystemsConfig(pid, SystemsConfigUpdate{}); err != nil {
		t.Fatalf("empty UpdateSystemsConfig: %v", err)
	}
	idleMin, maxRPM, cw := 5, 120, 25
	maxEgress := int64(500)
	sMode, bAction, eMode, eAllow := "pause", "suspend", "allowlist", "api.stripe.com"
	if err := d.UpdateSystemsConfig(pid, SystemsConfigUpdate{
		IdleSleepMinutes: &idleMin, SleepMode: &sMode, MaxRequestsPerMin: &maxRPM,
		MaxEgressMB: &maxEgress, BreakerAction: &bAction, CanaryWeight: &cw,
		EgressMode: &eMode, EgressAllowlist: &eAllow,
	}); err != nil {
		t.Fatalf("UpdateSystemsConfig: %v", err)
	}
	cfg, err := d.GetSystemsConfig(pid)
	if err != nil || cfg.SleepMode != "pause" || cfg.CanaryWeight != 25 || cfg.EgressMode != "allowlist" {
		t.Fatalf("unexpected SystemsConfig: %+v err=%v", cfg, err)
	}

	// Breaker state, canary, manifest, idle & allowlist lists
	d.TouchProjectRequest(pid)
	_, _ = d.conn.Exec(`UPDATE projects SET last_request_at = datetime('now', '-60 minutes') WHERE id = ?`, pid)
	d.SaveBreakerState(pid, 4096, true, "egress cap")
	if err := d.SetCanaryTarget(pid, 1, "canary-cid", 12011, 10); err != nil {
		t.Fatalf("SetCanaryTarget: %v", err)
	}
	depID, _ := d.CreateDeployment(Deployment{ProjectID: pid, Source: "git", Status: "live"})
	if err := d.SetDeploymentManifest(depID, `{"node":"20"}`); err != nil {
		t.Fatalf("SetDeploymentManifest: %v", err)
	}
	if m, err := d.GetDeploymentManifest(depID); err != nil || m != `{"node":"20"}` {
		t.Fatalf("GetDeploymentManifest: %q err=%v", m, err)
	}
	if idle, err := d.ListIdleRunningDynamicProjects(); err != nil || len(idle) != 1 {
		t.Fatalf("ListIdleRunningDynamicProjects: %+v err=%v", idle, err)
	}
	if cfgs, cids, err := d.ListActiveEgressAllowlistProjects(); err != nil || len(cfgs) != 1 || cids[0] != "cid-v4" {
		t.Fatalf("ListActiveEgressAllowlistProjects: %+v %+v err=%v", cfgs, cids, err)
	}
	if seeds, err := d.ListAllBreakerSeeds(); err != nil || len(seeds) != 1 || !seeds[0].BreakerTripped {
		t.Fatalf("ListAllBreakerSeeds: %+v err=%v", seeds, err)
	}

	// PR previews
	prevID, _ := d.CreateProject(CreateProjectParams{OwnerID: &uid, Subdomain: "v4-app-pr-7", ProjectType: "dynamic", Status: "approved"})
	if err := d.MarkProjectAsPreview(prevID, pid, 7); err != nil {
		t.Fatalf("MarkProjectAsPreview: %v", err)
	}
	if fp, err := d.FindPreviewProject(pid, 7); err != nil || fp == nil || fp.ID != prevID {
		t.Fatalf("FindPreviewProject: %+v err=%v", fp, err)
	}
	if list, err := d.ListPreviews(pid); err != nil || len(list) != 1 {
		t.Fatalf("ListPreviews: %+v err=%v", list, err)
	}

	// Managed services & backups
	if err := d.UpsertProjectService(ProjectService{
		ProjectID: pid, ServiceType: "postgres", ContainerID: "pg-1", ContainerName: "gh-pg-1",
		NetworkName: "gh-net-1", DBName: "appdb", Status: "running",
	}, "enc-db-url"); err != nil {
		t.Fatalf("UpsertProjectService: %v", err)
	}
	if svcs, err := d.ListProjectServices(pid); err != nil || len(svcs) != 1 {
		t.Fatalf("ListProjectServices: %+v err=%v", svcs, err)
	}
	if s, err := d.GetProjectService(pid, "postgres"); err != nil || s == nil || s.DBName != "appdb" {
		t.Fatalf("GetProjectService: %+v err=%v", s, err)
	}
	if s, err := d.GetProjectService(pid, "redis"); err != nil || s != nil {
		t.Fatalf("expected nil missing service: %+v err=%v", s, err)
	}
	if err := d.DeleteProjectService(pid, "postgres"); err != nil {
		t.Fatalf("DeleteProjectService: %v", err)
	}
	bk, err := d.RecordProjectBackup(pid, "postgres", "/tmp/bk.sql.gz", 1024)
	if err != nil {
		t.Fatalf("RecordProjectBackup: %v", err)
	}
	if got, err := d.GetProjectBackup(pid, bk.ID); err != nil || got == nil || got.SizeBytes != 1024 {
		t.Fatalf("GetProjectBackup: %+v err=%v", got, err)
	}
	if got, err := d.GetProjectBackup(pid, 99999); err != nil || got != nil {
		t.Fatalf("expected nil missing backup: %+v err=%v", got, err)
	}
	if bks, err := d.ListProjectBackups(pid); err != nil || len(bks) != 1 {
		t.Fatalf("ListProjectBackups: %+v err=%v", bks, err)
	}

	// Crons
	cron, err := d.CreateProjectCron(ProjectCron{ProjectID: pid, Name: "ping", Schedule: "*/5 * * * *", Path: "/api/ping", Method: "invalid"})
	if err != nil || cron.Method != "GET" {
		t.Fatalf("CreateProjectCron: %+v err=%v", cron, err)
	}
	if crons, err := d.ListProjectCrons(pid); err != nil || len(crons) != 1 {
		t.Fatalf("ListProjectCrons: %+v err=%v", crons, err)
	}
	if enabled, err := d.ListAllEnabledCrons(); err != nil || len(enabled) != 1 {
		t.Fatalf("ListAllEnabledCrons: %+v err=%v", enabled, err)
	}
	d.UpdateCronRun(cron.ID, 200, 42)
	if err := d.DeleteProjectCron(pid, cron.ID); err != nil {
		t.Fatalf("DeleteProjectCron: %v", err)
	}
	if got, err := d.GetProjectCron(pid, cron.ID); err != nil || got != nil {
		t.Fatalf("expected nil deleted cron: %+v err=%v", got, err)
	}

	// Detected env, probe, receipt, capture, auto_beacon, notify webhook, geohost.toml
	if err := d.SaveDetectedEnvVars(pid, ""); err != nil {
		t.Fatalf("SaveDetectedEnvVars: %v", err)
	}
	if raw, err := d.GetDetectedEnvVars(pid); err != nil || raw != "[]" {
		t.Fatalf("GetDetectedEnvVars: %q err=%v", raw, err)
	}
	if err := d.SaveProjectProbe(pid, `{"status":200}`); err != nil {
		t.Fatalf("SaveProjectProbe: %v", err)
	}
	if raw, err := d.GetProjectProbe(pid); err != nil || raw != `{"status":200}` {
		t.Fatalf("GetProjectProbe: %q err=%v", raw, err)
	}
	if err := d.SaveProjectReceipt(pid, `{"sig":"ok"}`); err != nil {
		t.Fatalf("SaveProjectReceipt: %v", err)
	}
	if raw, err := d.GetProjectReceipt(pid); err != nil || raw != `{"sig":"ok"}` {
		t.Fatalf("GetProjectReceipt: %q err=%v", raw, err)
	}
	if err := d.SetProjectCaptureEnabled(pid, true); err != nil {
		t.Fatalf("SetProjectCaptureEnabled: %v", err)
	}
	if ids, err := d.ListCaptureEnabledProjects(); err != nil || len(ids) != 1 {
		t.Fatalf("ListCaptureEnabledProjects: %+v err=%v", ids, err)
	}
	if err := d.SetProjectAutoBeacon(pid, true); err != nil {
		t.Fatalf("SetProjectAutoBeacon: %v", err)
	}
	if !d.GetProjectAutoBeacon(pid) {
		t.Fatal("expected auto_beacon true")
	}
	if ids, err := d.ListAutoBeaconProjects(); err != nil || len(ids) != 1 {
		t.Fatalf("ListAutoBeaconProjects: %+v err=%v", ids, err)
	}
	if err := d.SetProjectNotifyWebhook(pid, "enc-hook"); err != nil {
		t.Fatalf("SetProjectNotifyWebhook: %v", err)
	}
	if raw, err := d.GetProjectNotifyWebhook(pid); err != nil || raw != "enc-hook" {
		t.Fatalf("GetProjectNotifyWebhook: %q err=%v", raw, err)
	}
	if err := d.SetProjectConfigTOML(pid, "[headers]\n"); err != nil {
		t.Fatalf("SetProjectConfigTOML: %v", err)
	}
	if raw := d.GetProjectConfigTOML(pid); raw != "[headers]\n" {
		t.Fatalf("GetProjectConfigTOML: %q", raw)
	}
	if m, err := d.ListProjectsWithConfigTOML(); err != nil || len(m) != 1 {
		t.Fatalf("ListProjectsWithConfigTOML: %+v err=%v", m, err)
	}
}

func TestAnalyticsRolling24hPlatformAndEngagement(t *testing.T) {
	d := setupTestDB(t)
	uid, _ := d.CreatePasswordUser("an@example.com", "StrongPass99", "AN")
	pid, _ := d.CreateProject(CreateProjectParams{OwnerID: &uid, Subdomain: "an-app", ProjectType: "dynamic", Status: "approved"})
	depID, _ := d.CreateDeployment(Deployment{ProjectID: pid, Source: "git", Status: "live"})
	_ = d.UpdateDeploymentStatus(depID, "live", "/tmp/r", "", 100, "{}", 10, true)

	now := time.Now().UTC()
	// Empty batch no-op
	if err := d.BatchRecordPageviews(nil); err != nil {
		t.Fatalf("empty BatchRecordPageviews: %v", err)
	}
	events := []PageviewEvent{
		{ProjectID: pid, VisitorHash: "h1", Path: "/", Referrer: "google.com", Channel: "Organic Search", Country: "IN", TrafficClass: "human", CreatedAt: now.Add(-2 * time.Hour)},
		{ProjectID: pid, VisitorHash: "h1", Path: "/pricing", Referrer: "google.com", Channel: "Organic Search", Country: "IN", TrafficClass: "human", CreatedAt: now.Add(-1 * time.Hour)},
		{ProjectID: pid, VisitorHash: "h2", Path: "/", Referrer: "chatgpt.com", Channel: "AI Assistant", UTMSource: "chatgpt", UTMCampaign: "launch", Country: "US", TrafficClass: "human", CreatedAt: now.Add(-30 * time.Minute)},
		{ProjectID: pid, VisitorHash: "b1", Path: "/", TrafficClass: "ai_training", BotName: "GPTBot (OpenAI)", BotScore: 100, CreatedAt: now.Add(-25 * time.Hour)},
		{ProjectID: pid, VisitorHash: "b2", Path: "/", TrafficClass: "search_engine", BotName: "Googlebot", BotScore: 100, CreatedAt: now.Add(-15 * time.Minute)},
	}
	if err := d.BatchRecordPageviews(events); err != nil {
		t.Fatalf("BatchRecordPageviews: %v", err)
	}
	if err := d.RecordEngagementEvent(EngagementEvent{
		ProjectID: pid, VisitorHash: "h1", Path: "/", DurationSec: 45, ScrollPct: 80, Viewport: "desktop", Locale: "en-US", JSVerified: true,
	}); err != nil {
		t.Fatalf("RecordEngagementEvent: %v", err)
	}

	// 24h rolling project summary (humans only)
	sum24, err := d.GetAnalyticsSummary(pid, 1, true)
	if err != nil {
		t.Fatalf("GetAnalyticsSummary 24h: %v", err)
	}
	if len(sum24.ByDay) != 24 || sum24.TotalPageviews != 3 || sum24.JSVerifiedCount != 1 || sum24.AvgScrollPct != 80 {
		t.Fatalf("unexpected 24h summary: days=%d pv=%d js=%d scroll=%d", len(sum24.ByDay), sum24.TotalPageviews, sum24.JSVerifiedCount, sum24.AvgScrollPct)
	}

	// Platform analytics (both 24h and 7d)
	pa24, err := d.GetPlatformAnalytics(1, false)
	if err != nil || len(pa24.ByDay) != 24 || pa24.TotalProjects != 1 || pa24.SucceededDeploys != 1 {
		t.Fatalf("unexpected platform 24h analytics: %+v err=%v", pa24, err)
	}
	pa7, err := d.GetPlatformAnalytics(7, true)
	if err != nil || len(pa7.ByDay) != 7 || pa7.TotalPageviews != 3 || pa7.AICrawlerHits != 1 {
		t.Fatalf("unexpected platform 7d analytics: pv=%d ai=%d err=%v", pa7.TotalPageviews, pa7.AICrawlerHits, err)
	}

	// Helpers
	if growthPct(5, 0) != 100 || growthPct(0, 0) != 0 || growthPct(15, 10) != 50 {
		t.Fatal("unexpected growthPct output")
	}
}

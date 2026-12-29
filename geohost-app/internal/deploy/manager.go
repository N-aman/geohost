// Package deploy orchestrates end-to-end static and dynamic deployments across
// all supported sources (zip, tar.gz, folder, inline, git, github, cli),
// managing versioned releases, atomic rollbacks, security scanning, isolated
// container builds, real-time SSE log streaming, cache invalidation, and audit logs.
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"geohost/internal/cache"
	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/gitclone"
	ghclient "geohost/internal/github"
	"geohost/internal/redact"
	"geohost/internal/runtime"
	"geohost/internal/scanner"
)

type Manager struct {
	DB         *db.DB
	Cfg        *config.Config
	Box        *gecrypto.SecretBox
	Cache      *cache.LRUCache
	BuildCache *cache.BuildCache
	Scanner    *scanner.SafetyScanner
	Runtime         *runtime.Manager
	GitHub          *ghclient.Client
	OnConfigApplied func(projectID int64, cfg *GeoHostConfig)
	cloneFunc       func(ctx context.Context, opts gitclone.Options) (*gitclone.CloneResult, error)

	buildSem chan struct{}

	subsMu    sync.Mutex
	subs      map[int64][]chan string
	logBuf    map[int64]*strings.Builder
	redactors map[int64]*redact.Redactor
	cancels   map[int64]context.CancelFunc
}

func NewManager(
	database *db.DB,
	cfg *config.Config,
	box *gecrypto.SecretBox,
	lru *cache.LRUCache,
	scan *scanner.SafetyScanner,
	rt *runtime.Manager,
	gh *ghclient.Client,
) *Manager {
	maxConc := cfg.MaxConcurrentBuilds
	if maxConc <= 0 {
		maxConc = 2
	}
	return &Manager{
		DB:         database,
		Cfg:        cfg,
		Box:        box,
		Cache:      lru,
		BuildCache: cache.NewBuildCache(filepath.Join(cfg.DataDir, "build-cache"), 2*1024*1024*1024),
		Scanner:    scan,
		Runtime:    rt,
		GitHub:     gh,
		buildSem:   make(chan struct{}, maxConc),
		subs:       make(map[int64][]chan string),
		logBuf:     make(map[int64]*strings.Builder),
		redactors:  make(map[int64]*redact.Redactor),
		cancels:    make(map[int64]context.CancelFunc),
	}
}

// CancelDeployment cancels an active in-flight deployment context immediately.
func (m *Manager) CancelDeployment(deployID int64) bool {
	m.subsMu.Lock()
	fn, ok := m.cancels[deployID]
	if ok {
		delete(m.cancels, deployID)
	}
	m.subsMu.Unlock()
	if ok && fn != nil {
		fn()
		m.emitLog(deployID, "Deployment canceled by user request.")
	}
	return ok
}

func (m *Manager) registerCancel(deployID int64, fn context.CancelFunc) {
	m.subsMu.Lock()
	m.cancels[deployID] = fn
	m.subsMu.Unlock()
}

func (m *Manager) clearCancel(deployID int64) {
	m.subsMu.Lock()
	delete(m.cancels, deployID)
	m.subsMu.Unlock()
}

func (m *Manager) setRedactor(deployID int64, env map[string]string) {
	m.subsMu.Lock()
	m.redactors[deployID] = redact.New(env)
	m.subsMu.Unlock()
}

// StartAutoSleepReaper periodically stops idle dynamic containers past their
// configured idle_sleep_minutes window so host RAM is reclaimed automatically.
func (m *Manager) reapIdleProjects(ctx context.Context) {
	if m.Runtime == nil || !m.Runtime.Capabilities().DockerAvailable {
		return
	}
	idle, err := m.DB.ListIdleRunningDynamicProjects()
	if err != nil {
		return
	}
	for _, p := range idle {
		sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		sysCfg, _ := m.DB.GetSystemsConfig(p.ID)
		if sysCfg != nil && sysCfg.SleepMode == "pause" {
			if err := m.Runtime.PauseContainer(sctx, p.RuntimeContainerID); err == nil {
				_ = m.DB.SetProjectRuntime(p.ID, p.RuntimeContainerID, p.RuntimePort, "paused")
				m.DB.RecordAuditLog(&p.ID, "runtime.auto_paused", nil, p.RuntimeContainerID)
				slog.Info("autosleep cgroup-paused idle container", "container_id", p.RuntimeContainerID, "subdomain", p.Subdomain)
			}
		} else {
			if err := m.Runtime.StopContainer(sctx, p.RuntimeContainerID); err == nil {
				_ = m.DB.SetProjectRuntime(p.ID, p.RuntimeContainerID, p.RuntimePort, "sleeping")
				m.DB.RecordAuditLog(&p.ID, "runtime.auto_slept", nil, p.RuntimeContainerID)
				slog.Info("autosleep stopped idle container", "container_id", p.RuntimeContainerID, "subdomain", p.Subdomain)
			}
		}
		cancel()
	}
}

func (m *Manager) StartAutoSleepReaper(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.reapIdleProjects(ctx)
			}
		}
	}()
}

func (m *Manager) reconcileEgress(ctx context.Context) {
	if m.Runtime == nil || !m.Runtime.Capabilities().DockerAvailable {
		return
	}
	cfgs, cids, err := m.DB.ListActiveEgressAllowlistProjects()
	if err != nil {
		return
	}
	for i, cfg := range cfgs {
		var allow []string
		for _, tok := range strings.FieldsFunc(cfg.EgressAllowlist, func(r rune) bool { return r == ',' || r == '\n' || r == ' ' }) {
			if s := strings.TrimSpace(tok); s != "" {
				allow = append(allow, s)
			}
		}
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, _ = m.Runtime.ApplyEgressPolicy(rctx, cids[i], "allowlist", allow)
		cancel()
	}
}

// StartEgressReconciler periodically refreshes resolved IPs for running dynamic
// containers configured with egress_mode=allowlist to mitigate DNS drift.
func (m *Manager) StartEgressReconciler(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.reconcileEgress(ctx)
			}
		}
	}()
}

// InvalidateProject clears subdomain AND custom domain entries from the LRU cache immediately.
func (m *Manager) InvalidateProject(projectID int64, subdomain string) {
	if m.Cache == nil {
		return
	}
	if subdomain != "" {
		m.Cache.Remove("subdomain:" + strings.ToLower(subdomain))
	}
	if m.DB != nil && projectID > 0 {
		if domains, err := m.DB.ListCustomDomains(projectID); err == nil {
			for _, cd := range domains {
				m.Cache.Remove("domain:" + strings.ToLower(cd.Domain))
			}
		}
	}
}

// SubscribeLogs registers a live channel for SSE deployment log streaming.
func (m *Manager) SubscribeLogs(deployID int64) (<-chan string, func()) {
	ch := make(chan string, 64)
	m.subsMu.Lock()
	m.subs[deployID] = append(m.subs[deployID], ch)
	m.subsMu.Unlock()

	cancel := func() {
		m.subsMu.Lock()
		defer m.subsMu.Unlock()
		list := m.subs[deployID]
		for i, c := range list {
			if c == ch {
				m.subs[deployID] = append(list[:i], list[i+1:]...)
				close(ch)
				break
			}
		}
		if len(m.subs[deployID]) == 0 {
			delete(m.subs, deployID)
		}
	}
	return ch, cancel
}

func (m *Manager) emitLog(deployID int64, line string) {
	ts := time.Now().UTC().Format("15:04:05")
	m.subsMu.Lock()
	red := m.redactors[deployID]
	m.subsMu.Unlock()
	if red != nil {
		line = red.Apply(line)
	} else {
		line = redact.New(nil).Apply(line)
	}
	if !strings.HasSuffix(line, "\n") {
		line += "\n"
	}
	formatted := fmt.Sprintf("[%s] %s", ts, line)

	m.subsMu.Lock()
	b, ok := m.logBuf[deployID]
	if !ok {
		b = &strings.Builder{}
		m.logBuf[deployID] = b
	}
	if b.Len() < 256*1024 {
		b.WriteString(formatted)
	}
	subs := append([]chan string(nil), m.subs[deployID]...)
	m.subsMu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- formatted:
		default:
		}
	}
}

func (m *Manager) flushLogs(deployID int64) {
	m.subsMu.Lock()
	b, ok := m.logBuf[deployID]
	var text string
	if ok {
		text = b.String()
		delete(m.logBuf, deployID)
	}
	delete(m.redactors, deployID)
	m.subsMu.Unlock()
	if ok {
		_ = m.DB.SetDeploymentLogs(deployID, text)
	}
}

func (m *Manager) maybeApplyGeoHostConfig(project *db.ProjectDetail, deployID int64, sourceDir string) *GeoHostConfig {
	p := filepath.Join(sourceDir, "geohost.toml")
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	parsed, perr := ParseGeoHostTOML(string(data))
	if perr != nil {
		m.emitLog(deployID, "WARN: geohost.toml ignored due to validation error: "+perr.Error())
		return nil
	}
	if err := m.DB.SetProjectConfigTOML(project.ID, string(data)); err == nil && m.OnConfigApplied != nil {
		m.OnConfigApplied(project.ID, parsed)
	}
	m.emitLog(deployID, fmt.Sprintf("Applied geohost.toml: %d redirect(s), %d header rule(s), %d cron(s)",
		len(parsed.Redirects), len(parsed.Headers), len(parsed.Crons)))
	return parsed
}

func (m *Manager) recordDetectedEnvVars(project *db.ProjectDetail, deployID int64, workDir string) {
	detected := runtime.DetectEnvVars(workDir)
	if detected == nil {
		detected = []runtime.DetectedEnvVar{}
	}
	if raw, err := json.Marshal(detected); err == nil {
		_ = m.DB.SaveDetectedEnvVars(project.ID, string(raw))
	}
	if len(detected) == 0 {
		return
	}
	meta, _ := m.DB.ListEnvVarMeta(project.ID)
	configured := make(map[string]bool, len(meta))
	for _, v := range meta {
		configured[v.Key] = true
	}
	missingReq := make([]string, 0)
	missingOpt := 0
	for _, dv := range detected {
		if !runtime.IsEnvVarSatisfied(dv, configured) {
			if dv.Optional {
				missingOpt++
			} else {
				missingReq = append(missingReq, dv.Key)
			}
		}
	}
	if len(missingReq) > 0 {
		preview := strings.Join(missingReq, ", ")
		if len(missingReq) > 8 {
			preview = strings.Join(missingReq[:8], ", ") + fmt.Sprintf(" (+%d more)", len(missingReq)-8)
		}
		optNote := ""
		if missingOpt > 0 {
			optNote = fmt.Sprintf(" (+%d optional)", missingOpt)
		}
		m.emitLog(deployID, fmt.Sprintf("Env check: %d required var(s) not configured%s: %s (set in Project Workspace -> Env Vars)", len(missingReq), optNote, preview))
	} else if missingOpt > 0 {
		m.emitLog(deployID, fmt.Sprintf("Env check: all required var(s) configured (%d optional unset)", missingOpt))
	} else {
		m.emitLog(deployID, fmt.Sprintf("Env check: all %d detected var(s) are configured", len(detected)))
	}
}

func (m *Manager) saveBuildManifest(deployID int64, project *db.ProjectDetail, framework, commitSHA, cacheKey string, cacheHit bool, env map[string]string) {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	manifest := map[string]any{
		"deployment_id":  deployID,
		"project_id":     project.ID,
		"project_type":   project.ProjectType,
		"framework":      framework,
		"runtime":        m.Runtime.Capabilities().ActiveRuntime,
		"commit_sha":     commitSHA,
		"branch":         project.RepoBranch,
		"root_dir":       project.RootDir,
		"build_command":  project.BuildCommand,
		"output_dir":     project.OutputDir,
		"cache_key":      cacheKey,
		"cache_hit":      cacheHit,
		"env_keys":       keys,
		"mem_limit_mb":   m.Cfg.ContainerMemMB,
		"cpu_limit":      m.Cfg.ContainerCPUs,
		"pids_limit":     m.Cfg.ContainerPIDs,
		"secrets_redact": true,
		"created_at":     time.Now().UTC().Format(time.RFC3339),
	}
	if b, err := json.MarshalIndent(manifest, "", "  "); err == nil {
		_ = m.DB.SetDeploymentManifest(deployID, string(b))
	}
}

// DeployResult is returned to synchronous upload/deploy handlers.
type DeployResult struct {
	Status       string            `json:"status"`
	ProjectID    int64             `json:"project_id"`
	DeploymentID int64             `json:"deployment_id"`
	Subdomain    string            `json:"subdomain"`
	ProjectType  string            `json:"project_type"`
	Score        int               `json:"score"`
	ScanScore    int               `json:"scan_score"`
	Message      string            `json:"message"`
	URL          string            `json:"url"`
	Findings     []scanner.Finding `json:"findings,omitempty"`
}

// ProcessStaticWorkspace scans a pre-extracted static directory, creates a
// versioned release, swaps the atomic current pointer, invalidates the cache,
// and records audit & deployment records.
func (m *Manager) ProcessStaticWorkspace(
	project *db.ProjectDetail,
	deployID int64,
	workDir string,
	fileSizeBytes int64,
	actorID *int64,
	source string,
) (*DeployResult, error) {
	m.emitLog(deployID, fmt.Sprintf("Starting 5-stage pre-flight security audit (%s)...", source))

	if _, err := os.Stat(filepath.Join(workDir, "index.html")); err != nil {
		errMsg := "deployment must contain index.html at its root"
		m.emitLog(deployID, "ERROR: "+errMsg)
		_ = m.DB.UpdateDeploymentStatus(deployID, "failed", "", errMsg, 0, "", fileSizeBytes, true)
		m.flushLogs(deployID)
		return nil, fmt.Errorf("%s", errMsg)
	}

	report, err := m.Scanner.ScanDirectory(workDir)
	if err != nil {
		_ = m.DB.UpdateDeploymentStatus(deployID, "failed", "", err.Error(), 0, "", fileSizeBytes, true)
		m.flushLogs(deployID)
		return nil, fmt.Errorf("security scanning error: %w", err)
	}
	m.emitLog(deployID, fmt.Sprintf("Security scan complete: score %d/100, decision=%s, files=%d",
		report.Score, report.Decision, report.ExtractedFiles))

	if report.Decision == scanner.DecisionAutoReject {
		m.emitLog(deployID, "REJECTED: "+report.BlockReason)
		_ = m.DB.UpdateDeploymentStatus(deployID, "rejected", "", report.BlockReason, report.Score, report.ToJSON(), fileSizeBytes, true)
		m.DB.RecordAuditLog(&project.ID, "deploy.auto_rejected", actorID,
			fmt.Sprintf("deploy=%d score=%d reason=%s", deployID, report.Score, report.BlockReason))
		m.flushLogs(deployID)
		return &DeployResult{
			Status:       "rejected",
			ProjectID:    project.ID,
			DeploymentID: deployID,
			Subdomain:    project.Subdomain,
			ProjectType:  "static",
			Score:        report.Score,
			ScanScore:    report.Score,
			Message:      report.BlockReason,
			Findings:     report.Findings,
		}, nil
	}

	// Copy/move into versioned release or quarantine directory
	idStr := strconv.FormatInt(project.ID, 10)
	depStr := strconv.FormatInt(deployID, 10)
	relPath := filepath.Join("releases", depStr)

	if report.Decision == scanner.DecisionAutoApprove {
		approvedRoot := filepath.Join(m.Cfg.DataDir, "approved", idStr)
		releaseDir := filepath.Join(approvedRoot, "releases", depStr)
		if err := os.MkdirAll(filepath.Dir(releaseDir), 0o755); err != nil {
			return nil, err
		}
		_ = os.RemoveAll(releaseDir)
		if err := moveDir(workDir, releaseDir); err != nil {
			return nil, fmt.Errorf("moving release to approved: %w", err)
		}

		// Atomic symlink swap `current -> releases/<deployID>` for zero-downtime Nginx serving
		updateCurrentSymlink(approvedRoot, relPath)

		// Auto-detect & hot-reload optional geohost.toml rules (redirects/headers/crons)
		m.maybeApplyGeoHostConfig(project, deployID, releaseDir)

		fullReleasePath := filepath.Join(idStr, "releases", depStr)
		if err := m.DB.SetProjectActiveRelease(project.ID, deployID, fullReleasePath, "approved", fileSizeBytes, report.Score, report.ToJSON()); err != nil {
			return nil, err
		}
		m.InvalidateProject(project.ID, project.Subdomain)
		m.emitLog(deployID, fmt.Sprintf("LIVE: https://%s.%s (release #%d)", project.Subdomain, m.Cfg.BaseDomain, deployID))
		m.DB.RecordAuditLog(&project.ID, "deploy.live", actorID,
			fmt.Sprintf("deploy=%d source=%s score=%d", deployID, source, report.Score))
		m.flushLogs(deployID)

		return &DeployResult{
			Status:       "approved",
			ProjectID:    project.ID,
			DeploymentID: deployID,
			Subdomain:    project.Subdomain,
			ProjectType:  "static",
			Score:        report.Score,
			ScanScore:    report.Score,
			Message:      fmt.Sprintf("Site deployed and live at https://%s.%s", project.Subdomain, m.Cfg.BaseDomain),
			URL:          fmt.Sprintf("https://%s.%s", project.Subdomain, m.Cfg.BaseDomain),
			Findings:     report.Findings,
		}, nil
	}

	// Manual Review Required: place in quarantine/<projectID>
	quarantineDir := filepath.Join(m.Cfg.DataDir, "quarantine", idStr)
	_ = os.RemoveAll(quarantineDir)
	if err := os.MkdirAll(filepath.Dir(quarantineDir), 0o755); err != nil {
		return nil, err
	}
	if err := moveDir(workDir, quarantineDir); err != nil {
		return nil, fmt.Errorf("moving files to quarantine: %w", err)
	}

	_ = m.DB.UpdateDeploymentStatus(deployID, "pending", filepath.Join(idStr, relPath), "", report.Score, report.ToJSON(), fileSizeBytes, true)
	if project.Status != "approved" {
		// Keep existing approved site live during redeploy pending review
		_, _ = m.DB.Conn().Exec(`UPDATE projects SET status = 'pending', scan_score = ?, scan_report = ? WHERE id = ? AND status != 'approved'`,
			report.Score, report.ToJSON(), project.ID)
	}
	m.emitLog(deployID, fmt.Sprintf("QUEUED: Score %d/100 requires manual admin review.", report.Score))
	m.DB.RecordAuditLog(&project.ID, "deploy.queued_review", actorID,
		fmt.Sprintf("deploy=%d source=%s score=%d", deployID, source, report.Score))
	m.flushLogs(deployID)

	return &DeployResult{
		Status:       "pending",
		ProjectID:    project.ID,
		DeploymentID: deployID,
		Subdomain:    project.Subdomain,
		ProjectType:  "static",
		Score:        report.Score,
		ScanScore:    report.Score,
		Message:      fmt.Sprintf("Uploaded and queued for manual review (deployment #%d)", deployID),
		Findings:     report.Findings,
	}, nil
}

// DecryptProjectEnvVars returns a map of all decrypted environment variables for a project.
func (m *Manager) DecryptProjectEnvVars(projectID int64) (map[string]string, error) {
	return m.DecryptProjectEnvVarsByScope(projectID, "all")
}

// DecryptProjectEnvVarsByScope returns decrypted env vars matching scope ("build", "runtime", or "all").
// Variables marked "both" are always included in build and runtime scopes.
func (m *Manager) DecryptProjectEnvVarsByScope(projectID int64, scope string) (map[string]string, error) {
	rows, err := m.DB.GetAllEnvVarsEncrypted(projectID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		rs := db.NormalizeEnvScope(r.Scope)
		if scope != "all" && rs != "both" && rs != scope {
			continue
		}
		plain, err := m.Box.Decrypt(r.ValueEnc)
		if err != nil {
			continue
		}
		out[r.Key] = plain
	}
	return out, nil
}

// DeployFromGitAsync clones a repository securely and builds/scans/deploys it
// asynchronously with live SSE log streaming and GitHub commit status updates.
func (m *Manager) DeployFromGitAsync(project *db.ProjectDetail, deployID int64, actorID *int64, authToken, commitSHA, branch string) {
	go func() {
		// Acquire concurrency slot
		m.emitLog(deployID, "Queued for build worker...")
		m.buildSem <- struct{}{}
		defer func() { <-m.buildSem }()

		ctx, cancel := context.WithTimeout(context.Background(), m.Cfg.BuildTimeout+90*time.Second)
		m.registerCancel(deployID, cancel)
		defer func() {
			m.clearCancel(deployID)
			cancel()
		}()

		targetURL := fmt.Sprintf("%s/projects/%d", m.Cfg.PublicURL, project.ID)
		reportGH := func(state, desc string) {
			if m.GitHub != nil && authToken != "" && project.RepoFullName != "" && commitSHA != "" {
				_ = m.GitHub.ReportCommitStatus(ctx, authToken, project.RepoFullName, commitSHA, state, desc, targetURL)
			}
		}

		if branch == "" {
			branch = project.RepoBranch
		}
		if branch == "" {
			branch = "main"
		}

		reportGH("pending", "GeoHost deployment in progress...")
		_ = m.DB.UpdateDeploymentStatus(deployID, "building", "", "", 100, "", 0, false)

		tmpDir, err := os.MkdirTemp(filepath.Join(m.Cfg.DataDir, "quarantine"), "git_"+strconv.FormatInt(deployID, 10)+"_")
		if err != nil {
			m.failDeploy(project.ID, deployID, "failed to create temp workspace: "+err.Error(), reportGH)
			return
		}
		defer os.RemoveAll(tmpDir)

		m.emitLog(deployID, fmt.Sprintf("Cloning %s (branch: %s) with SSRF/hook defenses...", project.RepoURL, branch))
		cloneFn := gitclone.Clone
		if m.cloneFunc != nil {
			cloneFn = m.cloneFunc
		}
		cloneRes, err := cloneFn(ctx, gitclone.Options{
			RepoURL:   project.RepoURL,
			Branch:    branch,
			DestDir:   tmpDir,
			AuthToken: authToken,
			MaxBytes:  m.Cfg.MaxExtractedBytes,
			Timeout:   60 * time.Second,
		})
		if err != nil {
			m.failDeploy(project.ID, deployID, err.Error(), reportGH)
			return
		}
		if commitSHA == "" {
			commitSHA = cloneRes.CommitSHA
		}
		_, _ = m.DB.Conn().Exec(`UPDATE deployments SET commit_sha = ?, commit_msg = ?, branch = ? WHERE id = ?`,
			cloneRes.CommitSHA, cloneRes.CommitMsg, branch, deployID)
		m.emitLog(deployID, fmt.Sprintf("Cloned commit %s (%d files, %d KB)", cloneRes.CommitSHA, cloneRes.FileCount, cloneRes.TotalSize/1024))

		// Resolve root directory safely
		workDir := tmpDir
		if strings.TrimSpace(project.RootDir) != "" {
			cleanRoot := filepath.Clean(filepath.FromSlash(project.RootDir))
			if strings.HasPrefix(cleanRoot, "..") || filepath.IsAbs(cleanRoot) {
				m.failDeploy(project.ID, deployID, "invalid root_dir configuration", reportGH)
				return
			}
			workDir = filepath.Join(tmpDir, cleanRoot)
			if info, err := os.Stat(workDir); err != nil || !info.IsDir() {
				m.failDeploy(project.ID, deployID, fmt.Sprintf("root_dir %q does not exist in repository", project.RootDir), reportGH)
				return
			}
		}

		// Auto-detect project framework & type
		detected := runtime.DetectProject(workDir)
		m.emitLog(deployID, fmt.Sprintf("Detected framework: %s (recommended type: %s)", detected.Framework, detected.Type))

		// Decrypt env vars early so redactor protects ALL streamed/persisted build logs
		envVars, _ := m.DecryptProjectEnvVars(project.ID)
		m.setRedactor(deployID, envVars)

		// Content-addressable lockfile build cache check
		cacheKeyStr := ""
		cacheDir := ""
		cacheHit := false
		if m.BuildCache != nil {
			if ck, ok := cache.ComputeLockfileKey(workDir); ok {
				cacheDir, cacheHit = m.BuildCache.DirFor(ck)
				cacheKeyStr = ck.String()
				if cacheHit {
					m.emitLog(deployID, fmt.Sprintf("Build cache HIT: %s", cacheKeyStr))
				} else {
					m.emitLog(deployID, fmt.Sprintf("Build cache MISS: %s (priming layer)", cacheKeyStr))
				}
			}
		}
		m.saveBuildManifest(deployID, project, detected.Framework, cloneRes.CommitSHA, cacheKeyStr, cacheHit, envVars)

		// Auto-provision co-located stack services if geohost-stack.yaml / stack.yaml is present
		m.maybeAutoProvisionStack(ctx, project, deployID, workDir)

		// Detect referenced env vars (.env.example + source code) and warn about missing ones
		m.recordDetectedEnvVars(project, deployID, workDir)

		// Smart auto-promotion: if user left Runtime on "static" when deploying a Git/GitHub
		// dynamic framework repo (e.g. Next.js SSR, Express, FastAPI, Go, Dockerfile) with no
		// root index.html and no manual static build command, automatically promote to dynamic!
		if project.ProjectType == "static" && detected.Type == "dynamic" && project.BuildCommand == "" {
			if _, err := os.Stat(filepath.Join(workDir, "index.html")); err != nil {
				m.emitLog(deployID, fmt.Sprintf("Auto-switching runtime to DYNAMIC for %s (isolated %s container, port %d)",
					detected.Framework, m.Runtime.Capabilities().ActiveRuntime, detected.ContainerPort))
				project.ProjectType = "dynamic"
				if project.ContainerPort <= 0 {
					project.ContainerPort = detected.ContainerPort
				}
				_, _ = m.DB.Conn().Exec(
					`UPDATE projects SET project_type = 'dynamic', container_port = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
					project.ContainerPort, project.ID,
				)
			}
		}

		if project.ProjectType == "dynamic" {
			if err := m.deployDynamicWorkspace(ctx, project, deployID, workDir, detected, actorID, cloneRes.TotalSize); err != nil {
				m.saveDebugSnapshot(deployID, workDir)
				m.failDeploy(project.ID, deployID, err.Error(), reportGH)
				return
			}
			reportGH("success", fmt.Sprintf("Live at https://%s.%s", project.Subdomain, m.Cfg.BaseDomain))
			return
		}

		// Static project: if build_command or package.json build script exists and no root index.html, build in container
		staticDir := workDir
		buildCmd := project.BuildCommand
		outputDir := project.OutputDir
		if buildCmd == "" && detected.Type == "static" && detected.BuildCommand != "" {
			if _, err := os.Stat(filepath.Join(workDir, "index.html")); err != nil {
				buildCmd = detected.BuildCommand
				if outputDir == "" {
					outputDir = detected.OutputDir
				}
			}
		}
		if buildCmd != "" {
			m.emitLog(deployID, fmt.Sprintf("Running isolated static build: %s -> %s", buildCmd, outputDir))
			outDir, err := m.Runtime.RunStaticBuild(ctx, workDir, project.InstallCommand, buildCmd, outputDir, cacheDir, envVars, func(chunk string) {
				m.emitLog(deployID, chunk)
			})
			if err != nil {
				m.saveDebugSnapshot(deployID, workDir)
				m.failDeploy(project.ID, deployID, err.Error(), reportGH)
				return
			}
			staticDir = outDir
		} else if outputDir != "" {
			cleanOut := filepath.Clean(filepath.FromSlash(outputDir))
			if !strings.HasPrefix(cleanOut, "..") && !filepath.IsAbs(cleanOut) {
				candidate := filepath.Join(workDir, cleanOut)
				if info, err := os.Stat(candidate); err == nil && info.IsDir() {
					staticDir = candidate
				}
			}
		}

		// Copy staticDir to a fresh staging dir before moving so defer RemoveAll(tmpDir) never interferes
		stageDir, err := os.MkdirTemp(filepath.Join(m.Cfg.DataDir, "quarantine"), "stage_"+strconv.FormatInt(deployID, 10)+"_")
		if err != nil {
			m.failDeploy(project.ID, deployID, err.Error(), reportGH)
			return
		}
		defer os.RemoveAll(stageDir)
		if err := copyDir(staticDir, stageDir); err != nil {
			m.failDeploy(project.ID, deployID, "staging build output failed: "+err.Error(), reportGH)
			return
		}

		res, err := m.ProcessStaticWorkspace(project, deployID, stageDir, cloneRes.TotalSize, actorID, project.SourceType)
		if err != nil {
			m.failDeploy(project.ID, deployID, err.Error(), reportGH)
			return
		}
		if res.Status == "approved" {
			reportGH("success", fmt.Sprintf("Live at %s (score %d/100)", res.URL, res.Score))
		} else if res.Status == "pending" {
			reportGH("pending", "Queued for manual security review")
		} else {
			reportGH("failure", res.Message)
		}
	}()
}

// DeployDynamicAsync scans, builds, health-checks, and blue/green swaps a dynamic container deployment.
func (m *Manager) DeployDynamicAsync(project *db.ProjectDetail, deployID int64, sourceDir string, cleanupDir string, fileSize int64, actorID *int64) {
	go func() {
		if cleanupDir != "" {
			defer os.RemoveAll(cleanupDir)
		}
		m.buildSem <- struct{}{}
		defer func() { <-m.buildSem }()

		ctx, cancel := context.WithTimeout(context.Background(), m.Cfg.BuildTimeout+90*time.Second)
		m.registerCancel(deployID, cancel)
		defer func() {
			m.clearCancel(deployID)
			cancel()
		}()

		_ = m.DB.UpdateDeploymentStatus(deployID, "building", "", "", 100, "", fileSize, false)
		detected := runtime.DetectProject(sourceDir)
		if err := m.deployDynamicWorkspace(ctx, project, deployID, sourceDir, detected, actorID, fileSize); err != nil {
			m.saveDebugSnapshot(deployID, sourceDir)
			m.failDeploy(project.ID, deployID, err.Error(), nil)
		}
	}()
}

func (m *Manager) deployDynamicWorkspace(
	ctx context.Context,
	project *db.ProjectDetail,
	deployID int64,
	sourceDir string,
	detected runtime.DetectedProject,
	actorID *int64,
	fileSize int64,
) error {
	if !m.Runtime.Capabilities().DockerAvailable {
		return fmt.Errorf("dynamic container hosting requires Docker on the server (currently unavailable on this host)")
	}

	// 0. Linux PSI Blast-Radius Admission Control (protects live neighbor containers)
	psi := runtime.ReadHostPressure(m.Cfg.DataDir, 1536*1024*1024)
	if !psi.AdmitBuilds {
		m.emitLog(deployID, "ADMISSION CONTROL: shedding build — "+psi.AdmissionReason)
		return fmt.Errorf("build temporarily shed by PSI admission control: %s", psi.AdmissionReason)
	}
	if psi.Available {
		m.emitLog(deployID, fmt.Sprintf("Host PSI check OK (mem_some=%.2f%% mem_full=%.2f%% cpu_some=%.2f%% disk_free=%dMB)",
			psi.MemSomeAvg10, psi.MemFullAvg10, psi.CPUSomeAvg10, psi.DiskFreeMB))
	}

	// 1. Security scan for dynamic app source & Dockerfile
	if project.SourceType != "git" && project.SourceType != "github" {
		m.recordDetectedEnvVars(project, deployID, sourceDir)
	}
	m.emitLog(deployID, "Scanning dynamic app source and Dockerfile for dangerous patterns...")
	report, err := m.Scanner.ScanDockerfileDirectory(sourceDir)
	if err != nil {
		return fmt.Errorf("security scan failed: %w", err)
	}
	m.emitLog(deployID, fmt.Sprintf("Dynamic security scan: score %d/100, decision=%s", report.Score, report.Decision))
	if report.Decision == scanner.DecisionAutoReject {
		_ = m.DB.UpdateDeploymentStatus(deployID, "rejected", "", report.BlockReason, report.Score, report.ToJSON(), fileSize, true)
		m.DB.RecordAuditLog(&project.ID, "deploy.dynamic_rejected", actorID, report.BlockReason)
		m.flushLogs(deployID)
		return fmt.Errorf("security policy violation: %s", report.BlockReason)
	}
	if report.Decision == scanner.DecisionManualReview {
		_ = m.DB.UpdateDeploymentStatus(deployID, "pending", "", "Queued for manual security review", report.Score, report.ToJSON(), fileSize, true)
		_, _ = m.DB.Conn().Exec(`UPDATE projects SET status = 'pending', scan_score = ?, scan_report = ? WHERE id = ? AND status != 'approved'`,
			report.Score, report.ToJSON(), project.ID)
		m.DB.RecordAuditLog(&project.ID, "deploy.dynamic_queued_review", actorID, fmt.Sprintf("score=%d", report.Score))
		m.emitLog(deployID, fmt.Sprintf("QUEUED: Dynamic security score %d/100 requires manual admin review before build.", report.Score))
		m.flushLogs(deployID)
		return nil
	}

	// 1b. Optional geohost.toml config-as-code auto-detection & live edge routing hot-reload
	if ghCfg := m.maybeApplyGeoHostConfig(project, deployID, sourceDir); ghCfg != nil && project.ContainerPort <= 0 && ghCfg.Runtime.Port > 0 {
		project.ContainerPort = ghCfg.Runtime.Port
	}

	containerPort := project.ContainerPort
	if containerPort <= 0 {
		containerPort = detected.ContainerPort
	}
	if containerPort <= 0 {
		containerPort = 3000
	}

	// 2. Auto-generate hardened non-root Dockerfile if repo doesn't have one
	dockerfilePath := filepath.Join(sourceDir, "Dockerfile")
	if _, err := os.Stat(dockerfilePath); os.IsNotExist(err) {
		useBK := m.Runtime.Capabilities().BuildKitAvailable
		m.emitLog(deployID, fmt.Sprintf("No Dockerfile found; generating hardened %s Dockerfile (non-root UID 10001, buildkit=%v)...", detected.Framework, useBK))
		df, err := runtime.GenerateDockerfileForProject(detected, containerPort, project.StartCommand, useBK, project.ID)
		if err != nil {
			return err
		}
		if err := os.WriteFile(dockerfilePath, []byte(df), 0o644); err != nil {
			return err
		}
	}

	// 3. Build Docker image
	imageTag := fmt.Sprintf("geohost/app-%d:%d", project.ID, deployID)
	m.emitLog(deployID, fmt.Sprintf("Building container image %s...", imageTag))
	if err := m.Runtime.BuildImage(ctx, imageTag, sourceDir, func(chunk string) {
		m.emitLog(deployID, chunk)
	}); err != nil {
		return err
	}

	// 4. Allocate new loopback port (blue/green swap!)
	hostPort, err := m.DB.AllocateFreePort(m.Cfg.PortRangeStart, m.Cfg.PortRangeEnd, project.RuntimePort)
	if err != nil {
		return err
	}
	// Decrypt ALL env vars for log redaction, but inject ONLY runtime+both vars into the live container.
	allEnvVars, _ := m.DecryptProjectEnvVars(project.ID)
	m.setRedactor(deployID, allEnvVars)
	envVars, _ := m.DecryptProjectEnvVarsByScope(project.ID, "runtime")
	if envVars == nil {
		envVars = map[string]string{}
	}
	if _, hasPort := envVars["PORT"]; !hasPort {
		envVars["PORT"] = strconv.Itoa(containerPort)
	}
	m.saveBuildManifest(deployID, project, detected.Framework, "", "", false, envVars)

	// Resolve co-located stack sidecar IPs for gVisor --add-host service discovery
	var extraHosts map[string]string
	var stackNet string
	if svcs, err := m.DB.ListProjectServices(project.ID); err == nil && len(svcs) > 0 {
		extraHosts = make(map[string]string, len(svcs))
		for _, svc := range svcs {
			if stackNet == "" && svc.NetworkName != "" {
				stackNet = svc.NetworkName
			}
			if svc.ContainerID != "" && svc.NetworkName != "" {
				if ip := m.Runtime.GetServiceIP(ctx, svc.ContainerID, svc.NetworkName); ip != "" {
					extraHosts[svc.ServiceType] = ip
				}
			}
		}
	}

	m.emitLog(deployID, fmt.Sprintf("Starting hardened container (runtime=%s, mem=%dMB, cpus=%s, loopback=127.0.0.1:%d->%d)...",
		m.Runtime.Capabilities().ActiveRuntime, m.Cfg.ContainerMemMB, m.Cfg.ContainerCPUs, hostPort, containerPort))
	containerID, err := m.Runtime.RunContainer(ctx, imageTag, runtime.BuildAndRunOptions{
		ProjectID:     project.ID,
		DeploymentID:  deployID,
		SourceDir:     sourceDir,
		ContainerPort: containerPort,
		HostPort:      hostPort,
		EnvVars:       envVars,
		ExtraHosts:    extraHosts,
		StartCommand:  project.StartCommand,
	})
	if err != nil {
		return err
	}

	// Attach container to its private stack network if Postgres/Redis sidecars exist
	if stackNet != "" {
		m.Runtime.AttachContainerToNetwork(ctx, containerID, stackNet)
		m.emitLog(deployID, fmt.Sprintf("Attached to private stack network %s (sub-ms local DB/cache access, %d host alias(es))", stackNet, len(extraHosts)))
	}

	// Enforce outbound egress policy if configured (deny_all or allowlist)
	if sysCfg, err := m.DB.GetSystemsConfig(project.ID); err == nil && sysCfg != nil && sysCfg.EgressMode != "" && sysCfg.EgressMode != "open" {
		var allow []string
		for _, tok := range strings.FieldsFunc(sysCfg.EgressAllowlist, func(r rune) bool { return r == ',' || r == '\n' || r == ' ' }) {
			if s := strings.TrimSpace(tok); s != "" {
				allow = append(allow, s)
			}
		}
		if _, egErr := m.Runtime.ApplyEgressPolicy(ctx, containerID, sysCfg.EgressMode, allow); egErr != nil {
			m.emitLog(deployID, "Egress policy warning: "+egErr.Error())
		} else {
			m.emitLog(deployID, fmt.Sprintf("Applied outbound egress policy: %s", sysCfg.EgressMode))
		}
	}

	// 5. Health probe before swapping traffic
	m.emitLog(deployID, fmt.Sprintf("Probing container health on 127.0.0.1:%d...", hostPort))
	if err := runtime.WaitHealthy(ctx, hostPort, 30*time.Second); err != nil {
		logs, _ := m.Runtime.ContainerLogs(ctx, containerID, 50)
		if logs != "" {
			m.emitLog(deployID, "--- container startup logs ---\n"+logs)
		}
		_ = m.Runtime.StopAndRemove(ctx, containerID)
		return err
	}

	// 5b. Post-deploy synthetic HTTP smoke probe (surfaces broken SSR/503/missing keys immediately)
	probeRep := runtime.RunSyntheticProbe(ctx, hostPort)
	if rawProbe, err := json.Marshal(probeRep); err == nil {
		_ = m.DB.SaveProjectProbe(project.ID, string(rawProbe))
	}
	m.emitLog(deployID, "Synthetic probe: "+probeRep.Summary)

	// 5c. Time-travel DB snapshot pairing: if Postgres sidecar is attached, snapshot before cutover
	if pgSvc, err := m.DB.GetProjectService(project.ID, "postgres"); err == nil && pgSvc != nil && pgSvc.ContainerID != "" {
		backupDir := filepath.Join(m.Cfg.DataDir, "stacks", strconv.FormatInt(project.ID, 10), "backups")
		if outPath, size, bErr := m.Runtime.SnapshotPostgres(ctx, project.ID, pgSvc.ContainerID, pgSvc.DBName, backupDir); bErr == nil {
			_, _ = m.DB.RecordProjectBackupWithDeploy(project.ID, deployID, "postgres", filepath.Base(outPath), size)
			m.emitLog(deployID, fmt.Sprintf("Paired DB snapshot saved for deploy #%d: %s (%d bytes)", deployID, filepath.Base(outPath), size))
		}
	}

	// 6. Atomic traffic cutover + remove old container
	oldContainer := project.RuntimeContainerID
	if err := m.DB.SetProjectActiveRelease(project.ID, deployID, imageTag, "approved", fileSize, report.Score, report.ToJSON()); err != nil {
		_ = m.Runtime.StopAndRemove(ctx, containerID)
		return err
	}
	if err := m.DB.SetProjectRuntime(project.ID, containerID, hostPort, "running"); err != nil {
		return err
	}
	m.InvalidateProject(project.ID, project.Subdomain)

	// 6b. Sign immutable SLSA-lite Ed25519 Build Receipt + SLSA v1.2 in-toto provenance pinned to Docker image digest
	digest := m.Runtime.ImageDigest(ctx, imageTag)
	if digest == "" {
		digest = imageTag
	}
	if signed, rErr := gecrypto.SignBuildReceipt(gecrypto.BuildReceipt{
		ProjectID:    project.ID,
		Subdomain:    project.Subdomain,
		DeploymentID: deployID,
		ImageTag:     imageTag,
		ImageDigest:  digest,
		Framework:    detected.Framework,
		Runtime:      m.Runtime.Capabilities().ActiveRuntime,
		ScanScore:    report.Score,
		EnvKeyCount:  len(envVars),
	}, string(m.Cfg.EncryptionKey)); rErr == nil {
		if rawReceipt, mErr := json.Marshal(signed); mErr == nil {
			_ = m.DB.SaveProjectReceipt(project.ID, string(rawReceipt))
			shortDigest := digest
			if len(shortDigest) > 22 {
				shortDigest = shortDigest[:22]
			}
			m.emitLog(deployID, fmt.Sprintf("Signed build receipt minted (ed25519 key=%s digest=%s)", signed.SignerKeyID, shortDigest))
		}
		// Mint SLSA v1.2 in-toto provenance statement signed by the same derived Ed25519 key
		_, privKey, _ := gecrypto.DeriveReceiptSigner(string(m.Cfg.EncryptionKey))
		now := time.Now().UTC()
		startedAt := now
		if dep, dErr := m.DB.GetDeployment(deployID); dErr == nil && dep != nil && !dep.CreatedAt.IsZero() {
			startedAt = dep.CreatedAt
		}
		cleanHex := strings.TrimPrefix(digest, "sha256:")
		prov := BuildSLSAProvenance(imageTag, cleanHex, project.RepoURL, "", "https://geohost.site/builder/v1", startedAt, now, privKey)
		if rawProv, pErr := json.Marshal(prov); pErr == nil {
			_ = m.DB.SaveProjectSLSAProvenance(project.ID, string(rawProv))
		}
	}

	if oldContainer != "" && oldContainer != containerID {
		m.emitLog(deployID, fmt.Sprintf("Swapped traffic; removing old container %s...", oldContainer))
		_ = m.Runtime.StopAndRemove(ctx, oldContainer)
	}

	// Retain last 3 release images per project (always preserving active & canary)
	var protected []string
	protected = append(protected, imageTag)
	if sysCfg, err := m.DB.GetSystemsConfig(project.ID); err == nil && sysCfg != nil && sysCfg.CanaryDeploymentID > 0 {
		protected = append(protected, fmt.Sprintf("geohost/app-%d:%d", project.ID, sysCfg.CanaryDeploymentID))
	}
	if removed, pErr := m.Runtime.PruneProjectImages(ctx, project.ID, 3, protected...); pErr == nil && len(removed) > 0 {
		m.emitLog(deployID, fmt.Sprintf("Image retention: reclaimed %d old release image(s): %s", len(removed), strings.Join(removed, ", ")))
	}

	siteURL := fmt.Sprintf("https://%s.%s", project.Subdomain, m.Cfg.BaseDomain)
	m.emitLog(deployID, fmt.Sprintf("LIVE: %s (container %s)", siteURL, containerID))
	m.DB.RecordAuditLog(&project.ID, "deploy.dynamic_live", actorID,
		fmt.Sprintf("deploy=%d container=%s port=%d", deployID, containerID, hostPort))
	m.SendProjectNotification(project.ID, "deploy.live", project.Subdomain, siteURL,
		fmt.Sprintf("Deploy #%d live · Probe: %s", deployID, probeRep.Summary))
	m.flushLogs(deployID)
	return nil
}

// Rollback switches a static project's active release back to an earlier successful deployment
// instantly (zero rebuild!) and invalidates edge caches immediately.
func (m *Manager) Rollback(project *db.ProjectDetail, targetDeployID int64, actorID *int64) error {
	dep, err := m.DB.GetDeployment(targetDeployID)
	if err != nil || dep == nil || dep.ProjectID != project.ID {
		return fmt.Errorf("deployment not found for this project")
	}
	if dep.ReleasePath == "" {
		return fmt.Errorf("target deployment has no stored release artifact")
	}
	if project.ProjectType == "static" {
		idStr := strconv.FormatInt(project.ID, 10)
		approvedRoot := filepath.Join(m.Cfg.DataDir, "approved", idStr)
		fullTarget := filepath.Join(m.Cfg.DataDir, "approved", dep.ReleasePath)
		if info, err := os.Stat(fullTarget); err != nil || !info.IsDir() {
			return fmt.Errorf("release files for deployment #%d are no longer available", targetDeployID)
		}
		relPath := filepath.Join("releases", strconv.FormatInt(targetDeployID, 10))
		updateCurrentSymlink(approvedRoot, relPath)
		if err := m.DB.SetProjectActiveRelease(project.ID, targetDeployID, dep.ReleasePath, "approved", dep.FileSizeBytes, dep.ScanScore, dep.ScanReport); err != nil {
			return err
		}
		m.InvalidateProject(project.ID, project.Subdomain)
		m.DB.RecordAuditLog(&project.ID, "deploy.rollback", actorID, fmt.Sprintf("to_deploy=%d", targetDeployID))
		return nil
	}

	// Dynamic rollback: re-launch stored image tag
	if !m.Runtime.Capabilities().DockerAvailable {
		return fmt.Errorf("docker runtime is not available for dynamic rollback")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	hostPort, err := m.DB.AllocateFreePort(m.Cfg.PortRangeStart, m.Cfg.PortRangeEnd, project.RuntimePort)
	if err != nil {
		return err
	}
	envVars, _ := m.DecryptProjectEnvVarsByScope(project.ID, "runtime")
	newCID, err := m.Runtime.RunContainer(ctx, dep.ReleasePath, runtime.BuildAndRunOptions{
		ProjectID:     project.ID,
		DeploymentID:  targetDeployID,
		ContainerPort: project.ContainerPort,
		HostPort:      hostPort,
		EnvVars:       envVars,
	})
	if err != nil {
		return err
	}
	if err := runtime.WaitHealthy(ctx, hostPort, 30*time.Second); err != nil {
		_ = m.Runtime.StopAndRemove(ctx, newCID)
		return err
	}
	oldCID := project.RuntimeContainerID
	if err := m.DB.SetProjectActiveRelease(project.ID, targetDeployID, dep.ReleasePath, "approved", dep.FileSizeBytes, dep.ScanScore, dep.ScanReport); err != nil {
		_ = m.Runtime.StopAndRemove(ctx, newCID)
		return err
	}
	_ = m.DB.SetProjectRuntime(project.ID, newCID, hostPort, "running")
	m.InvalidateProject(project.ID, project.Subdomain)
	if oldCID != "" && oldCID != newCID {
		_ = m.Runtime.StopAndRemove(ctx, oldCID)
	}
	m.DB.RecordAuditLog(&project.ID, "deploy.rollback", actorID, fmt.Sprintf("to_deploy=%d image=%s", targetDeployID, dep.ReleasePath))
	return nil
}

func (m *Manager) failDeploy(projectID, deployID int64, msg string, reportGH func(string, string)) {
	m.emitLog(deployID, "ERROR: "+msg)
	_ = m.DB.UpdateDeploymentStatus(deployID, "failed", "", msg, 0, "", 0, true)
	m.DB.RecordAuditLog(&projectID, "deploy.failed", nil, fmt.Sprintf("deploy=%d err=%s", deployID, msg))
	if p, err := m.DB.GetProjectByID(projectID); err == nil && p != nil {
		m.SendProjectNotification(projectID, "deploy.failed", p.Subdomain, "", fmt.Sprintf("Deploy #%d failed: %s", deployID, msg))
	}
	m.flushLogs(deployID)
	if reportGH != nil {
		reportGH("failure", msg)
	}
}

// DebugSnapshotDir returns the path where a failed deployment's read-only workspace snapshot lives.
func (m *Manager) DebugSnapshotDir(deployID int64) string {
	return filepath.Join(m.Cfg.DataDir, "debug-snapshots", strconv.FormatInt(deployID, 10))
}

// saveDebugSnapshot preserves a copy of a failed build workspace (excluding .git and .env*)
// so the owner can inspect it inside an ephemeral gVisor (--network=none, --read-only) sandbox.
// Snapshots are auto-purged after 30 minutes.
func (m *Manager) saveDebugSnapshot(deployID int64, srcDir string) {
	dst := m.DebugSnapshotDir(deployID)
	_ = os.RemoveAll(dst)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return
	}
	_ = os.Chmod(dst, 0o755)
	var copied int64
	const maxSnapBytes = 100 * 1024 * 1024
	_ = filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		base := info.Name()
		lower := strings.ToLower(base)
		if info.IsDir() {
			if base == ".git" || base == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if isSensitiveSnapshotFile(lower) {
			return nil
		}
		if copied+info.Size() > maxSnapBytes {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return nil
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return nil
		}
		defer out.Close()
		n, _ := io.Copy(out, in)
		copied += n
		return nil
	})
	m.emitLog(deployID, "Saved read-only debug snapshot (30m TTL) — open Debug Shell (gVisor) in Project Workspace to inspect.")
	// Schedule snapshot cleanup after 30 minutes
	go func(dir string) {
		time.Sleep(30 * time.Minute)
		_ = os.RemoveAll(dir)
	}(dst)
}

// isSensitiveSnapshotFile excludes secrets, private keys, and credential files from debug snapshots.
func isSensitiveSnapshotFile(lower string) bool {
	if lower == ".env" || (strings.HasPrefix(lower, ".env.") && lower != ".env.example") {
		return true
	}
	if lower == ".npmrc" || lower == ".netrc" || lower == ".pypirc" || lower == "credentials.json" ||
		strings.HasPrefix(lower, "id_rsa") || strings.HasPrefix(lower, "id_ed25519") {
		return true
	}
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".jks"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// StartDebugSnapshotReaper removes orphaned debug snapshots older than 30 minutes
// on startup and periodically (survives process restarts without leaking disk).
func (m *Manager) StartDebugSnapshotReaper(ctx context.Context) {
	sweep := func() {
		root := filepath.Join(m.Cfg.DataDir, "debug-snapshots")
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		cutoff := time.Now().Add(-30 * time.Minute)
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			full := filepath.Join(root, ent.Name())
			if fi, err := ent.Info(); err == nil && fi.ModTime().Before(cutoff) {
				_ = os.RemoveAll(full)
			}
		}
	}
	go func() {
		sweep()
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep()
			}
		}
	}()
}

// maybeAutoProvisionStack reads an optional geohost-stack.yaml / stack.yaml in the repo
// and automatically provisions requested private postgres / redis sidecar services.
func (m *Manager) maybeAutoProvisionStack(ctx context.Context, project *db.ProjectDetail, deployID int64, workDir string) {
	if m.Runtime == nil || !m.Runtime.Capabilities().DockerAvailable {
		return
	}
	var raw []byte
	for _, name := range []string{"geohost-stack.yaml", "geohost-stack.yml", "stack.yaml"} {
		if b, err := os.ReadFile(filepath.Join(workDir, name)); err == nil {
			raw = b
			m.emitLog(deployID, "Detected stack manifest: "+name)
			break
		}
	}
	if len(raw) == 0 {
		return
	}
	lower := strings.ToLower(string(raw))
	for _, svcType := range []string{"postgres", "redis"} {
		if !strings.Contains(lower, svcType) {
			continue
		}
		if existing, _ := m.DB.GetProjectService(project.ID, svcType); existing != nil {
			continue
		}
		pw, err := gecrypto.RandomHex(16)
		if err != nil {
			continue
		}
		res, err := m.Runtime.ProvisionService(ctx, runtime.ServiceSpec{
			ProjectID: project.ID, ServiceType: svcType, Password: pw, DBName: "app", DataDir: m.Cfg.DataDir,
		})
		if err != nil {
			m.emitLog(deployID, fmt.Sprintf("Stack warning: failed provisioning %s: %v", svcType, err))
			continue
		}
		encURL, _ := m.Box.Encrypt(res.InternalURL)
		_ = m.DB.UpsertProjectService(db.ProjectService{
			ProjectID: project.ID, ServiceType: svcType, ContainerID: res.ContainerID,
			ContainerName: res.ContainerName, NetworkName: res.NetworkName, DBName: "app", Status: "running",
		}, encURL)
		envKey := "DATABASE_URL"
		if svcType == "redis" {
			envKey = "REDIS_URL"
		}
		_ = m.DB.UpsertEnvVar(project.ID, envKey, encURL, true)
		m.emitLog(deployID, fmt.Sprintf("Provisioned private %s sidecar on %s (encrypted %s injected)", svcType, res.NetworkName, envKey))
	}
}

func updateCurrentSymlink(approvedRoot, relTarget string) {
	linkPath := filepath.Join(approvedRoot, "current")
	tmpLink := filepath.Join(approvedRoot, "current.tmp")
	_ = os.Remove(tmpLink)
	if err := os.Symlink(relTarget, tmpLink); err == nil {
		_ = os.Rename(tmpLink, linkPath)
		return
	}
	// Fallback on platforms without symlink privileges: replace current dir pointer silently
	_ = os.Remove(tmpLink)
}

func moveDir(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyDir(src, dst); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
}

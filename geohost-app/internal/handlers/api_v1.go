package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"geohost/internal/breaker"
	"geohost/internal/cache"
	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/deploy"
	"geohost/internal/edgeproxy"
	"geohost/internal/gitclone"
	ghclient "geohost/internal/github"
	"geohost/internal/redact"
	"geohost/internal/runtime"
	"geohost/internal/scanner"
	"geohost/internal/upload"
)

type APIv1Deps struct {
	DB       *db.DB
	Cfg      *config.Config
	Box      *gecrypto.SecretBox
	Cache    *cache.LRUCache
	Deployer *deploy.Manager
	Runtime  *runtime.Manager
	GitHub   *ghclient.Client
	Breaker    *breaker.Manager
	Tunnels    *runtime.TunnelHub
	Debug      *runtime.DebugShellManager
	EdgeErrors  *edgeproxy.ErrorRing
	EdgeAssets  *edgeproxy.AssetCache
	EdgeMetrics *edgeproxy.MetricsRing
	EdgeCanary  *edgeproxy.CanaryController
	EdgeCapture *edgeproxy.CaptureStore
	AutoBeacon  *edgeproxy.AutoBeaconStore
	EdgeRouting *edgeproxy.RoutingStore
	DNSPin      *runtime.DNSPinGuard
	Snapshots   *runtime.SnapshotManager
}

// HealthzHandler reports service health.
func HealthzHandler(database *db.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := database.Conn().Ping(); err != nil {
			WriteJSONError(w, http.StatusServiceUnavailable, "database unreachable")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": "4.0.0"})
	}
}

// CapabilitiesHandler exposes real host capabilities (Docker, gVisor, Git, ClamAV, GitHub OAuth).
func CapabilitiesHandler(deps APIv1Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rc := deps.Runtime.Capabilities()
		WriteJSON(w, http.StatusOK, map[string]any{
			"docker_available": rc.DockerAvailable,
			"gvisor_available": rc.GVisorAvailable,
			"active_runtime":   rc.ActiveRuntime,
			"git_available":    gitclone.GitAvailable(),
			"clamav_available": scanner.NewClamAVClient().IsAvailable(),
			"github_oauth":     deps.GitHub != nil && deps.GitHub.Configured(),
			"google_oauth":     deps.Cfg.GoogleClientID != "",
			"base_domain":      deps.Cfg.BaseDomain,
			"max_upload_mb":    deps.Cfg.MaxUploadBytes / (1024 * 1024),
			"max_projects":     deps.Cfg.MaxProjectsPerUser,
			"container_mem_mb": deps.Cfg.ContainerMemMB,
			"container_cpus":   deps.Cfg.ContainerCPUs,
		})
	}
}

// --- Multi-method Deploy Endpoints ---

// DeployFilesHandler supports browser folder drag-and-drop uploads via multipart files + relative paths JSON.
func DeployFilesHandler(deps APIv1Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		r.Body = http.MaxBytesReader(w, r.Body, deps.Cfg.MaxUploadBytes)

		if err := r.ParseMultipartForm(deps.Cfg.MaxUploadBytes); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid multipart upload or payload exceeds limit")
			return
		}

		subdomain := strings.ToLower(strings.TrimSpace(r.FormValue("subdomain")))
		projectType := normalizeProjectType(r.FormValue("project_type"))
		isPublic := r.FormValue("is_public") != "0" && !strings.EqualFold(r.FormValue("is_public"), "false")

		if !db.ValidSubdomain(subdomain) {
			WriteJSONError(w, http.StatusBadRequest, "invalid subdomain format")
			return
		}
		if err := checkSubdomainAndQuota(deps, uid, subdomain); err != nil {
			WriteJSONError(w, http.StatusConflict, err.Error())
			return
		}

		fileHeaders := r.MultipartForm.File["files"]
		paths := r.MultipartForm.Value["paths"]
		if len(fileHeaders) == 0 {
			WriteJSONError(w, http.StatusBadRequest, "no files provided")
			return
		}
		if len(fileHeaders) > deps.Cfg.MaxExtractFiles {
			WriteJSONError(w, http.StatusBadRequest, "too many files in folder upload")
			return
		}

		var payloads []upload.FilePayload
		for i, fh := range fileHeaders {
			relPath := fh.Filename
			if i < len(paths) && strings.TrimSpace(paths[i]) != "" {
				relPath = paths[i]
			}
			f, err := fh.Open()
			if err != nil {
				WriteJSONError(w, http.StatusBadRequest, "failed reading uploaded file")
				return
			}
			data, err := io.ReadAll(io.LimitReader(f, deps.Cfg.MaxExtractedBytes+1))
			_ = f.Close()
			if err != nil {
				WriteJSONError(w, http.StatusBadRequest, "failed reading file contents")
				return
			}
			payloads = append(payloads, upload.FilePayload{Path: relPath, Content: data})
		}

		// Strip common top-level directory prefix from browser folder uploads
		payloads = stripCommonFolderPrefix(payloads)

		tmpDir, err := os.MkdirTemp(filepath.Join(deps.Cfg.DataDir, "quarantine"), "folder_")
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}
		removeTmp := true
		defer func() {
			if removeTmp {
				_ = os.RemoveAll(tmpDir)
			}
		}()

		mode := upload.ModeStatic
		if projectType == "dynamic" {
			mode = upload.ModeSource
		}
		res, err := upload.SafeWriteFiles(tmpDir, payloads, deps.Cfg.MaxExtractedBytes, deps.Cfg.MaxExtractFiles, mode)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}

		projectID, err := deps.DB.CreateProject(db.CreateProjectParams{
			OwnerID:     &uid,
			Subdomain:   subdomain,
			ProjectType: projectType,
			SourceType:  "folder",
			IsPublic:    isPublic,
			SPAFallback: true,
			Status:      "pending",
			ScanScore:   100,
		})
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to create project")
			return
		}
		depID, _ := deps.DB.CreateDeployment(db.Deployment{
			ProjectID: projectID, Source: "folder", Status: "queued", TriggeredBy: &uid,
		})
		project, _ := deps.DB.GetProjectDetail(projectID)
		deps.DB.RecordAuditLog(&projectID, "project.created", &uid, fmt.Sprintf("subdomain=%s source=folder files=%d", subdomain, res.FilesExtracted))

		if projectType == "dynamic" {
			removeTmp = false
			deps.Deployer.DeployDynamicAsync(project, depID, tmpDir, tmpDir, res.TotalBytes, &uid)
			WriteJSON(w, http.StatusAccepted, map[string]any{
				"status": "building", "project_id": projectID, "deployment_id": depID,
				"subdomain": subdomain, "project_type": "dynamic",
				"message": "Dynamic folder upload queued for container build",
			})
			return
		}

		deployRes, err := deps.Deployer.ProcessStaticWorkspace(project, depID, tmpDir, res.TotalBytes, &uid, "folder")
		if err != nil {
			_ = deps.DB.DeleteProjectForce(projectID)
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if deployRes.Status == "rejected" {
			_ = deps.DB.DeleteProjectForce(projectID)
			WriteJSON(w, http.StatusBadRequest, map[string]any{
				"error": "Security policy violation", "block_reason": deployRes.Message,
				"score": deployRes.Score, "scan_score": deployRes.Score, "findings": deployRes.Findings,
			})
			return
		}
		code := http.StatusCreated
		if deployRes.Status == "pending" {
			code = http.StatusAccepted
		}
		WriteJSON(w, code, deployRes)
	}
}

// DeployInlineHandler accepts raw files (HTML/CSS/JS/Dockerfile etc.) directly from the browser editor.
func DeployInlineHandler(deps APIv1Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		var req struct {
			Subdomain   string `json:"subdomain"`
			ProjectType string `json:"project_type"`
			IsPublic    *bool  `json:"is_public"`
			Files       []struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			} `json:"files"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 10<<20)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
		subdomain := strings.ToLower(strings.TrimSpace(req.Subdomain))
		if !db.ValidSubdomain(subdomain) {
			WriteJSONError(w, http.StatusBadRequest, "invalid subdomain format")
			return
		}
		if err := checkSubdomainAndQuota(deps, uid, subdomain); err != nil {
			WriteJSONError(w, http.StatusConflict, err.Error())
			return
		}
		projectType := normalizeProjectType(req.ProjectType)
		isPublic := true
		if req.IsPublic != nil {
			isPublic = *req.IsPublic
		}

		var payloads []upload.FilePayload
		for _, f := range req.Files {
			payloads = append(payloads, upload.FilePayload{Path: f.Path, Content: []byte(f.Content)})
		}
		tmpDir, err := os.MkdirTemp(filepath.Join(deps.Cfg.DataDir, "quarantine"), "inline_")
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}
		removeTmp := true
		defer func() {
			if removeTmp {
				_ = os.RemoveAll(tmpDir)
			}
		}()

		mode := upload.ModeStatic
		if projectType == "dynamic" {
			mode = upload.ModeSource
		}
		res, err := upload.SafeWriteFiles(tmpDir, payloads, 20*1024*1024, 100, mode)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}

		projectID, err := deps.DB.CreateProject(db.CreateProjectParams{
			OwnerID: &uid, Subdomain: subdomain, ProjectType: projectType,
			SourceType: "inline", IsPublic: isPublic, SPAFallback: true, Status: "pending", ScanScore: 100,
		})
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to create project")
			return
		}
		depID, _ := deps.DB.CreateDeployment(db.Deployment{
			ProjectID: projectID, Source: "inline", Status: "queued", TriggeredBy: &uid,
		})
		project, _ := deps.DB.GetProjectDetail(projectID)
		deps.DB.RecordAuditLog(&projectID, "project.created", &uid, fmt.Sprintf("subdomain=%s source=inline", subdomain))

		if projectType == "dynamic" {
			removeTmp = false
			deps.Deployer.DeployDynamicAsync(project, depID, tmpDir, tmpDir, res.TotalBytes, &uid)
			WriteJSON(w, http.StatusAccepted, map[string]any{
				"status": "building", "project_id": projectID, "deployment_id": depID,
				"subdomain": subdomain, "project_type": "dynamic",
			})
			return
		}

		deployRes, err := deps.Deployer.ProcessStaticWorkspace(project, depID, tmpDir, res.TotalBytes, &uid, "inline")
		if err != nil {
			_ = deps.DB.DeleteProjectForce(projectID)
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if deployRes.Status == "rejected" {
			_ = deps.DB.DeleteProjectForce(projectID)
			WriteJSON(w, http.StatusBadRequest, map[string]any{
				"error": "Security policy violation", "block_reason": deployRes.Message,
				"score": deployRes.Score, "scan_score": deployRes.Score, "findings": deployRes.Findings,
			})
			return
		}
		code := http.StatusCreated
		if deployRes.Status == "pending" {
			code = http.StatusAccepted
		}
		WriteJSON(w, code, deployRes)
	}
}

// DeployGitHandler clones and deploys from a public HTTPS Git URL OR connected GitHub repository.
func DeployGitHandler(deps APIv1Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		var req struct {
			Subdomain      string `json:"subdomain"`
			ProjectType    string `json:"project_type"`
			RepoURL        string `json:"repo_url"`
			RepoFullName   string `json:"repo_full_name"`
			Branch         string `json:"branch"`
			RootDir        string `json:"root_dir"`
			BuildCommand   string `json:"build_command"`
			InstallCommand string `json:"install_command"`
			StartCommand   string `json:"start_command"`
			OutputDir      string `json:"output_dir"`
			ContainerPort  int    `json:"container_port"`
			AutoDeploy     bool              `json:"auto_deploy"`
			IsPublic       *bool             `json:"is_public"`
			SPAFallback    *bool             `json:"spa_fallback"`
			EnvVars        map[string]string `json:"env_vars"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
		subdomain := strings.ToLower(strings.TrimSpace(req.Subdomain))
		if !db.ValidSubdomain(subdomain) {
			WriteJSONError(w, http.StatusBadRequest, "invalid subdomain format")
			return
		}
		if err := checkSubdomainAndQuota(deps, uid, subdomain); err != nil {
			WriteJSONError(w, http.StatusConflict, err.Error())
			return
		}

		repoURL := strings.TrimSpace(req.RepoURL)
		sourceType := "git"
		if req.RepoFullName != "" {
			sourceType = "github"
			if repoURL == "" {
				repoURL = fmt.Sprintf("https://github.com/%s.git", strings.Trim(req.RepoFullName, "/"))
			}
		}
		if _, err := gitclone.ValidateGitURL(repoURL); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		branch := strings.TrimSpace(req.Branch)
		if branch == "" {
			branch = "main"
		}
		if err := gitclone.ValidateBranch(branch); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}

		isPublic := true
		if req.IsPublic != nil {
			isPublic = *req.IsPublic
		}
		spaFallback := true
		if req.SPAFallback != nil {
			spaFallback = *req.SPAFallback
		}
		projectType := normalizeProjectType(req.ProjectType)

		projectID, err := deps.DB.CreateProject(db.CreateProjectParams{
			OwnerID:        &uid,
			Subdomain:      subdomain,
			ProjectType:    projectType,
			SourceType:     sourceType,
			IsPublic:       isPublic,
			RepoFullName:   strings.TrimSpace(req.RepoFullName),
			RepoURL:        repoURL,
			RepoBranch:     branch,
			RootDir:        strings.TrimSpace(req.RootDir),
			BuildCommand:   strings.TrimSpace(req.BuildCommand),
			InstallCommand: strings.TrimSpace(req.InstallCommand),
			StartCommand:   strings.TrimSpace(req.StartCommand),
			OutputDir:      strings.TrimSpace(req.OutputDir),
			ContainerPort:  req.ContainerPort,
			AutoDeploy:     req.AutoDeploy,
			SPAFallback:    spaFallback,
			Status:         "pending",
			ScanScore:      100,
		})
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to create project")
			return
		}

		// Encrypt & store any env vars supplied during pre-deploy inspection
		savedEnvCount := 0
		for rawK, rawV := range req.EnvVars {
			k := strings.TrimSpace(rawK)
			if rawV == "" || !db.ValidEnvKey(k) {
				continue
			}
			if savedEnvCount >= deps.Cfg.MaxEnvVarsPerProj {
				break
			}
			if enc, err := deps.Box.Encrypt(rawV); err == nil {
				if err := deps.DB.UpsertEnvVar(projectID, k, enc, true); err == nil {
					savedEnvCount++
				}
			}
		}
		if savedEnvCount > 0 {
			deps.DB.RecordAuditLog(&projectID, "env.bulk_updated", &uid, fmt.Sprintf("pre_deploy_count=%d", savedEnvCount))
		}

		// Always generate a per-project webhook secret for GitHub repos
		var ghToken string
		webhookCreated := false
		if sourceType == "github" {
			if rawSecret, err := gecrypto.RandomHex(24); err == nil {
				if encSecret, err := deps.Box.Encrypt(rawSecret); err == nil {
					var webhookID int64
					if encTok, err := deps.DB.GetGitHubTokenEnc(uid); err == nil && encTok != "" {
						ghToken, _ = deps.Box.Decrypt(encTok)
					}
					if req.AutoDeploy && ghToken != "" && deps.GitHub != nil {
						whURL := fmt.Sprintf("%s/webhooks/github/%d", deps.Cfg.PublicURL, projectID)
						ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
						if wid, err := deps.GitHub.CreateWebhook(ctx, ghToken, req.RepoFullName, whURL, rawSecret); err == nil {
							webhookID = wid
							webhookCreated = true
						}
						cancel()
					}
					_ = deps.DB.SetProjectWebhook(projectID, encSecret, webhookID)
				}
			}
		}

		depID, _ := deps.DB.CreateDeployment(db.Deployment{
			ProjectID:   projectID,
			Source:      sourceType,
			Status:      "queued",
			Branch:      branch,
			TriggeredBy: &uid,
		})
		project, _ := deps.DB.GetProjectDetail(projectID)
		deps.DB.RecordAuditLog(&projectID, "project.created", &uid, fmt.Sprintf("subdomain=%s source=%s repo=%s", subdomain, sourceType, repoURL))

		deps.Deployer.DeployFromGitAsync(project, depID, &uid, ghToken, "", branch)

		WriteJSON(w, http.StatusAccepted, map[string]any{
			"status":          "building",
			"project_id":      projectID,
			"deployment_id":   depID,
			"subdomain":       subdomain,
			"project_type":    projectType,
			"webhook_created": webhookCreated,
			"message":         "Repository clone & deployment queued",
		})
	}
}

// InspectRepoHandler performs a fast, SSRF-safe shallow clone to auto-detect
// framework, recommended runtime, container port, and referenced env vars before deploying.
func InspectRepoHandler(deps APIv1Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		var req struct {
			RepoURL      string `json:"repo_url"`
			RepoFullName string `json:"repo_full_name"`
			Branch       string `json:"branch"`
			RootDir      string `json:"root_dir"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
		repoURL := strings.TrimSpace(req.RepoURL)
		if req.RepoFullName != "" && repoURL == "" {
			repoURL = fmt.Sprintf("https://github.com/%s.git", strings.Trim(req.RepoFullName, "/"))
		}
		if _, err := gitclone.ValidateGitURL(repoURL); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		branch := strings.TrimSpace(req.Branch)
		if branch == "" {
			branch = "main"
		}
		if err := gitclone.ValidateBranch(branch); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}

		var ghToken string
		if req.RepoFullName != "" {
			if encTok, err := deps.DB.GetGitHubTokenEnc(uid); err == nil && encTok != "" {
				ghToken, _ = deps.Box.Decrypt(encTok)
			}
		}

		tmpDir, err := os.MkdirTemp(filepath.Join(deps.Cfg.DataDir, "quarantine"), "inspect_")
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed creating temp workspace")
			return
		}
		defer os.RemoveAll(tmpDir)

		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		if _, err := gitclone.Clone(ctx, gitclone.Options{
			RepoURL:   repoURL,
			Branch:    branch,
			DestDir:   tmpDir,
			AuthToken: ghToken,
			MaxBytes:  deps.Cfg.MaxExtractedBytes,
			Timeout:   25 * time.Second,
		}); err != nil {
			WriteJSONError(w, http.StatusBadGateway, "could not inspect repository: "+err.Error())
			return
		}

		workDir := tmpDir
		if rootDir := strings.TrimSpace(req.RootDir); rootDir != "" {
			clean := filepath.Clean(filepath.FromSlash(rootDir))
			if !strings.HasPrefix(clean, "..") && !filepath.IsAbs(clean) {
				if info, err := os.Stat(filepath.Join(tmpDir, clean)); err == nil && info.IsDir() {
					workDir = filepath.Join(tmpDir, clean)
				}
			}
		}

		detected := runtime.DetectProject(workDir)
		envVars := runtime.DetectEnvVars(workDir)
		if envVars == nil {
			envVars = []runtime.DetectedEnvVar{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"framework":        detected.Framework,
			"recommended_type": detected.Type,
			"build_command":    detected.BuildCommand,
			"start_command":    detected.StartCommand,
			"output_dir":       detected.OutputDir,
			"container_port":   detected.ContainerPort,
			"has_dockerfile":   detected.HasDockerfile,
			"env_vars":         envVars,
		})
	}
}

// --- Projects Router: /api/v1/projects and /api/v1/projects/{id}/... ---

func ProjectsListHandler(deps APIv1Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		projects, err := deps.DB.ListProjectDetailsByOwner(uid)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to load projects")
			return
		}
		WriteJSON(w, http.StatusOK, projects)
	}
}

func ProjectRouterHandler(deps APIv1Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		rest := strings.TrimPrefix(r.URL.Path, "/api/v1/projects/")
		parts := strings.Split(strings.Trim(rest, "/"), "/")
		if len(parts) == 0 || parts[0] == "" {
			WriteJSONError(w, http.StatusBadRequest, "project id required")
			return
		}
		projectID, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || projectID <= 0 {
			WriteJSONError(w, http.StatusBadRequest, "invalid project id")
			return
		}

		allowed, err := deps.DB.IsProjectOwnerOrAdmin(projectID, uid)
		if err != nil || !allowed {
			WriteJSONError(w, http.StatusForbidden, "forbidden: you do not have access to this project")
			return
		}

		project, err := deps.DB.GetProjectDetail(projectID)
		if err != nil || project == nil {
			WriteJSONError(w, http.StatusNotFound, "project not found")
			return
		}

		// Enforce API token scope separation: read-only tokens cannot mutate state,
		// trigger deploys, open interactive PTYs, or manage secrets/DBs.
		authMethod, _ := r.Context().Value(authMethodContextKey).(string)
		scopes, _ := r.Context().Value(scopesContextKey).(string)
		if authMethod == "token" && !hasScope(scopes, "deploy") {
			if isMutatingMethod(r.Method) {
				WriteJSONError(w, http.StatusForbidden, "API token missing required scope: deploy")
				return
			}
			if len(parts) >= 2 && (parts[1] == "workspace" || parts[1] == "captures") {
				WriteJSONError(w, http.StatusForbidden, "API token missing required scope: deploy")
				return
			}
		}

		if len(parts) == 1 {
			switch r.Method {
			case http.MethodGet:
				WriteJSON(w, http.StatusOK, project)
			case http.MethodPatch:
				handleProjectUpdate(deps, w, r, uid, project)
			case http.MethodDelete:
				handleProjectDelete(deps, w, uid, project)
			default:
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			}
			return
		}

		sub := parts[1]
		switch sub {
		case "deployments":
			if len(parts) == 2 && r.Method == http.MethodGet {
				depsList, err := deps.DB.ListDeployments(projectID, 30)
				if err != nil {
					WriteJSONError(w, http.StatusInternalServerError, "failed to load deployments")
					return
				}
				WriteJSON(w, http.StatusOK, depsList)
				return
			}
			WriteJSONError(w, http.StatusNotFound, "not found")

		case "redeploy":
			if r.Method != http.MethodPost {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if project.RepoURL == "" {
				WriteJSONError(w, http.StatusBadRequest, "only Git/GitHub-connected projects can be redeployed automatically")
				return
			}
			var redeployReq struct {
				NoCache bool `json:"no_cache"`
			}
			_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&redeployReq)
			commitMsg := "Manual redeploy"
			if redeployReq.NoCache {
				commitMsg = "Manual redeploy (no-cache)"
			}
			depID, err := deps.DB.CreateDeployment(db.Deployment{
				ProjectID: projectID, Source: project.SourceType, Status: "queued",
				Branch: project.RepoBranch, CommitMsg: commitMsg, TriggeredBy: &uid,
			})
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed to create deployment")
				return
			}
			var token string
			if enc, err := deps.DB.GetGitHubTokenEnc(uid); err == nil && enc != "" {
				token, _ = deps.Box.Decrypt(enc)
			}
			deps.DB.RecordAuditLog(&projectID, "project.redeploy", &uid, fmt.Sprintf("deploy=%d no_cache=%v", depID, redeployReq.NoCache))
			deps.Deployer.DeployFromGitAsync(project, depID, &uid, token, "", project.RepoBranch)
			WriteJSON(w, http.StatusAccepted, map[string]any{"status": "building", "deployment_id": depID, "no_cache": redeployReq.NoCache})

		case "rollback":
			if r.Method != http.MethodPost {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var req struct {
				DeploymentID    int64 `json:"deployment_id"`
				RestoreBackupID int64 `json:"restore_backup_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DeploymentID <= 0 {
				WriteJSONError(w, http.StatusBadRequest, "valid deployment_id required")
				return
			}
			if err := deps.Deployer.Rollback(project, req.DeploymentID, &uid); err != nil {
				WriteJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			if deps.EdgeAssets != nil {
				deps.EdgeAssets.InvalidateProject(fmt.Sprintf("%d:", project.ID))
			}
			dbRestored := false
			if req.RestoreBackupID > 0 {
				if bk, err := deps.DB.GetProjectBackup(project.ID, req.RestoreBackupID); err == nil && bk != nil {
					if pg, _ := deps.DB.GetProjectService(project.ID, "postgres"); pg != nil {
						backupDir := filepath.Join(deps.Cfg.DataDir, "stacks", strconv.FormatInt(project.ID, 10), "backups")
						sqlPath := filepath.Join(backupDir, filepath.Base(bk.FilePath))
						rctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
						defer cancel()
						if err := deps.Runtime.RestorePostgres(rctx, pg.ContainerID, pg.DBName, sqlPath); err == nil {
							dbRestored = true
							deps.DB.RecordAuditLog(&project.ID, "backup.restored", &uid, bk.FilePath)
						}
					}
				}
			}
			WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "active_deployment_id": req.DeploymentID, "db_restored": dbRestored})

		case "notifications":
			handleProjectNotifications(deps, w, r, uid, project)

		case "metrics":
			if r.Method != http.MethodGet {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if deps.EdgeMetrics == nil {
				WriteJSON(w, http.StatusOK, edgeproxy.ProjectMetrics{TopPaths: []edgeproxy.PathMetric{}})
				return
			}
			WriteJSON(w, http.StatusOK, deps.EdgeMetrics.Snapshot(project.ID))

		case "export":
			handleProjectExport(deps, w, r, project)

		case "captures":
			sub := ""
			if len(parts) > 2 {
				sub = strings.Join(parts[2:], "/")
			}
			handleProjectCaptures(deps, w, r, uid, project, sub)

		case "canary-health":
			if r.Method != http.MethodGet {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if deps.EdgeCanary == nil {
				WriteJSON(w, http.StatusOK, edgeproxy.CanaryHealth{ProjectID: project.ID, MinSampleSize: 50, MaxErrorBudgetPct: 5.0})
				return
			}
			WriteJSON(w, http.StatusOK, deps.EdgeCanary.Snapshot(project.ID))

		case "egress-audit":
			if r.Method != http.MethodGet {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			sysCfg, _ := deps.DB.GetSystemsConfig(project.ID)
			mode := "open"
			var allow []string
			if sysCfg != nil {
				mode = sysCfg.EgressMode
				allow = splitAllowlist(sysCfg.EgressAllowlist)
			}
			if deps.DNSPin == nil {
				WriteJSON(w, http.StatusOK, runtime.DNSPinReport{Mode: mode, Allowlist: allow, PinnedEntries: []runtime.PinnedEntry{}, RecentEvents: []runtime.EgressAuditEvent{}})
				return
			}
			WriteJSON(w, http.StatusOK, deps.DNSPin.Report(project.ID, mode, allow))

		case "egress-check":
			if r.Method != http.MethodPost {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var req struct {
				Domain string `json:"domain"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
				WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
				return
			}
			sysCfg, _ := deps.DB.GetSystemsConfig(project.ID)
			mode := "open"
			var allow []string
			if sysCfg != nil {
				mode = sysCfg.EgressMode
				allow = splitAllowlist(sysCfg.EgressAllowlist)
			}
			if deps.DNSPin == nil {
				WriteJSONError(w, http.StatusServiceUnavailable, "dns pinning guard unavailable")
				return
			}
			ev := deps.DNSPin.CheckAndPin(r.Context(), project.ID, mode, allow, req.Domain)
			WriteJSON(w, http.StatusOK, ev)

		case "errors":
			if r.Method == http.MethodDelete {
				if deps.EdgeErrors != nil {
					deps.EdgeErrors.Clear(project.ID)
				}
				WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
				return
			}
			if r.Method != http.MethodGet {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if deps.EdgeErrors == nil {
				WriteJSON(w, http.StatusOK, []any{})
				return
			}
			WriteJSON(w, http.StatusOK, deps.EdgeErrors.List(project.ID))

		case "crons":
			handleProjectCrons(deps, w, r, uid, project, parts[2:])

		case "restore-backup":
			if r.Method != http.MethodPost {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var req struct {
				BackupID int64 `json:"backup_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.BackupID <= 0 {
				WriteJSONError(w, http.StatusBadRequest, "valid backup_id required")
				return
			}
			bk, err := deps.DB.GetProjectBackup(project.ID, req.BackupID)
			if err != nil || bk == nil {
				WriteJSONError(w, http.StatusNotFound, "backup not found")
				return
			}
			pg, err := deps.DB.GetProjectService(project.ID, "postgres")
			if err != nil || pg == nil {
				WriteJSONError(w, http.StatusBadRequest, "no postgres service attached")
				return
			}
			backupDir := filepath.Join(deps.Cfg.DataDir, "stacks", strconv.FormatInt(project.ID, 10), "backups")
			sqlPath := filepath.Join(backupDir, filepath.Base(bk.FilePath))
			rctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
			defer cancel()
			if err := deps.Runtime.RestorePostgres(rctx, pg.ContainerID, pg.DBName, sqlPath); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, err.Error())
				return
			}
			deps.DB.RecordAuditLog(&project.ID, "backup.restored", &uid, bk.FilePath)
			WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "file_path": bk.FilePath})

		case "probe":
			if r.Method != http.MethodGet && r.Method != http.MethodPost {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			if r.Method == http.MethodPost || r.URL.Query().Get("live") == "1" {
				if project.ProjectType != "dynamic" || project.RuntimePort <= 0 {
					WriteJSONError(w, http.StatusBadRequest, "live probe requires a running dynamic container")
					return
				}
				pctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
				defer cancel()
				rep := runtime.RunSyntheticProbe(pctx, project.RuntimePort)
				if raw, err := json.Marshal(rep); err == nil {
					_ = deps.DB.SaveProjectProbe(project.ID, string(raw))
				}
				WriteJSON(w, http.StatusOK, rep)
				return
			}
			raw, _ := deps.DB.GetProjectProbe(project.ID)
			if raw == "" {
				WriteJSON(w, http.StatusOK, map[string]any{"checked_at": nil, "ok": false, "summary": "No probe run yet", "routes": []any{}})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(raw))

		case "env":
			handleProjectEnv(deps, w, r, uid, project, parts[2:])

		case "domains":
			handleProjectDomains(deps, w, r, uid, project, parts[2:])

		case "runtime":
			handleProjectRuntime(deps, w, r, uid, project, parts[2:])

		case "webhook":
			handleProjectWebhookRotate(deps, w, r, uid, project)

		case "systems":
			SystemsHandler(V4Deps{API: deps, Breaker: deps.Breaker, Tunnels: deps.Tunnels}, w, r, uid, project)

		case "breaker":
			if len(parts) > 2 && parts[2] == "reset" {
				BreakerResetHandler(V4Deps{API: deps, Breaker: deps.Breaker, Tunnels: deps.Tunnels}, w, r, uid, project)
				return
			}
			WriteJSONError(w, http.StatusNotFound, "unknown breaker action")

		case "canary":
			CanaryHandler(V4Deps{API: deps, Breaker: deps.Breaker, Tunnels: deps.Tunnels}, w, r, uid, project)

		case "previews":
			PreviewsHandler(V4Deps{API: deps, Breaker: deps.Breaker, Tunnels: deps.Tunnels}, w, r, project)

		case "services":
			ServicesHandler(V4Deps{API: deps, Breaker: deps.Breaker, Tunnels: deps.Tunnels}, w, r, uid, project, parts[2:])

		case "db-branches":
			branchParam := ""
			if len(parts) > 2 {
				branchParam = parts[2]
			}
			handleProjectDBBranches(deps, w, r, uid, project, branchParam)

		case "snapshot":
			sub := ""
			if len(parts) > 2 {
				sub = strings.Join(parts[2:], "/")
			}
			handleProjectSnapshot(deps, w, r, uid, project, sub)

		case "workspace":
			sub := ""
			if len(parts) > 2 {
				sub = strings.Join(parts[2:], "/")
			}
			handleProjectWorkspace(deps, w, r, uid, project, sub)

		case "auto-beacon":
			handleProjectAutoBeacon(deps, w, r, uid, project)

		case "config":
			handleProjectConfig(deps, w, r, uid, project)

		case "cd-settings":
			ProjectCDSettingsHandler(deps, uid, project)(w, r)

		case "bug-share":
			CreateBugShareHandler(deps, uid, project)(w, r)

		case "promote":
			if r.Method != http.MethodPost {
				WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
				return
			}
			var req struct {
				DeploymentID int64 `json:"deployment_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DeploymentID <= 0 {
				WriteJSONError(w, http.StatusBadRequest, "valid deployment_id required")
				return
			}
			if err := deps.Deployer.Rollback(project, req.DeploymentID, &uid); err != nil {
				WriteJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			deps.DB.RecordAuditLog(&projectID, "project.promoted_digest", &uid, fmt.Sprintf("deploy=%d", req.DeploymentID))
			WriteJSON(w, http.StatusOK, map[string]any{"promoted": true, "deployment_id": req.DeploymentID})

		default:
			WriteJSONError(w, http.StatusNotFound, "unknown project endpoint")
		}
	}
}

func handleProjectUpdate(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail) {
	var req struct {
		IsPublic       *bool   `json:"is_public"`
		RepoBranch     *string `json:"repo_branch"`
		RootDir        *string `json:"root_dir"`
		BuildCommand   *string `json:"build_command"`
		InstallCommand *string `json:"install_command"`
		StartCommand   *string `json:"start_command"`
		OutputDir      *string `json:"output_dir"`
		ContainerPort  *int    `json:"container_port"`
		AutoDeploy     *bool   `json:"auto_deploy"`
		SPAFallback    *bool   `json:"spa_fallback"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.RepoBranch != nil {
		if err := gitclone.ValidateBranch(*req.RepoBranch); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	err := deps.DB.UpdateProjectSettings(p.ID, db.ProjectSettingsUpdate{
		IsPublic: req.IsPublic, RepoBranch: req.RepoBranch, RootDir: req.RootDir,
		BuildCommand: req.BuildCommand, InstallCommand: req.InstallCommand,
		StartCommand: req.StartCommand, OutputDir: req.OutputDir,
		ContainerPort: req.ContainerPort, AutoDeploy: req.AutoDeploy, SPAFallback: req.SPAFallback,
	})
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "failed updating settings")
		return
	}
	deps.Deployer.InvalidateProject(p.ID, p.Subdomain)
	deps.DB.RecordAuditLog(&p.ID, "project.settings_updated", &uid, "")
	updated, _ := deps.DB.GetProjectDetail(p.ID)
	WriteJSON(w, http.StatusOK, updated)
}

func handleProjectDelete(deps APIv1Deps, w http.ResponseWriter, uid int64, p *db.ProjectDetail) {
	deps.Deployer.InvalidateProject(p.ID, p.Subdomain)
	if p.RuntimeContainerID != "" && deps.Runtime != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = deps.Runtime.StopAndRemove(ctx, p.RuntimeContainerID)
		cancel()
	}
	if err := deps.DB.DeleteProjectForce(p.ID); err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "failed deleting project")
		return
	}
	idStr := strconv.FormatInt(p.ID, 10)
	_ = os.RemoveAll(filepath.Join(deps.Cfg.DataDir, "approved", idStr))
	_ = os.RemoveAll(filepath.Join(deps.Cfg.DataDir, "quarantine", idStr))
	deps.DB.RecordAuditLog(nil, "project.deleted", &uid, fmt.Sprintf("subdomain=%s", p.Subdomain))
	WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func handleProjectNotifications(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail) {
	switch r.Method {
	case http.MethodGet:
		enc, _ := deps.DB.GetProjectNotifyWebhook(p.ID)
		WriteJSON(w, http.StatusOK, map[string]any{"configured": enc != ""})

	case http.MethodPut:
		var req struct {
			WebhookURL string `json:"webhook_url"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		raw := strings.TrimSpace(req.WebhookURL)
		if raw == "" {
			_ = deps.DB.SetProjectNotifyWebhook(p.ID, "")
			deps.DB.RecordAuditLog(&p.ID, "notifications.cleared", &uid, "")
			WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "configured": false})
			return
		}
		if err := deploy.ValidateNotifyWebhookURL(raw); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		enc, err := deps.Box.Encrypt(raw)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "encryption failed")
			return
		}
		if err := deps.DB.SetProjectNotifyWebhook(p.ID, enc); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed saving notification webhook")
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "notifications.configured", &uid, "encrypted")
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "configured": true})

	case http.MethodPost:
		enc, _ := deps.DB.GetProjectNotifyWebhook(p.ID)
		if enc == "" {
			WriteJSONError(w, http.StatusBadRequest, "no notification webhook configured")
			return
		}
		rawURL, err := deps.Box.Decrypt(enc)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed decrypting webhook URL")
			return
		}
		tctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if err := deploy.SendNotifyWebhook(tctx, rawURL, "test.alert", p.Subdomain, fmt.Sprintf("https://%s.%s", p.Subdomain, deps.Cfg.BaseDomain), "Test notification from GeoHost v6."); err != nil {
			WriteJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Test alert delivered"})

	case http.MethodDelete:
		_ = deps.DB.SetProjectNotifyWebhook(p.ID, "")
		deps.DB.RecordAuditLog(&p.ID, "notifications.cleared", &uid, "")
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "configured": false})

	default:
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func handleProjectCrons(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, tail []string) {
	if len(tail) > 0 && tail[0] != "" {
		cronID, err := strconv.ParseInt(tail[0], 10, 64)
		if err != nil || cronID <= 0 {
			WriteJSONError(w, http.StatusBadRequest, "invalid cron id")
			return
		}
		if r.Method == http.MethodDelete {
			_ = deps.DB.DeleteProjectCron(p.ID, cronID)
			deps.DB.RecordAuditLog(&p.ID, "cron.deleted", &uid, fmt.Sprintf("cron=%d", cronID))
			WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		if r.Method == http.MethodPost {
			job, err := deps.DB.GetProjectCron(p.ID, cronID)
			if err != nil || job == nil {
				WriteJSONError(w, http.StatusNotFound, "cron job not found")
				return
			}
			rctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			defer cancel()
			status, lat := deps.Deployer.RunCronNow(rctx, *job)
			WriteJSON(w, http.StatusOK, map[string]any{"ok": status >= 200 && status < 400, "status": status, "latency_ms": lat})
			return
		}
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	switch r.Method {
	case http.MethodGet:
		list, err := deps.DB.ListProjectCrons(p.ID)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed listing cron jobs")
			return
		}
		WriteJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var req struct {
			Name     string `json:"name"`
			Schedule string `json:"schedule"`
			Path     string `json:"path"`
			Method   string `json:"method"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Path) == "" {
			WriteJSONError(w, http.StatusBadRequest, "name and path are required")
			return
		}
		if !strings.HasPrefix(strings.TrimSpace(req.Path), "/") {
			WriteJSONError(w, http.StatusBadRequest, "path must start with /")
			return
		}
		if err := runtime.ValidateCronExpr(req.Schedule); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		job, err := deps.DB.CreateProjectCron(db.ProjectCron{
			ProjectID: p.ID,
			Name:      req.Name,
			Schedule:  req.Schedule,
			Path:      req.Path,
			Method:    req.Method,
		})
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed creating cron job")
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "cron.created", &uid, fmt.Sprintf("%s %s (%s)", job.Method, job.Path, job.Schedule))
		WriteJSON(w, http.StatusCreated, job)
	default:
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func handleProjectEnv(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, tail []string) {
	// POST /api/v1/projects/{id}/env/rotate -> atomic emergency secret rotation + immediate rollout
	if len(tail) > 0 && tail[0] == "rotate" && r.Method == http.MethodPost {
		var req struct {
			Values   map[string]string `json:"values"`
			Redeploy *bool             `json:"redeploy"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 512<<10)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		encrypted := make(map[string]string, len(req.Values))
		keys := make([]string, 0, len(req.Values))
		for rawK, rawV := range req.Values {
			k := strings.TrimSpace(rawK)
			if rawV == "" {
				continue
			}
			if !db.ValidEnvKey(k) {
				WriteJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid env key %q", k))
				return
			}
			enc, err := deps.Box.Encrypt(rawV)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "encryption failed")
				return
			}
			encrypted[k] = enc
			keys = append(keys, k)
		}
		if len(encrypted) == 0 {
			WriteJSONError(w, http.StatusBadRequest, "provide at least one new secret value to rotate")
			return
		}
		for k, enc := range encrypted {
			if err := deps.DB.UpsertEnvVar(p.ID, k, enc, true); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed saving rotated secret")
				return
			}
		}
		if deps.EdgeAssets != nil {
			deps.EdgeAssets.InvalidateProject(fmt.Sprintf("%d:", p.ID))
		}
		deps.DB.RecordAuditLog(&p.ID, "env.rotated", &uid, "keys="+strings.Join(keys, ","))

		doRedeploy := true
		if req.Redeploy != nil {
			doRedeploy = *req.Redeploy
		}
		var newDeployID int64
		if doRedeploy && p.RepoURL != "" {
			depID, _ := deps.DB.CreateDeployment(db.Deployment{
				ProjectID: p.ID, Source: p.SourceType, Status: "queued",
				Branch: p.RepoBranch, CommitMsg: fmt.Sprintf("Secret rotation (%d keys)", len(keys)),
				TriggeredBy: &uid,
			})
			newDeployID = depID
			var token string
			if encTok, err := deps.DB.GetGitHubTokenEnc(uid); err == nil && encTok != "" {
				token, _ = deps.Box.Decrypt(encTok)
			}
			deps.Deployer.DeployFromGitAsync(p, depID, &uid, token, "", p.RepoBranch)
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"rotated_count": len(keys),
			"rotated_keys":  keys,
			"deployment_id": newDeployID,
		})
		return
	}

	// GET /api/v1/projects/{id}/env/detected -> detected & missing env vars
	if len(tail) > 0 && tail[0] == "detected" && r.Method == http.MethodGet {
		raw, _ := deps.DB.GetDetectedEnvVars(p.ID)
		var detected []runtime.DetectedEnvVar
		_ = json.Unmarshal([]byte(raw), &detected)
		if detected == nil {
			detected = []runtime.DetectedEnvVar{}
		}
		meta, _ := deps.DB.ListEnvVarMeta(p.ID)
		configured := make(map[string]bool, len(meta))
		cfgList := make([]string, 0, len(meta))
		for _, v := range meta {
			configured[v.Key] = true
			cfgList = append(cfgList, v.Key)
		}
		missing := make([]runtime.DetectedEnvVar, 0)
		missingReq := make([]runtime.DetectedEnvVar, 0)
		missingOpt := make([]runtime.DetectedEnvVar, 0)
		for _, dv := range detected {
			if !runtime.IsEnvVarSatisfied(dv, configured) {
				missing = append(missing, dv)
				if dv.Optional {
					missingOpt = append(missingOpt, dv)
				} else {
					missingReq = append(missingReq, dv)
				}
			}
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"detected":         detected,
			"configured":       cfgList,
			"missing":          missing,
			"missing_required": missingReq,
			"missing_optional": missingOpt,
		})
		return
	}

	switch r.Method {
	case http.MethodGet:
		vars, err := deps.DB.ListEnvVarMeta(p.ID)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed listing env vars")
			return
		}
		WriteJSON(w, http.StatusOK, vars)

	case http.MethodPost, http.MethodPut:
		var req struct {
			Key      string            `json:"key"`
			Value    string            `json:"value"`
			IsSecret *bool             `json:"is_secret"`
			Scope    string            `json:"scope"`
			Bulk     string            `json:"bulk"`
			Values   map[string]string `json:"values"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 512<<10)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		isSecret := true
		if req.IsSecret != nil {
			isSecret = *req.IsSecret
		}

		// Structured batch save (from missing env var prompt UI)
		if len(req.Values) > 0 {
			added := 0
			for rawK, rawV := range req.Values {
				k := strings.TrimSpace(rawK)
				if rawV == "" || !db.ValidEnvKey(k) {
					continue
				}
				enc, err := deps.Box.Encrypt(rawV)
				if err != nil {
					continue
				}
				if err := deps.DB.UpsertEnvVar(p.ID, k, enc, isSecret); err == nil {
					added++
				}
			}
			deps.DB.RecordAuditLog(&p.ID, "env.bulk_updated", &uid, fmt.Sprintf("count=%d", added))
			WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "imported": added})
			return
		}

		// Bulk .env paste support (respects optional scope)
		if strings.TrimSpace(req.Bulk) != "" {
			bulkScope := db.NormalizeEnvScope(req.Scope)
			lines := strings.Split(req.Bulk, "\n")
			added := 0
			for _, line := range lines {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") {
					continue
				}
				idx := strings.Index(line, "=")
				if idx <= 0 {
					continue
				}
				k := strings.TrimSpace(line[:idx])
				v := strings.Trim(strings.TrimSpace(line[idx+1:]), `"'`)
				if !db.ValidEnvKey(k) {
					continue
				}
				enc, err := deps.Box.Encrypt(v)
				if err != nil {
					continue
				}
				if err := deps.DB.UpsertEnvVarScoped(p.ID, k, enc, isSecret, bulkScope); err == nil {
					added++
				}
			}
			deps.DB.RecordAuditLog(&p.ID, "env.bulk_updated", &uid, fmt.Sprintf("count=%d scope=%s", added, bulkScope))
			WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "imported": added, "scope": bulkScope})
			return
		}

		key := strings.TrimSpace(req.Key)
		if !db.ValidEnvKey(key) {
			WriteJSONError(w, http.StatusBadRequest, "invalid env key (use A-Z, 0-9, _ starting with letter or _)")
			return
		}
		if !envKeyExists(deps.DB, p.ID, key) {
			if cnt, err := deps.DB.CountEnvVars(p.ID); err == nil && cnt >= deps.Cfg.MaxEnvVarsPerProj {
				WriteJSONError(w, http.StatusForbidden, "environment variable quota reached")
				return
			}
		}
		enc, err := deps.Box.Encrypt(req.Value)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "encryption failed")
			return
		}
		normScope := db.NormalizeEnvScope(req.Scope)
		if err := deps.DB.UpsertEnvVarScoped(p.ID, key, enc, isSecret, normScope); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed saving env var")
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "env.updated", &uid, "key="+key+" scope="+normScope)
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "key": key, "scope": normScope})

	case http.MethodPatch:
		var req struct {
			Key   string `json:"key"`
			Value string `json:"value"`
			Scope string `json:"scope"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		key := strings.TrimSpace(req.Key)
		if !db.ValidEnvKey(key) {
			WriteJSONError(w, http.StatusBadRequest, "invalid env key")
			return
		}
		normScope := db.NormalizeEnvScope(req.Scope)
		if req.Value != "" {
			enc, err := deps.Box.Encrypt(req.Value)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "encryption failed")
				return
			}
			if err := deps.DB.UpsertEnvVarScoped(p.ID, key, enc, true, normScope); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed updating env var")
				return
			}
		} else {
			if err := deps.DB.UpdateEnvVarScope(p.ID, key, normScope); err != nil {
				WriteJSONError(w, http.StatusNotFound, err.Error())
				return
			}
		}
		deps.DB.RecordAuditLog(&p.ID, "env.updated", &uid, "key="+key+" scope="+normScope)
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "key": key, "scope": normScope})

	case http.MethodDelete:
		key := r.URL.Query().Get("key")
		if len(tail) > 0 && tail[0] != "" {
			key = tail[0]
		}
		if !db.ValidEnvKey(key) {
			WriteJSONError(w, http.StatusBadRequest, "valid key required")
			return
		}
		if err := deps.DB.DeleteEnvVar(p.ID, key); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed deleting env var")
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "env.deleted", &uid, "key="+key)
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func handleProjectDomains(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, tail []string) {
	if len(tail) == 2 && tail[1] == "ssl" && r.Method == http.MethodPost {
		domainID, err := strconv.ParseInt(tail[0], 10, 64)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid domain id")
			return
		}
		ProvisionDomainSSLHandler(V4Deps{API: deps, Breaker: deps.Breaker, Tunnels: deps.Tunnels}, w, r, uid, p, domainID)
		return
	}
	if len(tail) == 2 && tail[1] == "verify" && r.Method == http.MethodPost {
		domainID, err := strconv.ParseInt(tail[0], 10, 64)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid domain id")
			return
		}
		cd, err := deps.DB.GetCustomDomain(domainID)
		if err != nil || cd == nil || cd.ProjectID != p.ID {
			WriteJSONError(w, http.StatusNotFound, "domain not found")
			return
		}
		expected := "geohost-verify=" + cd.VerificationToken
		txtRecords, err := net.LookupTXT("_geohost-verify." + cd.Domain)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, "DNS TXT lookup failed for _geohost-verify."+cd.Domain+": "+err.Error())
			return
		}
		matched := false
		for _, rec := range txtRecords {
			if strings.TrimSpace(rec) == expected {
				matched = true
				break
			}
		}
		if !matched {
			WriteJSONError(w, http.StatusBadRequest, "TXT record mismatch. Add _geohost-verify."+cd.Domain+" = "+expected)
			return
		}
		if err := deps.DB.MarkCustomDomainVerified(domainID); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed marking domain verified")
			return
		}
		deps.Deployer.InvalidateProject(p.ID, p.Subdomain)
		deps.DB.RecordAuditLog(&p.ID, "domain.verified", &uid, cd.Domain)
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "domain": cd.Domain, "status": "verified"})
		return
	}

	switch r.Method {
	case http.MethodGet:
		domains, err := deps.DB.ListCustomDomains(p.ID)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed loading domains")
			return
		}
		WriteJSON(w, http.StatusOK, domains)

	case http.MethodPost:
		var req struct {
			Domain string `json:"domain"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		d := strings.ToLower(strings.TrimSpace(req.Domain))
		if strings.HasSuffix(d, "."+deps.Cfg.BaseDomain) || d == deps.Cfg.BaseDomain {
			WriteJSONError(w, http.StatusBadRequest, "cannot claim platform domain as custom domain")
			return
		}
		if existing, _ := deps.DB.ListCustomDomains(p.ID); len(existing) >= deps.Cfg.MaxDomainsPerProj {
			WriteJSONError(w, http.StatusForbidden, "custom domain quota reached")
			return
		}
		cd, err := deps.DB.AddCustomDomain(p.ID, d)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "domain.added", &uid, cd.Domain)
		WriteJSON(w, http.StatusCreated, cd)

	case http.MethodDelete:
		if len(tail) == 0 {
			WriteJSONError(w, http.StatusBadRequest, "domain id required")
			return
		}
		domainID, err := strconv.ParseInt(tail[0], 10, 64)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid domain id")
			return
		}
		removed, err := deps.DB.DeleteCustomDomain(p.ID, domainID)
		if err != nil {
			WriteJSONError(w, http.StatusNotFound, "domain not found")
			return
		}
		if deps.Cache != nil {
			deps.Cache.Remove("domain:" + strings.ToLower(removed))
		}
		deps.DB.RecordAuditLog(&p.ID, "domain.deleted", &uid, removed)
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func handleProjectRuntime(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, tail []string) {
	if p.ProjectType != "dynamic" {
		WriteJSONError(w, http.StatusBadRequest, "runtime controls are only available for dynamic projects")
		return
	}
	if len(tail) == 0 {
		WriteJSONError(w, http.StatusBadRequest, "action required (logs, start, stop, restart)")
		return
	}
	action := tail[0]
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	switch action {
	case "logs":
		tailN, _ := strconv.Atoi(r.URL.Query().Get("tail"))
		logs, err := deps.Runtime.ContainerLogs(ctx, p.RuntimeContainerID, tailN)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]string{"logs": logs, "container_id": p.RuntimeContainerID, "status": p.RuntimeStatus})

	case "start":
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if err := deps.Runtime.StartContainer(ctx, p.RuntimeContainerID); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		_ = deps.DB.SetProjectRuntime(p.ID, p.RuntimeContainerID, p.RuntimePort, "running")
		deps.Deployer.InvalidateProject(p.ID, p.Subdomain)
		deps.DB.RecordAuditLog(&p.ID, "runtime.start", &uid, p.RuntimeContainerID)
		WriteJSON(w, http.StatusOK, map[string]string{"status": "running"})

	case "stop":
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if err := deps.Runtime.StopContainer(ctx, p.RuntimeContainerID); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		_ = deps.DB.SetProjectRuntime(p.ID, p.RuntimeContainerID, p.RuntimePort, "stopped")
		deps.Deployer.InvalidateProject(p.ID, p.Subdomain)
		deps.DB.RecordAuditLog(&p.ID, "runtime.stop", &uid, p.RuntimeContainerID)
		WriteJSON(w, http.StatusOK, map[string]string{"status": "stopped"})

	case "restart":
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if err := deps.Runtime.RestartContainer(ctx, p.RuntimeContainerID); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		_ = deps.DB.SetProjectRuntime(p.ID, p.RuntimeContainerID, p.RuntimePort, "running")
		deps.Deployer.InvalidateProject(p.ID, p.Subdomain)
		deps.DB.RecordAuditLog(&p.ID, "runtime.restart", &uid, p.RuntimeContainerID)
		WriteJSON(w, http.StatusOK, map[string]string{"status": "running"})

	default:
		WriteJSONError(w, http.StatusNotFound, "unknown runtime action")
	}
}

func handleProjectWebhookRotate(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail) {
	if r.Method != http.MethodPost {
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	raw, err := gecrypto.RandomHex(24)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "failed generating secret")
		return
	}
	enc, err := deps.Box.Encrypt(raw)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "encryption failed")
		return
	}
	if err := deps.DB.SetProjectWebhook(p.ID, enc, p.WebhookID); err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "failed saving webhook secret")
		return
	}
	deps.DB.RecordAuditLog(&p.ID, "webhook.secret_rotated", &uid, "")
	WriteJSON(w, http.StatusOK, map[string]string{
		"webhook_url":    fmt.Sprintf("%s/webhooks/github/%d", deps.Cfg.PublicURL, p.ID),
		"webhook_secret": raw,
	})
}

// --- Deployment Detail & SSE Log Stream ---

func DeploymentRouterHandler(deps APIv1Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		rest := strings.TrimPrefix(r.URL.Path, "/api/v1/deployments/")
		parts := strings.Split(strings.Trim(rest, "/"), "/")
		if len(parts) == 0 || parts[0] == "" {
			WriteJSONError(w, http.StatusBadRequest, "deployment id required")
			return
		}
		depID, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || depID <= 0 {
			WriteJSONError(w, http.StatusBadRequest, "invalid deployment id")
			return
		}
		dep, err := deps.DB.GetDeployment(depID)
		if err != nil || dep == nil {
			WriteJSONError(w, http.StatusNotFound, "deployment not found")
			return
		}
		allowed, err := deps.DB.IsProjectOwnerOrAdmin(dep.ProjectID, uid)
		if err != nil || !allowed {
			WriteJSONError(w, http.StatusForbidden, "forbidden")
			return
		}

		if len(parts) >= 2 && parts[1] == "debug" {
			handleDeploymentDebugShell(deps, w, r, uid, dep, parts[2:])
			return
		}
		if len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost {
			if dep.Status == "live" || dep.Status == "failed" || dep.Status == "canceled" {
				WriteJSONError(w, http.StatusConflict, "deployment is already terminal: "+dep.Status)
				return
			}
			killed := false
			if deps.Deployer != nil {
				killed = deps.Deployer.CancelDeployment(dep.ID)
			}
			_ = deps.DB.UpdateDeploymentStatus(dep.ID, "canceled", "", "Canceled by user", 0, "", 0, true)
			deps.DB.RecordAuditLog(&dep.ProjectID, "deploy.canceled", &uid, fmt.Sprintf("deploy=%d killed_ctx=%v", dep.ID, killed))
			WriteJSON(w, http.StatusOK, map[string]any{"canceled": true, "deployment_id": dep.ID, "killed_inflight": killed})
			return
		}
		if len(parts) == 2 && parts[1] == "diagnose" {
			rep := deploy.DiagnoseBuildFailure(dep.ID, dep.BuildLogs, dep.ErrorMessage)
			WriteJSON(w, http.StatusOK, rep)
			return
		}
		if len(parts) == 2 && parts[1] == "autoheal" && r.Method == http.MethodPost {
			var req struct {
				PatchID string `json:"patch_id"`
			}
			_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req)
			proj, _ := deps.DB.GetProjectDetail(dep.ProjectID)
			if proj == nil {
				WriteJSONError(w, http.StatusNotFound, "project not found")
				return
			}
			if strings.TrimSpace(proj.RepoURL) == "" {
				WriteJSONError(w, http.StatusBadRequest, "auto-heal redeploy is only supported for Git-connected projects; please upload a new build archive")
				return
			}
			if req.PatchID == "bind-all-interfaces" {
				for _, kv := range [][2]string{{"HOSTNAME", "0.0.0.0"}, {"HOST", "0.0.0.0"}} {
					if enc, eErr := deps.Box.Encrypt(kv[1]); eErr == nil {
						_ = deps.DB.UpsertEnvVar(proj.ID, kv[0], enc, false)
					}
				}
			}
			var token string
			if proj.OwnerID != nil {
				if enc, err := deps.DB.GetGitHubTokenEnc(*proj.OwnerID); err == nil && enc != "" {
					token, _ = deps.Box.Decrypt(enc)
				}
			}
			newDepID, err := deps.DB.CreateDeployment(db.Deployment{
				ProjectID: proj.ID,
				Source:    proj.SourceType,
				Status:    "queued",
				Branch:    proj.RepoBranch,
				CommitMsg: "Auto-heal retry (" + req.PatchID + ")",
			})
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed queueing auto-heal redeploy")
				return
			}
			deps.DB.RecordAuditLog(&proj.ID, "deploy.autoheal", &uid, "patch="+req.PatchID)
			if proj.RepoURL != "" {
				deps.Deployer.DeployFromGitAsync(proj, newDepID, &uid, token, "", proj.RepoBranch)
			}
			WriteJSON(w, http.StatusAccepted, map[string]any{"ok": true, "deployment_id": newDepID, "patch_id": req.PatchID})
			return
		}
		if len(parts) == 2 && parts[1] == "manifest" {
			manifest, _ := deps.DB.GetDeploymentManifest(dep.ID)
			if manifest == "" {
				WriteJSON(w, http.StatusOK, map[string]any{"deployment_id": dep.ID, "manifest": nil})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(manifest))
			return
		}
		if len(parts) == 2 && parts[1] == "logs" {
			// SSE streaming when client asks for text/event-stream or ?stream=1
			if r.URL.Query().Get("stream") == "1" || strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
				streamDeploymentLogsSSE(deps, w, r, dep)
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{
				"deployment_id": dep.ID,
				"status":        dep.Status,
				"logs":          dep.BuildLogs,
				"error_message": dep.ErrorMessage,
			})
			return
		}
		WriteJSON(w, http.StatusOK, dep)
	}
}

func streamDeploymentLogsSSE(deps APIv1Deps, w http.ResponseWriter, r *http.Request, dep *db.Deployment) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		WriteJSONError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// Send existing stored logs first
	if dep.BuildLogs != "" {
		for _, line := range strings.Split(dep.BuildLogs, "\n") {
			if line != "" {
				fmt.Fprintf(w, "data: %s\n\n", line)
			}
		}
		flusher.Flush()
	}

	if dep.Status == "live" || dep.Status == "failed" || dep.Status == "rejected" || dep.Status == "pending" {
		fmt.Fprintf(w, "event: done\ndata: %s\n\n", dep.Status)
		flusher.Flush()
		return
	}

	ch, unsub := deps.Deployer.SubscribeLogs(dep.ID)
	defer unsub()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			for _, line := range strings.Split(strings.TrimRight(msg, "\n"), "\n") {
				fmt.Fprintf(w, "data: %s\n\n", line)
			}
			flusher.Flush()
		case <-ticker.C:
			if cur, err := deps.DB.GetDeployment(dep.ID); err == nil && cur != nil {
				if cur.Status == "live" || cur.Status == "failed" || cur.Status == "rejected" || cur.Status == "pending" {
					fmt.Fprintf(w, "event: done\ndata: %s\n\n", cur.Status)
					flusher.Flush()
					return
				}
			}
		}
	}
}

// --- API Tokens Management ---

func APITokensHandler(deps APIv1Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		switch r.Method {
		case http.MethodGet:
			tokens, err := deps.DB.ListAPITokens(uid)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed listing tokens")
				return
			}
			WriteJSON(w, http.StatusOK, tokens)

		case http.MethodPost:
			var req struct {
				Name          string `json:"name"`
				Scopes        string `json:"scopes"`
				ExpiresInDays int    `json:"expires_in_days"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
				WriteJSONError(w, http.StatusBadRequest, "token name required")
				return
			}
			ttl := time.Duration(0)
			if req.ExpiresInDays > 0 {
				ttl = time.Duration(req.ExpiresInDays) * 24 * time.Hour
			}
			raw, meta, err := deps.DB.CreateAPIToken(uid, req.Name, req.Scopes, ttl)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed creating token")
				return
			}
			deps.DB.RecordAuditLog(nil, "token.created", &uid, "name="+meta.Name)
			WriteJSON(w, http.StatusCreated, map[string]any{
				"token": raw, // shown ONCE
				"meta":  meta,
			})

		case http.MethodDelete:
			idStr := r.URL.Query().Get("id")
			if idStr == "" {
				idStr = strings.TrimPrefix(r.URL.Path, "/api/v1/tokens/")
			}
			id, err := strconv.ParseInt(idStr, 10, 64)
			if err != nil || id <= 0 {
				WriteJSONError(w, http.StatusBadRequest, "valid token id required")
				return
			}
			if err := deps.DB.DeleteAPIToken(uid, id); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed revoking token")
				return
			}
			deps.DB.RecordAuditLog(nil, "token.revoked", &uid, fmt.Sprintf("token_id=%d", id))
			WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})

		default:
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

func normalizeProjectType(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "dynamic") {
		return "dynamic"
	}
	return "static"
}

func checkSubdomainAndQuota(deps APIv1Deps, uid int64, subdomain string) error {
	existing, err := deps.DB.GetProjectBySubdomain(subdomain)
	if err != nil {
		return fmt.Errorf("subdomain lookup error")
	}
	if existing != nil {
		return fmt.Errorf("subdomain already taken")
	}
	if deps.Cfg.MaxProjectsPerUser > 0 {
		if cnt, err := deps.DB.CountProjectsByOwner(uid); err == nil && cnt >= deps.Cfg.MaxProjectsPerUser {
			return fmt.Errorf("project quota reached (%d max)", deps.Cfg.MaxProjectsPerUser)
		}
	}
	return nil
}

func stripCommonFolderPrefix(files []upload.FilePayload) []upload.FilePayload {
	if len(files) == 0 {
		return files
	}
	firstSlash := strings.Index(strings.ReplaceAll(files[0].Path, "\\", "/"), "/")
	if firstSlash <= 0 {
		return files
	}
	prefix := strings.ReplaceAll(files[0].Path, "\\", "/")[:firstSlash+1]
	for _, f := range files {
		norm := strings.ReplaceAll(f.Path, "\\", "/")
		if !strings.HasPrefix(norm, prefix) {
			return files
		}
	}
	out := make([]upload.FilePayload, len(files))
	for i, f := range files {
		norm := strings.ReplaceAll(f.Path, "\\", "/")
		out[i] = upload.FilePayload{
			Path:    strings.TrimPrefix(norm, prefix),
			Content: f.Content,
		}
	}
	return out
}

// handleDeploymentDebugShell manages ephemeral gVisor-gated (--network=none, --read-only,
// non-root UID 10001, 10m TTL) failed-build debug sandboxes with secret redaction.
func handleDeploymentDebugShell(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, dep *db.Deployment, tail []string) {
	if deps.Debug == nil {
		WriteJSONError(w, http.StatusServiceUnavailable, "debug shell manager unavailable")
		return
	}
	if len(tail) == 0 {
		WriteJSONError(w, http.StatusBadRequest, "debug action required (start, exec, close)")
		return
	}
	switch tail[0] {
	case "start":
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if dep.Status != "failed" && dep.Status != "rejected" {
			WriteJSONError(w, http.StatusBadRequest, "debug shell is only available for failed or rejected deployments")
			return
		}
		snapDir := deps.Deployer.DebugSnapshotDir(dep.ID)
		if info, err := os.Stat(snapDir); err != nil || !info.IsDir() {
			WriteJSONError(w, http.StatusNotFound, "no debug snapshot available for this deployment (snapshots expire after 30 minutes)")
			return
		}
		sid, err := gecrypto.RandomHex(16)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		sess, err := deps.Debug.Start(ctx, sid, uid, dep.ProjectID, dep.ID, snapDir)
		if err != nil {
			WriteJSONError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		deps.DB.RecordAuditLog(&dep.ProjectID, "debug_shell.started", &uid, fmt.Sprintf("deploy=%d container=%s runtime=runsc", dep.ID, sess.ContainerID))
		WriteJSON(w, http.StatusCreated, sess)

	case "exec":
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			SessionID string `json:"session_id"`
			Command   string `json:"command"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		out, exitCode, err := deps.Debug.Exec(r.Context(), req.SessionID, uid, req.Command)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		// Redact any project secret pattern from command output defensively
		envVars, _ := deps.Deployer.DecryptProjectEnvVars(dep.ProjectID)
		redactedOut := redact.New(envVars).Apply(out)
		WriteJSON(w, http.StatusOK, map[string]any{
			"output":    redactedOut,
			"exit_code": exitCode,
		})

	case "close":
		if r.Method != http.MethodPost && r.Method != http.MethodDelete {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			SessionID string `json:"session_id"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req)
		if req.SessionID == "" {
			req.SessionID = r.URL.Query().Get("session_id")
		}
		if err := deps.Debug.Close(req.SessionID, uid); err != nil {
			WriteJSONError(w, http.StatusNotFound, err.Error())
			return
		}
		deps.DB.RecordAuditLog(&dep.ProjectID, "debug_shell.closed", &uid, fmt.Sprintf("deploy=%d", dep.ID))
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		WriteJSONError(w, http.StatusNotFound, "unknown debug action")
	}
}

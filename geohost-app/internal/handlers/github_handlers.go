package handlers

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/deploy"
	ghclient "geohost/internal/github"
	"geohost/internal/runtime"
)

const githubStateCookie = "geohost_gh_state"

type GitHubDeps struct {
	DB       *db.DB
	Cfg      *config.Config
	Box      *gecrypto.SecretBox
	GitHub   *ghclient.Client
	Deployer *deploy.Manager
}

// GitHubAuthStartHandler redirects the user to GitHub OAuth with a CSRF state cookie.
func GitHubAuthStartHandler(deps GitHubDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if deps.GitHub == nil || !deps.GitHub.Configured() {
			WriteJSONError(w, http.StatusServiceUnavailable, "GitHub OAuth is not configured on this server")
			return
		}
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}
		mode := r.URL.Query().Get("mode") // "login" or "connect"
		if mode != "connect" {
			mode = "login"
		}
		state := mode + ":" + hex.EncodeToString(b)

		http.SetCookie(w, &http.Cookie{
			Name:     githubStateCookie,
			Value:    state,
			Path:     "/",
			HttpOnly: true,
			Secure:   deps.Cfg.CookieSecure,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   600,
		})
		http.Redirect(w, r, deps.GitHub.AuthorizeURL(state), http.StatusFound)
	}
}

// GitHubAuthCallbackHandler verifies CSRF state, exchanges code for access token,
// encrypts the token with AES-256-GCM, and logs in or links the current account.
func GitHubAuthCallbackHandler(deps GitHubDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if deps.GitHub == nil || !deps.GitHub.Configured() {
			http.Redirect(w, r, "/login?error=github_not_configured", http.StatusFound)
			return
		}
		stateCookie, err := r.Cookie(githubStateCookie)
		stateQuery := r.URL.Query().Get("state")
		code := r.URL.Query().Get("code")

		// Clear state cookie immediately
		http.SetCookie(w, &http.Cookie{
			Name:     githubStateCookie,
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Secure:   deps.Cfg.CookieSecure,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})

		if err != nil || stateCookie.Value == "" || subtle.ConstantTimeCompare([]byte(stateQuery), []byte(stateCookie.Value)) != 1 || code == "" {
			http.Redirect(w, r, "/login?error=invalid_github_state", http.StatusFound)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()

		accessToken, err := deps.GitHub.ExchangeCode(ctx, code)
		if err != nil {
			slog.Warn("github oauth exchange failed", "err", err)
			http.Redirect(w, r, "/login?error=github_exchange_failed", http.StatusFound)
			return
		}

		profile, err := deps.GitHub.GetUser(ctx, accessToken)
		if err != nil {
			slog.Warn("github profile fetch failed", "err", err)
			http.Redirect(w, r, "/login?error=github_profile_failed", http.StatusFound)
			return
		}

		tokenEnc, err := deps.Box.Encrypt(accessToken)
		if err != nil {
			slog.Error("github token encrypt failed", "err", err)
			http.Redirect(w, r, "/login?error=internal_error", http.StatusFound)
			return
		}

		isConnect := strings.HasPrefix(stateQuery, "connect:")
		ghID := ghclient.FormatUserID(profile.ID)
		displayName := profile.Name
		if displayName == "" {
			displayName = profile.Login
		}

		if isConnect {
			if uid, _, _, ok := AuthenticateRequest(deps.DB, r); ok {
				if err := deps.DB.LinkGitHubAccount(uid, ghID, profile.Login, tokenEnc); err != nil {
					slog.Error("github link failed", "err", err)
					http.Redirect(w, r, "/settings?error=github_link_failed", http.StatusFound)
					return
				}
				deps.DB.RecordAuditLog(nil, "github.connected", &uid, "github="+profile.Login)
				http.Redirect(w, r, "/settings?github=connected", http.StatusFound)
				return
			}
		}

		userID, err := deps.DB.FindOrCreateGitHubUser(profile.Email, ghID, profile.Login, displayName, tokenEnc)
		if err != nil {
			slog.Error("github user create/find failed", "err", err)
			http.Redirect(w, r, "/login?error=github_user_failed", http.StatusFound)
			return
		}
		sessToken, err := deps.DB.CreateSession(userID, sessionTTL)
		if err != nil {
			http.Redirect(w, r, "/login?error=session_failed", http.StatusFound)
			return
		}

		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookieName,
			Value:    sessToken,
			Path:     "/",
			HttpOnly: true,
			Secure:   deps.Cfg.CookieSecure,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   int(sessionTTL.Seconds()),
		})
		deps.DB.RecordAuditLog(nil, "auth.github_login", &userID, "github="+profile.Login)
		http.Redirect(w, r, "/dashboard", http.StatusFound)
	}
}

// GitHubStatusHandler reports whether the current user has linked GitHub and if OAuth is configured.
func GitHubStatusHandler(deps GitHubDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		conn, err := deps.DB.GetGitHubConnection(uid)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to load GitHub status")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"configured": deps.GitHub != nil && deps.GitHub.Configured(),
			"connected":  conn.Connected,
			"username":   conn.Username,
		})
	}
}

// GitHubDisconnectHandler unlinks GitHub and purges the encrypted access token.
func GitHubDisconnectHandler(deps GitHubDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		uid := GetUserIDFromContext(r)
		if err := deps.DB.UnlinkGitHubAccount(uid); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to disconnect GitHub")
			return
		}
		deps.DB.RecordAuditLog(nil, "github.disconnected", &uid, "")
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// GitHubReposHandler lists repositories accessible to the user's connected GitHub account.
func GitHubReposHandler(deps GitHubDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		tokenEnc, err := deps.DB.GetGitHubTokenEnc(uid)
		if err != nil || tokenEnc == "" {
			WriteJSONError(w, http.StatusBadRequest, "GitHub account not connected")
			return
		}
		token, err := deps.Box.Decrypt(tokenEnc)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to decrypt GitHub token")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		repos, err := deps.GitHub.ListRepos(ctx, token)
		if err != nil {
			WriteJSONError(w, http.StatusBadGateway, "failed to fetch repositories from GitHub: "+err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, repos)
	}
}

// GitHubBranchesHandler lists branches for a connected repository.
func GitHubBranchesHandler(deps GitHubDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid := GetUserIDFromContext(r)
		fullName := strings.TrimSpace(r.URL.Query().Get("repo"))
		if fullName == "" {
			WriteJSONError(w, http.StatusBadRequest, "repo query param required (owner/name)")
			return
		}
		tokenEnc, err := deps.DB.GetGitHubTokenEnc(uid)
		if err != nil || tokenEnc == "" {
			WriteJSONError(w, http.StatusBadRequest, "GitHub account not connected")
			return
		}
		token, err := deps.Box.Decrypt(tokenEnc)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to decrypt GitHub token")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		branches, err := deps.GitHub.ListBranches(ctx, token, fullName)
		if err != nil {
			WriteJSONError(w, http.StatusBadGateway, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, branches)
	}
}

// GitHubWebhookHandler receives push events at /webhooks/github or /webhooks/github/{projectID}
// and enforces mandatory constant-time HMAC-SHA256 verification before triggering auto-deploy.
func GitHubWebhookHandler(deps GitHubDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, 5<<20))
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, "failed to read webhook body")
			return
		}
		sigHeader := r.Header.Get("X-Hub-Signature-256")
		eventType := r.Header.Get("X-GitHub-Event")

		if eventType == "ping" {
			WriteJSON(w, http.StatusOK, map[string]string{"ok": "pong"})
			return
		}
		if eventType == "pull_request" {
			deps.handlePullRequestEvent(w, r, body, sigHeader)
			return
		}
		if eventType != "push" {
			WriteJSON(w, http.StatusOK, map[string]string{"ignored": eventType})
			return
		}

		var payload struct {
			Ref        string `json:"ref"`
			After      string `json:"after"`
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
		}

		// Per-project webhook URL (/webhooks/github/{projectID}) uses that project's encrypted secret
		trimmed := strings.TrimPrefix(r.URL.Path, "/webhooks/github")
		trimmed = strings.TrimPrefix(trimmed, "/")
		if trimmed != "" {
			projectID, err := strconv.ParseInt(trimmed, 10, 64)
			if err != nil || projectID <= 0 {
				WriteJSONError(w, http.StatusBadRequest, "invalid project webhook ID")
				return
			}
			secretEnc, err := deps.DB.GetProjectWebhookSecretEnc(projectID)
			if err != nil || secretEnc == "" {
				WriteJSONError(w, http.StatusUnauthorized, "webhook secret not configured")
				return
			}
			secret, err := deps.Box.Decrypt(secretEnc)
			if err != nil || !ghclient.VerifyWebhookSignature(secret, body, sigHeader) {
				WriteJSONError(w, http.StatusUnauthorized, "invalid webhook signature")
				return
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				WriteJSONError(w, http.StatusBadRequest, "invalid JSON payload")
				return
			}
			project, err := deps.DB.GetProjectDetail(projectID)
			if err != nil || project == nil {
				WriteJSONError(w, http.StatusNotFound, "project not found")
				return
			}
			if !project.AutoDeploy {
				WriteJSON(w, http.StatusOK, map[string]string{"status": "auto_deploy_disabled"})
				return
			}
			pushedBranch := strings.TrimPrefix(payload.Ref, "refs/heads/")
			if pushedBranch != project.RepoBranch {
				WriteJSON(w, http.StatusOK, map[string]string{"status": "branch_ignored", "branch": pushedBranch})
				return
			}
			deps.triggerWebhookDeploy(project, payload.After, pushedBranch)
			WriteJSON(w, http.StatusAccepted, map[string]string{"status": "deploy_triggered"})
			return
		}

		// Global GitHub App webhook (/webhooks/github) uses GITHUB_WEBHOOK_SECRET
		if deps.Cfg.GitHubWebhookSecret == "" {
			WriteJSONError(w, http.StatusServiceUnavailable, "global webhook secret not configured")
			return
		}
		if !ghclient.VerifyWebhookSignature(deps.Cfg.GitHubWebhookSecret, body, sigHeader) {
			WriteJSONError(w, http.StatusUnauthorized, "invalid webhook signature")
			return
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
		pushedBranch := strings.TrimPrefix(payload.Ref, "refs/heads/")
		projects, err := deps.DB.ListProjectsByRepo(payload.Repository.FullName)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "lookup failed")
			return
		}
		triggered := 0
		for i := range projects {
			p := &projects[i]
			if p.RepoBranch == pushedBranch {
				deps.triggerWebhookDeploy(p, payload.After, pushedBranch)
				triggered++
			}
		}
		WriteJSON(w, http.StatusAccepted, map[string]any{"status": "ok", "triggered": triggered})
	}
}

func (deps GitHubDeps) triggerWebhookDeploy(project *db.ProjectDetail, sha, branch string) {
	depID, err := deps.DB.CreateDeployment(db.Deployment{
		ProjectID: project.ID,
		Source:    "github",
		Status:    "queued",
		CommitSHA: sha,
		Branch:    branch,
		CommitMsg: fmt.Sprintf("Push to %s", branch),
	})
	if err != nil {
		slog.Error("webhook deployment creation failed", "project_id", project.ID, "err", err)
		return
	}
	var token string
	if project.OwnerID != nil {
		if enc, err := deps.DB.GetGitHubTokenEnc(*project.OwnerID); err == nil && enc != "" {
			token, _ = deps.Box.Decrypt(enc)
		}
	}
	deps.DB.RecordAuditLog(&project.ID, "github.webhook_deploy", project.OwnerID, fmt.Sprintf("deploy=%d branch=%s sha=%s", depID, branch, sha))
	deps.Deployer.DeployFromGitAsync(project, depID, project.OwnerID, token, sha, branch)
}

// handlePullRequestEvent provisions isolated ephemeral PR preview environments
// on opened/synchronize/reopened and tears them down automatically on close.
func (deps GitHubDeps) handlePullRequestEvent(w http.ResponseWriter, r *http.Request, body []byte, sigHeader string) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/webhooks/github")
	trimmed = strings.TrimPrefix(trimmed, "/")

	var prPayload struct {
		Action      string `json:"action"`
		Number      int    `json:"number"`
		PullRequest struct {
			Title string `json:"title"`
			Head  struct {
				Ref  string `json:"ref"`
				SHA  string `json:"sha"`
				Repo struct {
					FullName string `json:"full_name"`
				} `json:"repo"`
			} `json:"head"`
		} `json:"pull_request"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}

	var parents []db.ProjectDetail
	if trimmed != "" {
		projectID, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil || projectID <= 0 {
			WriteJSONError(w, http.StatusBadRequest, "invalid project webhook ID")
			return
		}
		secretEnc, err := deps.DB.GetProjectWebhookSecretEnc(projectID)
		secret, decErr := deps.Box.Decrypt(secretEnc)
		if err != nil || decErr != nil || !ghclient.VerifyWebhookSignature(secret, body, sigHeader) {
			WriteJSONError(w, http.StatusUnauthorized, "invalid webhook signature")
			return
		}
		if p, err := deps.DB.GetProjectDetail(projectID); err == nil && p != nil {
			parents = append(parents, *p)
		}
	} else {
		if deps.Cfg.GitHubWebhookSecret == "" || !ghclient.VerifyWebhookSignature(deps.Cfg.GitHubWebhookSecret, body, sigHeader) {
			WriteJSONError(w, http.StatusUnauthorized, "invalid webhook signature")
			return
		}
		_ = json.Unmarshal(body, &prPayload)
		parents, _ = deps.DB.ListProjectsByRepo(prPayload.Repository.FullName)
	}
	if err := json.Unmarshal(body, &prPayload); err != nil {
		WriteJSONError(w, http.StatusBadRequest, "invalid PR payload")
		return
	}

	action := prPayload.Action
	prNum := prPayload.Number
	if prNum <= 0 {
		WriteJSON(w, http.StatusOK, map[string]string{"ignored": "no_pr_number"})
		return
	}

	for i := range parents {
		parent := &parents[i]
		if action == "closed" {
			if existing, _ := deps.DB.FindPreviewProject(parent.ID, prNum); existing != nil {
				deps.Deployer.InvalidateProject(existing.ID, existing.Subdomain)
				if existing.RuntimeContainerID != "" {
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					_ = deps.Deployer.Runtime.StopAndRemove(ctx, existing.RuntimeContainerID)
					cancel()
				}
				_ = deps.DB.DeleteProjectForce(existing.ID)
				// Neon-style cleanup: automatically drop ephemeral PR database branch on close
				if pgSvc, err := deps.DB.GetProjectService(parent.ID, "postgres"); err == nil && pgSvc != nil && pgSvc.ContainerID != "" {
					branchName := fmt.Sprintf("pr_%d", prNum)
					dctx, dcancel := context.WithTimeout(context.Background(), 20*time.Second)
					if err := deps.Deployer.Runtime.DropPostgresBranch(dctx, pgSvc.ContainerID, pgSvc.DBName, branchName); err == nil {
						deps.DB.RecordAuditLog(&parent.ID, "db_branch.destroyed", nil, "pr="+branchName)
					}
					dcancel()
				}
				deps.DB.RecordAuditLog(&parent.ID, "preview.destroyed", nil, fmt.Sprintf("pr=%d subdomain=%s", prNum, existing.Subdomain))
			}
			continue
		}

		if action == "opened" || action == "synchronize" || action == "reopened" {
			// SECURITY: Verify repository matches on per-project webhooks and refuse to auto-build
			// or clone production Postgres DBs for untrusted fork pull requests.
			if parent.RepoFullName != "" && prPayload.Repository.FullName != "" &&
				!strings.EqualFold(parent.RepoFullName, prPayload.Repository.FullName) {
				continue
			}
			headRepo := strings.TrimSpace(prPayload.PullRequest.Head.Repo.FullName)
			if headRepo != "" && !strings.EqualFold(headRepo, prPayload.Repository.FullName) {
				deps.DB.RecordAuditLog(&parent.ID, "preview.fork_blocked", nil,
					fmt.Sprintf("pr=%d head_repo=%s (manual approval required)", prNum, headRepo))
				continue
			}
			previewSub := fmt.Sprintf("pr-%d-%s", prNum, parent.Subdomain)
			if len(previewSub) > 63 {
				previewSub = strings.TrimRight(previewSub[:63], "-")
			}
			previewProj, _ := deps.DB.FindPreviewProject(parent.ID, prNum)
			if previewProj == nil {
				pid, err := deps.DB.CreateProject(db.CreateProjectParams{
					OwnerID: parent.OwnerID, Subdomain: previewSub, ProjectType: parent.ProjectType,
					SourceType: "github", IsPublic: false, RepoFullName: parent.RepoFullName,
					RepoURL: parent.RepoURL, RepoBranch: prPayload.PullRequest.Head.Ref,
					RootDir: parent.RootDir, BuildCommand: parent.BuildCommand,
					InstallCommand: parent.InstallCommand, StartCommand: parent.StartCommand,
					OutputDir: parent.OutputDir, ContainerPort: parent.ContainerPort,
					SPAFallback: parent.SPAFallback, Status: "pending", ScanScore: 100,
				})
				if err != nil {
					slog.Error("preview project creation failed", "pr_number", prNum, "err", err)
					continue
				}
				_ = deps.DB.MarkProjectAsPreview(pid, parent.ID, prNum)
				previewProj, _ = deps.DB.GetProjectDetail(pid)
				deps.DB.RecordAuditLog(&parent.ID, "preview.created", nil, fmt.Sprintf("pr=%d subdomain=%s", prNum, previewSub))
			}
			if previewProj != nil {
				depID, _ := deps.DB.CreateDeployment(db.Deployment{
					ProjectID: previewProj.ID, Source: "github", Status: "queued",
					CommitSHA: prPayload.PullRequest.Head.SHA, Branch: prPayload.PullRequest.Head.Ref,
					CommitMsg: fmt.Sprintf("PR #%d: %s", prNum, prPayload.PullRequest.Title),
				})
				var token string
				if parent.OwnerID != nil {
					if enc, err := deps.DB.GetGitHubTokenEnc(*parent.OwnerID); err == nil && enc != "" {
						token, _ = deps.Box.Decrypt(enc)
					}
				}
				// Neon-style ephemeral DB branching: clone parent Postgres DB for this PR preview (zero downtime)
				dbBranchLabel := ""
				if pgSvc, err := deps.DB.GetProjectService(parent.ID, "postgres"); err == nil && pgSvc != nil && pgSvc.ContainerID != "" {
					branchName := fmt.Sprintf("pr_%d", prNum)
					bctx, bcancel := context.WithTimeout(context.Background(), 45*time.Second)
					if cloneMS, cErr := deps.Deployer.Runtime.ClonePostgresBranch(bctx, pgSvc.ContainerID, pgSvc.DBName, branchName); cErr == nil {
						if parentEnvs, eErr := deps.DB.GetAllEnvVarsEncrypted(parent.ID); eErr == nil {
							for _, ev := range parentEnvs {
								if ev.Key == "DATABASE_URL" {
									if parentURL, dErr := deps.Box.Decrypt(ev.ValueEnc); dErr == nil && parentURL != "" {
										if branchURL, rErr := runtime.RewriteDatabaseURL(parentURL, branchName); rErr == nil {
											if encURL, encErr := deps.Box.Encrypt(branchURL); encErr == nil {
												_ = deps.DB.UpsertEnvVar(previewProj.ID, "DATABASE_URL", encURL, true)
											}
										}
									}
									break
								}
							}
						}
						dbBranchLabel = fmt.Sprintf("`%s` (cloned in %dms)", branchName, cloneMS)
						deps.DB.RecordAuditLog(&parent.ID, "db_branch.pr_created", nil, fmt.Sprintf("pr=%d branch=%s ms=%d", prNum, branchName, cloneMS))
					}
					bcancel()
				}
				deps.Deployer.DeployFromGitAsync(previewProj, depID, parent.OwnerID, token, prPayload.PullRequest.Head.SHA, prPayload.PullRequest.Head.Ref)
				if token != "" && deps.GitHub != nil {
					go func(tok, repo string, pr int, sub, sha string, dID int64, dbLabel string) {
						cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						shortSHA := sha
						if len(shortSHA) > 7 {
							shortSHA = shortSHA[:7]
						}
						dbRow := ""
						if dbLabel != "" {
							dbRow = fmt.Sprintf("| **DB Branch** | %s |\n", dbLabel)
						}
						comment := fmt.Sprintf("### 🚀 GeoHost PR Preview\n\n| Field | Value |\n|-------|-------|\n| **Preview URL** | https://%s.%s |\n| **Commit** | `%s` |\n%s| **Deployment** | `#%d` (building in isolated sandbox) |\n", sub, deps.Cfg.BaseDomain, shortSHA, dbRow, dID)
						_ = deps.GitHub.UpsertPRComment(cctx, tok, repo, pr, "<!-- geohost-preview-bot -->", comment)
					}(token, parent.RepoFullName, prNum, previewSub, prPayload.PullRequest.Head.SHA, depID, dbBranchLabel)
				}
			}
		}
	}

	WriteJSON(w, http.StatusAccepted, map[string]any{"ok": true, "action": action, "pr": prNum})
}

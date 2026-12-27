package deploy

import (
	"fmt"
	"regexp"
	"strings"
)

// HealPatch represents a single actionable code/Dockerfile fix suggested by
// GeoHost's Auto-Healing Build Engine.
type HealPatch struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Category      string `json:"category"` // "dockerfile" | "config" | "env" | "dependency" | "runtime"
	Confidence    string `json:"confidence"` // "high" | "medium"
	RootCause     string `json:"root_cause"`
	File          string `json:"file"`
	UnifiedDiff   string `json:"unified_diff"`
	ActionKind    string `json:"action_kind"` // "redeploy_env" | "patch_dockerfile" | "manual"
	SuggestedCmd  string `json:"suggested_cmd,omitempty"`
	MissingEnvKey string `json:"missing_env_key,omitempty"`
}

// HealReport bundles the diagnosed root cause and all generated patches for a failed build.
type HealReport struct {
	DeploymentID int64       `json:"deployment_id"`
	Summary      string      `json:"summary"`
	Patches      []HealPatch `json:"patches"`
	CanAutoRetry bool        `json:"can_auto_retry"`
}

var (
	reMissingNodeBin = regexp.MustCompile(`sh:\s+([a-zA-Z0-9_.-]+):\s+not found`)
	reMissingNodeMod = regexp.MustCompile(`Cannot find module ['"]([^'"]+)['"]`)
	reMissingPyMod   = regexp.MustCompile(`ModuleNotFoundError:\s+No module named ['"]([^'"]+)['"]`)
	reMissingEnvLog  = regexp.MustCompile(`(?:Missing|not configured|undefined).*?([A-Z][A-Z0-9_]{2,})`)
	rePortMismatch   = regexp.MustCompile(`(?:EADDRINUSE|connection refused|timeout waiting for health|failed health check)`)
)

// DiagnoseBuildFailure inspects real build/runtime logs and produces ranked,
// reviewable unified diffs and one-click recovery hints.
func DiagnoseBuildFailure(deployID int64, logs, errMsg string) HealReport {
	combined := logs + "\n" + errMsg
	low := strings.ToLower(combined)
	var patches []HealPatch

	// 1. Missing CLI binary (next / vite / tsc / prisma) during build -> devDependencies stripped
	if m := reMissingNodeBin.FindStringSubmatch(combined); len(m) == 2 {
		bin := m[1]
		patches = append(patches, HealPatch{
			ID:         "include-dev-deps",
			Title:      fmt.Sprintf("Install devDependencies so `%s` is available during build", bin),
			Category:   "dockerfile",
			Confidence: "high",
			RootCause:  fmt.Sprintf("Build failed with `%s: not found`. Either `NODE_ENV=production` skipped devDependencies or npm exited early with an empty `node_modules/.bin` (check DNS/registry reachability).", bin),
			File:       "Dockerfile",
			UnifiedDiff: fmt.Sprintf(`--- a/Dockerfile
+++ b/Dockerfile
@@ -1,4 +1,4 @@
 COPY package*.json ./
-RUN npm ci --omit=dev
+RUN npm ci --include=dev --no-audit --no-fund
 COPY . .
 RUN npm run build`),
			ActionKind:   "patch_dockerfile",
			SuggestedCmd: "npm ci --include=dev --no-audit --no-fund",
		})
	}

	// 2. Missing Node module
	if m := reMissingNodeMod.FindStringSubmatch(combined); len(m) == 2 {
		mod := m[1]
		if !strings.HasPrefix(mod, ".") && !strings.HasPrefix(mod, "/") {
			patches = append(patches, HealPatch{
				ID:         "install-node-module",
				Title:      fmt.Sprintf("Add missing npm package `%s`", mod),
				Category:   "dependency",
				Confidence: "high",
				RootCause:  fmt.Sprintf("Runtime/bundler could not resolve module `%s`.", mod),
				File:       "package.json",
				UnifiedDiff: fmt.Sprintf(`--- a/package.json
+++ b/package.json
 // Run locally and commit updated lockfile:
+npm install %s`, mod),
				ActionKind:   "manual",
				SuggestedCmd: "npm install " + mod,
			})
		}
	}

	// 3. Permission denied under non-root UID 10001
	if strings.Contains(low, "eacces") || strings.Contains(low, "permission denied") {
		patches = append(patches, HealPatch{
			ID:         "fix-nonroot-chown",
			Title:      "Fix non-root UID 10001 ownership on build output directories",
			Category:   "dockerfile",
			Confidence: "high",
			RootCause:  "GeoHost runs containers as hardened non-root UID 10001. A file or build cache directory was created owned by root.",
			File:       "Dockerfile",
			UnifiedDiff: `--- a/Dockerfile
+++ b/Dockerfile
-COPY . .
+COPY --chown=10001:10001 . .
+RUN mkdir -p /app/.next && chown -R 10001:10001 /app/.next`,
			ActionKind: "patch_dockerfile",
		})
	}

	// 4. Next.js standalone server mismatch
	if strings.Contains(low, "standalone/server.js") || strings.Contains(low, "cannot find module '/app/server.js'") {
		patches = append(patches, HealPatch{
			ID:         "nextjs-standalone",
			Title:      "Enable `output: 'standalone'` in Next.js config",
			Category:   "config",
			Confidence: "high",
			RootCause:  "The container CMD expects `.next/standalone/server.js`, which Next.js only emits when `output: 'standalone'` is set.",
			File:       "next.config.mjs",
			UnifiedDiff: `--- a/next.config.mjs
+++ b/next.config.mjs
 const nextConfig = {
+  output: 'standalone',
 };`,
			ActionKind: "manual",
		})
	}

	// 5. Missing Python dependency
	if m := reMissingPyMod.FindStringSubmatch(combined); len(m) == 2 {
		mod := m[1]
		patches = append(patches, HealPatch{
			ID:         "install-py-module",
			Title:      fmt.Sprintf("Add `%s` to requirements.txt", mod),
			Category:   "dependency",
			Confidence: "high",
			RootCause:  fmt.Sprintf("Python raised ModuleNotFoundError for `%s`.", mod),
			File:       "requirements.txt",
			UnifiedDiff: fmt.Sprintf(`--- a/requirements.txt
+++ b/requirements.txt
+%s`, mod),
			ActionKind:   "manual",
			SuggestedCmd: fmt.Sprintf("echo %s >> requirements.txt", mod),
		})
	}

	// 6. Missing go.sum entry
	if strings.Contains(low, "missing go.sum entry") || strings.Contains(low, "updates to go.mod needed") {
		patches = append(patches, HealPatch{
			ID:         "go-mod-tidy",
			Title:      "Synchronize go.mod and go.sum during build",
			Category:   "dockerfile",
			Confidence: "high",
			RootCause:  "Go module checksums in go.sum do not match imports.",
			File:       "Dockerfile",
			UnifiedDiff: `--- a/Dockerfile
+++ b/Dockerfile
 COPY go.mod go.sum ./
-RUN go mod download
+RUN go mod tidy && go mod download`,
			ActionKind: "patch_dockerfile",
		})
	}

	// 7. Loopback binding / health-check timeout
	if rePortMismatch.MatchString(low) {
		patches = append(patches, HealPatch{
			ID:         "bind-all-interfaces",
			Title:      "Bind HTTP server to `0.0.0.0` and honor `$PORT`",
			Category:   "runtime",
			Confidence: "medium",
			RootCause:  "Container failed GeoHost's loopback health probe. Servers bound only to `127.0.0.1` inside a container cannot be reached across the container port mapping.",
			File:       "Dockerfile",
			UnifiedDiff: `--- a/Dockerfile
+++ b/Dockerfile
+ENV HOSTNAME=0.0.0.0
+ENV HOST=0.0.0.0`,
			ActionKind: "redeploy_env",
		})
	}

	// 8. Missing env var clue
	if m := reMissingEnvLog.FindStringSubmatch(combined); len(m) == 2 {
		key := m[1]
		if key != "ERROR" && key != "BUILD" && key != "EXIT" && key != "HTTP" && key != "EOF" {
			patches = append(patches, HealPatch{
				ID:            "missing-env-" + strings.ToLower(key),
				Title:         fmt.Sprintf("Configure environment variable `%s`", key),
				Category:      "env",
				Confidence:    "medium",
				RootCause:     fmt.Sprintf("Build/startup logs flagged `%s` as missing or unconfigured.", key),
				File:          "Project Workspace -> Env Vars",
				UnifiedDiff:   fmt.Sprintf("+%s=<set-value-in-encrypted-vault>", key),
				ActionKind:    "manual",
				MissingEnvKey: key,
			})
		}
	}

	summary := "No known deterministic auto-fix pattern matched. Inspect the full build logs or open the gVisor Debug Shell."
	canRetry := false
	if len(patches) > 0 {
		summary = fmt.Sprintf("Diagnosed %d actionable fix(es): %s", len(patches), patches[0].Title)
		for _, p := range patches {
			if p.ActionKind == "redeploy_env" || p.ActionKind == "patch_dockerfile" {
				canRetry = true
				break
			}
		}
	}
	return HealReport{
		DeploymentID: deployID,
		Summary:      summary,
		Patches:      patches,
		CanAutoRetry: canRetry,
	}
}

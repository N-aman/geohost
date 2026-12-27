package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"geohost/internal/db"
)

const (
	maxWorkspaceFiles    = 300
	maxWorkspaceFileSize = 512 * 1024
)

type WorkspaceFileEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// ResolveSafeWorkspacePath validates a relative file path against path traversal,
// symlinks, sensitive filenames (.env*, .git), and returns the absolute safe path.
func ResolveSafeWorkspacePath(root, rel string) (string, error) {
	raw := strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	if raw == "" || strings.Contains(raw, "\x00") {
		return "", fmt.Errorf("invalid path")
	}
	if strings.HasPrefix(raw, "/") || filepath.IsAbs(raw) {
		return "", fmt.Errorf("absolute paths are not allowed")
	}
	clean := filepath.Clean(filepath.FromSlash(raw))
	if clean == "." || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", fmt.Errorf("path escapes workspace")
	}
	for _, seg := range strings.Split(filepath.ToSlash(clean), "/") {
		low := strings.ToLower(seg)
		if low == ".git" || low == "node_modules" || low == ".env" || strings.HasPrefix(low, ".env.") {
			return "", fmt.Errorf("access to %q is forbidden in browser workspace", seg)
		}
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	full := filepath.Join(absRoot, clean)
	if full != absRoot && !strings.HasPrefix(full, absRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("path escapes workspace")
	}
	// Check every ancestor segment between absRoot and full so symlinked parent dirs cannot escape.
	cur := absRoot
	for _, seg := range strings.Split(filepath.ToSlash(clean), "/") {
		cur = filepath.Join(cur, seg)
		if info, err := os.Lstat(cur); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symlinks are blocked in browser workspace")
		}
	}
	return full, nil
}

func ensureWorkspaceSeeded(dataDir string, p *db.ProjectDetail) (string, error) {
	wsDir := filepath.Join(dataDir, "workspaces", strconv.FormatInt(p.ID, 10))
	if _, err := os.Stat(wsDir); err == nil {
		return wsDir, nil
	}
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		return "", err
	}
	// Seed from static release if present
	if p.ProjectType == "static" && p.StoragePath != "" {
		src := filepath.Join(dataDir, "approved", p.StoragePath)
		if info, err := os.Stat(src); err == nil && info.IsDir() {
			_ = copyWorkspaceDir(src, wsDir)
			return wsDir, nil
		}
	}
	// Otherwise seed clean starter scratchpad so users can experiment & ship immediately
	readme := fmt.Sprintf("# %s — GeoHost Cloud Workspace\n\nEdit files here, test commands in the isolated gVisor (`runsc`) sandbox terminal,\nand click **Ship to Production** to deploy directly.\n", p.Subdomain)
	indexHTML := fmt.Sprintf(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>%s</title></head>
<body style="background:#111110;color:#f5f5ee;font-family:system-ui;padding:40px">
  <h1 style="color:#f59e0b">%s</h1>
  <p>Edited live inside GeoHost Cloud Workspace.</p>
</body>
</html>
`, p.Subdomain, p.Subdomain)
	_ = os.WriteFile(filepath.Join(wsDir, "README.md"), []byte(readme), 0o600)
	_ = os.WriteFile(filepath.Join(wsDir, "index.html"), []byte(indexHTML), 0o600)
	return wsDir, nil
}

func copyWorkspaceDir(src, dst string) error {
	count := 0
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || count >= maxWorkspaceFiles {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == "." {
			return nil
		}
		low := strings.ToLower(d.Name())
		if low == ".git" || low == "node_modules" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxWorkspaceFileSize {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		count++
		return os.WriteFile(target, b, 0o600)
	})
}

func handleProjectWorkspace(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, sub string) {
	sub = strings.Trim(sub, "/")
	wsDir, err := ensureWorkspaceSeeded(deps.Cfg.DataDir, p)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "workspace initialization failed: "+err.Error())
		return
	}

	switch sub {
	case "ws":
		handleWorkspacePTY(deps, w, r, uid, p, wsDir)

	case "files":
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var files []WorkspaceFileEntry
		_ = filepath.WalkDir(wsDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || len(files) >= maxWorkspaceFiles {
				return nil
			}
			rel, err := filepath.Rel(wsDir, path)
			if err != nil {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			files = append(files, WorkspaceFileEntry{
				Path: filepath.ToSlash(rel),
				Size: info.Size(),
			})
			return nil
		})
		sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
		if files == nil {
			files = []WorkspaceFileEntry{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"files": files})

	case "file":
		if r.Method == http.MethodGet {
			rel := r.URL.Query().Get("path")
			full, err := ResolveSafeWorkspacePath(wsDir, rel)
			if err != nil {
				WriteJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			info, err := os.Stat(full)
			if err != nil || info.IsDir() {
				WriteJSONError(w, http.StatusNotFound, "file not found")
				return
			}
			if info.Size() > maxWorkspaceFileSize {
				WriteJSONError(w, http.StatusRequestEntityTooLarge, "file exceeds 512 KB editor limit")
				return
			}
			b, err := os.ReadFile(full)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed reading file")
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{"path": rel, "content": string(b)})
			return
		}
		if r.Method == http.MethodPut || r.Method == http.MethodPost {
			var req struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, maxWorkspaceFileSize+16384)).Decode(&req); err != nil {
				WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
				return
			}
			if len(req.Content) > maxWorkspaceFileSize {
				WriteJSONError(w, http.StatusRequestEntityTooLarge, "content exceeds 512 KB limit")
				return
			}
			full, err := ResolveSafeWorkspacePath(wsDir, req.Path)
			if err != nil {
				WriteJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed creating directory")
				return
			}
			tmp := full + ".tmp"
			if err := os.WriteFile(tmp, []byte(req.Content), 0o600); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed writing file")
				return
			}
			if err := os.Rename(tmp, full); err != nil {
				_ = os.Remove(tmp)
				WriteJSONError(w, http.StatusInternalServerError, "failed committing file")
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "path": req.Path, "bytes": len(req.Content)})
			return
		}
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")

	case "exec":
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req struct {
			Command string `json:"command"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		cmdStr := strings.TrimSpace(req.Command)
		if cmdStr == "" {
			WriteJSONError(w, http.StatusBadRequest, "command required")
			return
		}
		if !deps.Runtime.Capabilities().DockerAvailable {
			WriteJSONError(w, http.StatusServiceUnavailable, "isolated gVisor sandbox unavailable")
			return
		}
		rtName := deps.Runtime.Capabilities().ActiveRuntime
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		args := []string{
			"run", "--rm",
			"--runtime=" + rtName,
			"--network=none",
			"--read-only",
			"--tmpfs", "/tmp:size=64m,noexec,nosuid",
			"--cap-drop=ALL",
			"--security-opt", "no-new-privileges:true",
			"--memory=192m",
			"--cpus=0.5",
			"--pids-limit=64",
			"-v", wsDir + ":/workspace:ro",
			"-w", "/workspace",
			"node:20-alpine",
			"sh", "-c", cmdStr,
		}
		var stdout, stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, "docker", args...)
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		start := time.Now()
		runErr := cmd.Run()
		exitCode := 0
		if runErr != nil {
			if ee, ok := runErr.(*exec.ExitError); ok {
				exitCode = ee.ExitCode()
			} else {
				exitCode = -1
			}
		}
		out := stdout.String()
		errOut := stderr.String()
		if len(out) > 16384 {
			out = out[:16384] + "\n...[truncated]"
		}
		if len(errOut) > 8192 {
			errOut = errOut[:8192] + "\n...[truncated]"
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"runtime":     rtName,
			"command":     cmdStr,
			"exit_code":   exitCode,
			"stdout":      out,
			"stderr":      errOut,
			"duration_ms": time.Since(start).Milliseconds(),
		})

	case "ship":
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		stageDir, err := os.MkdirTemp(filepath.Join(deps.Cfg.DataDir, "quarantine"), "ws_ship_"+strconv.FormatInt(p.ID, 10)+"_")
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := copyWorkspaceDir(wsDir, stageDir); err != nil {
			_ = os.RemoveAll(stageDir)
			WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		depID, err := deps.DB.CreateDeployment(db.Deployment{
			ProjectID: p.ID,
			Source:    "workspace",
			Status:    "queued",
			CommitMsg: "Shipped from GeoHost Cloud Workspace",
		})
		if err != nil {
			_ = os.RemoveAll(stageDir)
			WriteJSONError(w, http.StatusInternalServerError, "failed creating deployment")
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "workspace.shipped", &uid, "deploy="+strconv.FormatInt(depID, 10))
		if p.ProjectType == "dynamic" {
			deps.Deployer.DeployDynamicAsync(p, depID, stageDir, stageDir, 0, &uid)
			WriteJSON(w, http.StatusAccepted, map[string]any{"ok": true, "deployment_id": depID, "status": "building"})
			return
		}
		res, err := deps.Deployer.ProcessStaticWorkspace(p, depID, stageDir, 0, &uid, "workspace")
		_ = os.RemoveAll(stageDir)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "deployment_id": depID, "status": res.Status, "url": res.URL})

	default:
		WriteJSONError(w, http.StatusNotFound, "unknown workspace endpoint")
	}
}

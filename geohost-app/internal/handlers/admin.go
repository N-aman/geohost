package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"geohost/internal/cache"
	"geohost/internal/db"
	"geohost/internal/runtime"
)

// AdminDeps bundles dependencies for admin-only handlers.
type AdminDeps struct {
	DB      *db.DB
	DataDir string
	Cache   *cache.LRUCache
	Runtime *runtime.Manager
}

func (d AdminDeps) invalidate(projectID int64) {
	if d.Cache == nil || d.DB == nil {
		return
	}
	if p, err := d.DB.GetProjectByID(projectID); err == nil && p != nil {
		d.Cache.Remove("subdomain:" + strings.ToLower(p.Subdomain))
	}
	if domains, err := d.DB.ListCustomDomains(projectID); err == nil {
		for _, cd := range domains {
			d.Cache.Remove("domain:" + strings.ToLower(cd.Domain))
		}
	}
}

func (d AdminDeps) stopContainerIfDynamic(projectID int64) {
	if d.Runtime == nil || d.DB == nil {
		return
	}
	p, err := d.DB.GetProjectDetail(projectID)
	if err != nil || p == nil || p.RuntimeContainerID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = d.Runtime.StopAndRemove(ctx, p.RuntimeContainerID)
	_ = d.DB.SetProjectRuntime(projectID, "", 0, "stopped")
}

type projectActionRequest struct {
	ProjectID int64  `json:"project_id"`
	Reason    string `json:"reason,omitempty"`
}

// ApproveHandler moves a project's files from quarantine to approved, creates the atomic
// current release link, invalidates LRU cache, and logs to audit_log.
func ApproveHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req projectActionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := deps.DB.ApproveProject(req.ProjectID); err != nil {
			if errors.Is(err, db.ErrProjectNotPending) {
				WriteJSONError(w, http.StatusConflict, "project is not pending")
				return
			}
			slog.Error("admin approve failed", "project_id", req.ProjectID, "err", err)
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}

		idStr := strconv.FormatInt(req.ProjectID, 10)
		src := filepath.Join(deps.DataDir, "quarantine", idStr)
		dst := filepath.Join(deps.DataDir, "approved", idStr)
		if _, err := os.Stat(src); err == nil {
			_ = os.RemoveAll(dst)
			if err := os.Rename(src, dst); err != nil {
				slog.Error("CRITICAL: project approved in DB but file move failed", "project_id", req.ProjectID, "err", err)
				WriteJSONError(w, http.StatusInternalServerError, "approved but file move failed")
				return
			}
		}

		actor := GetUserIDFromContext(r)
		deps.invalidate(req.ProjectID)
		deps.DB.RecordAuditLog(&req.ProjectID, "admin.approve", &actor, "")
		WriteJSON(w, http.StatusOK, map[string]any{"success": true, "message": fmt.Sprintf("project %d approved", req.ProjectID)})
	}
}

// RejectHandler marks a project rejected, removes files & containers, invalidates cache, and audits.
func RejectHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req projectActionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if req.Reason == "" {
			req.Reason = "rejected by admin"
		}

		p, err := deps.DB.GetProject(req.ProjectID)
		if err != nil || p == nil {
			WriteJSONError(w, http.StatusNotFound, "project not found")
			return
		}

		idStr := strconv.FormatInt(req.ProjectID, 10)
		if p.Status == "pending" {
			if err := deps.DB.RejectProject(req.ProjectID, req.Reason); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "reject failed")
				return
			}
			_ = os.RemoveAll(filepath.Join(deps.DataDir, "quarantine", idStr))
		} else if p.Status == "approved" || p.Status == "suspended" {
			if err := deps.DB.RejectApprovedProject(req.ProjectID, req.Reason); err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "reject failed")
				return
			}
			_ = os.RemoveAll(filepath.Join(deps.DataDir, "approved", idStr))
		} else {
			WriteJSONError(w, http.StatusConflict, "project is already rejected")
			return
		}

		actor := GetUserIDFromContext(r)
		deps.stopContainerIfDynamic(req.ProjectID)
		deps.invalidate(req.ProjectID)
		deps.DB.RecordAuditLog(&req.ProjectID, "admin.reject", &actor, req.Reason)
		WriteJSON(w, http.StatusOK, map[string]any{"success": true, "message": fmt.Sprintf("project %d rejected", req.ProjectID)})
	}
}

// SuspendHandler suspends an approved project immediately, stopping containers & invalidating LRU cache.
func SuspendHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req projectActionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := deps.DB.SuspendProject(req.ProjectID); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "suspend failed: "+err.Error())
			return
		}

		actor := GetUserIDFromContext(r)
		deps.invalidate(req.ProjectID)
		// Pause running container if dynamic
		if deps.Runtime != nil {
			if p, err := deps.DB.GetProjectDetail(req.ProjectID); err == nil && p != nil && p.RuntimeContainerID != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				_ = deps.Runtime.StopContainer(ctx, p.RuntimeContainerID)
				cancel()
				_ = deps.DB.SetProjectRuntime(req.ProjectID, p.RuntimeContainerID, p.RuntimePort, "stopped")
			}
		}
		deps.DB.RecordAuditLog(&req.ProjectID, "admin.suspend", &actor, "")
		WriteJSON(w, http.StatusOK, map[string]any{"success": true, "message": fmt.Sprintf("project %d suspended", req.ProjectID)})
	}
}

// UnsuspendHandler restores a suspended project back to approved immediately.
func UnsuspendHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var req projectActionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := deps.DB.UnsuspendProject(req.ProjectID); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "unsuspend failed: "+err.Error())
			return
		}

		actor := GetUserIDFromContext(r)
		if deps.Runtime != nil {
			if p, err := deps.DB.GetProjectDetail(req.ProjectID); err == nil && p != nil && p.RuntimeContainerID != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				if err := deps.Runtime.StartContainer(ctx, p.RuntimeContainerID); err == nil {
					_ = deps.DB.SetProjectRuntime(req.ProjectID, p.RuntimeContainerID, p.RuntimePort, "running")
				}
				cancel()
			}
		}
		deps.invalidate(req.ProjectID)
		deps.DB.RecordAuditLog(&req.ProjectID, "admin.unsuspend", &actor, "")
		WriteJSON(w, http.StatusOK, map[string]any{"success": true, "message": fmt.Sprintf("project %d unsuspended", req.ProjectID)})
	}
}

// DeleteHandler permanently removes a rejected or suspended project from DB, disk, cache, and runtime.
func DeleteHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var req projectActionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		// SECURITY/CORRECTNESS: Delete DB record (which validates status is rejected/suspended)
		// BEFORE tearing down the container or wiping approved files.
		if err := deps.DB.DeleteProject(req.ProjectID); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "delete failed: "+err.Error())
			return
		}
		deps.invalidate(req.ProjectID)
		deps.stopContainerIfDynamic(req.ProjectID)

		idStr := strconv.FormatInt(req.ProjectID, 10)
		_ = os.RemoveAll(filepath.Join(deps.DataDir, "quarantine", idStr))
		_ = os.RemoveAll(filepath.Join(deps.DataDir, "approved", idStr))

		actor := GetUserIDFromContext(r)
		deps.DB.RecordAuditLog(nil, "admin.delete", &actor, fmt.Sprintf("deleted_project_id=%d", req.ProjectID))
		WriteJSON(w, http.StatusOK, map[string]any{"success": true, "message": fmt.Sprintf("project %d permanently deleted", req.ProjectID)})
	}
}

// ListProjectsHandler returns projects filtered by ?status=.
func ListProjectsHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		status := r.URL.Query().Get("status")
		if status == "" {
			status = "pending"
		}
		projects, err := deps.DB.ListProjectsByStatus(status)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid status or internal error")
			return
		}
		WriteJSON(w, http.StatusOK, projects)
	}
}

// ListAuditLogsHandler returns recent security/admin audit entries.
// Supports optional ?q=, ?action=, ?limit=, ?offset= filtering with pagination envelope.
func ListAuditLogsHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		action := strings.TrimSpace(r.URL.Query().Get("action"))
		if q != "" || action != "" || r.URL.Query().Get("paged") == "1" {
			entries, total, err := deps.DB.ListAuditLogsFiltered(q, action, limit, offset)
			if err != nil {
				WriteJSONError(w, http.StatusInternalServerError, "failed to load audit logs")
				return
			}
			WriteJSON(w, http.StatusOK, map[string]any{
				"entries": entries,
				"total":   total,
				"limit":   limit,
				"offset":  offset,
			})
			return
		}
		logs, err := deps.DB.ListAuditLogs(limit)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to load audit logs")
			return
		}
		WriteJSON(w, http.StatusOK, logs)
	}
}

type fileEntry struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func resolveProjectBrowseRoot(deps AdminDeps, projectID int64) string {
	idStr := strconv.FormatInt(projectID, 10)
	dir := filepath.Join(deps.DataDir, "quarantine", idStr)
	if _, err := os.Stat(dir); err == nil {
		return dir
	}
	if p, err := deps.DB.GetProjectDetail(projectID); err == nil && p != nil && p.StoragePath != "" && p.ProjectType == "static" {
		candidate := filepath.Join(deps.DataDir, "approved", p.StoragePath)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	return filepath.Join(deps.DataDir, "approved", idStr)
}

// ListFilesHandler returns file entries for a project.
func ListFilesHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		id, err := strconv.ParseInt(r.URL.Query().Get("project_id"), 10, 64)
		if err != nil || id <= 0 {
			WriteJSONError(w, http.StatusBadRequest, "invalid project_id")
			return
		}
		if p, err := deps.DB.GetProjectDetail(id); err == nil && p != nil && p.ProjectType == "dynamic" {
			WriteJSON(w, http.StatusOK, []fileEntry{
				{Name: fmt.Sprintf("docker-image:%s", p.StoragePath), Size: p.FileSizeBytes},
			})
			return
		}
		dir := resolveProjectBrowseRoot(deps, id)
		var files []fileEntry
		err = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			files = append(files, fileEntry{Name: filepath.ToSlash(rel), Size: info.Size()})
			return nil
		})
		if err != nil {
			WriteJSONError(w, http.StatusNotFound, "project files not found")
			return
		}
		if files == nil {
			files = []fileEntry{}
		}
		WriteJSON(w, http.StatusOK, files)
	}
}

// PreviewFileHandler safely serves a file from quarantine or approved with symlink containment.
func PreviewFileHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		projectID, err := strconv.ParseInt(r.URL.Query().Get("project_id"), 10, 64)
		if err != nil || projectID <= 0 {
			WriteJSONError(w, http.StatusBadRequest, "invalid project_id")
			return
		}
		filePath := r.URL.Query().Get("path")
		if filePath == "" {
			filePath = "index.html"
		}
		cleanPath := filepath.Clean(filepath.FromSlash(filePath))
		if strings.HasPrefix(cleanPath, "..") || filepath.IsAbs(cleanPath) {
			WriteJSONError(w, http.StatusForbidden, "invalid path traversal")
			return
		}

		rootDir := resolveProjectBrowseRoot(deps, projectID)
		rootReal, err := filepath.EvalSymlinks(rootDir)
		if err != nil {
			WriteJSONError(w, http.StatusNotFound, "project files not found")
			return
		}
		candidate := filepath.Join(rootReal, cleanPath)
		targetReal, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			WriteJSONError(w, http.StatusNotFound, "file not found")
			return
		}
		if !strings.HasPrefix(targetReal, rootReal+string(os.PathSeparator)) {
			WriteJSONError(w, http.StatusForbidden, "path escapes project root")
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline' data: blob:; script-src 'self' 'unsafe-inline' https:; style-src 'self' 'unsafe-inline' https:; object-src 'none';")
		http.ServeFile(w, r, targetReal)
	}
}

// DynamicInspectHandler returns live container logs and synthetic HTTP/asset probe
// telemetry for dynamic apps in the Admin console without embedding untrusted JS.
func DynamicInspectHandler(deps AdminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		projectID, err := strconv.ParseInt(r.URL.Query().Get("project_id"), 10, 64)
		if err != nil || projectID <= 0 {
			WriteJSONError(w, http.StatusBadRequest, "invalid project_id")
			return
		}
		p, err := deps.DB.GetProjectDetail(projectID)
		if err != nil || p == nil {
			WriteJSONError(w, http.StatusNotFound, "project not found")
			return
		}
		if p.ProjectType != "dynamic" {
			WriteJSONError(w, http.StatusBadRequest, "project is not dynamic")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()

		logs := ""
		if deps.Runtime != nil && p.RuntimeContainerID != "" {
			if out, lErr := deps.Runtime.ContainerLogs(ctx, p.RuntimeContainerID, 80); lErr == nil {
				logs = out
			}
		}

		var probe any
		if r.URL.Query().Get("live") == "1" && p.RuntimePort > 0 && p.RuntimeStatus == "running" {
			rep := runtime.RunSyntheticProbe(ctx, p.RuntimePort)
			if raw, jErr := json.Marshal(rep); jErr == nil {
				_ = deps.DB.SaveProjectProbe(p.ID, string(raw))
			}
			probe = rep
		} else if raw, _ := deps.DB.GetProjectProbe(p.ID); raw != "" {
			var rep runtime.SyntheticProbeReport
			if json.Unmarshal([]byte(raw), &rep) == nil {
				probe = rep
			}
		}

		WriteJSON(w, http.StatusOK, map[string]any{
			"project_id":     p.ID,
			"image":          p.StoragePath,
			"container_id":   p.RuntimeContainerID,
			"runtime_port":   p.RuntimePort,
			"container_port": p.ContainerPort,
			"runtime_status": p.RuntimeStatus,
			"probe":          probe,
			"logs":           logs,
		})
	}
}

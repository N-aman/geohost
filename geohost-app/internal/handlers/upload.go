package handlers

import (
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"geohost/internal/db"
	"geohost/internal/deploy"
	"geohost/internal/scanner"
	"geohost/internal/upload"
)

// UploadDeps bundles what the upload handler needs.
type UploadDeps struct {
	DB                *db.DB
	DataDir           string
	MaxUploadBytes    int64
	MaxExtractedBytes int64
	MaxExtractFiles   int
	Scanner           *scanner.SafetyScanner
	Deployer          *deploy.Manager
}

// UploadHandler processes .zip / .tar.gz / .tgz uploads (static or dynamic),
// supporting both session cookies and Bearer API tokens, fixing legacy field
// mismatches ("file" and "site"), honoring is_public, and recording versioned deployments.
func UploadHandler(deps UploadDeps) http.HandlerFunc {
	if deps.Scanner == nil {
		deps.Scanner = scanner.NewSafetyScanner()
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		// 1. Authenticate via session cookie OR Bearer API token
		userID, scopes, method, ok := AuthenticateRequest(deps.DB, r)
		if !ok {
			WriteJSONError(w, http.StatusUnauthorized, "authentication required: please sign in to upload")
			return
		}
		if method == "cookie" && !VerifySameOrigin(r) {
			WriteJSONError(w, http.StatusForbidden, "cross-origin request blocked")
			return
		}
		if !hasScope(scopes, "deploy") {
			WriteJSONError(w, http.StatusForbidden, "token missing deploy scope")
			return
		}

		// 2. Request body cap
		r.Body = http.MaxBytesReader(w, r.Body, deps.MaxUploadBytes)

		subdomain := strings.ToLower(strings.TrimSpace(r.FormValue("subdomain")))
		if !db.ValidSubdomain(subdomain) {
			WriteJSONError(w, http.StatusBadRequest, "invalid subdomain format: 3-63 lowercase alphanumeric characters or hyphens")
			return
		}

		projectType := strings.ToLower(strings.TrimSpace(r.FormValue("project_type")))
		if projectType != "dynamic" {
			projectType = "static"
		}

		isPublic := true
		if v := strings.TrimSpace(r.FormValue("is_public")); v == "0" || strings.EqualFold(v, "false") {
			isPublic = false
		}

		// 3. Quota check & collision check
		existing, err := deps.DB.GetProjectBySubdomain(subdomain)
		if err != nil {
			slog.Error("upload subdomain lookup failed", "err", err)
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}
		if existing != nil {
			WriteJSONError(w, http.StatusConflict, "subdomain already taken")
			return
		}

		if deps.Deployer != nil && deps.Deployer.Cfg.MaxProjectsPerUser > 0 {
			if cnt, err := deps.DB.CountProjectsByOwner(userID); err == nil && cnt >= deps.Deployer.Cfg.MaxProjectsPerUser {
				WriteJSONError(w, http.StatusForbidden, fmt.Sprintf("project quota reached (%d max)", deps.Deployer.Cfg.MaxProjectsPerUser))
				return
			}
		}

		// 4. Read uploaded file (support both "file" from Upload.jsx and legacy "site")
		file, header, err := r.FormFile("file")
		if err != nil {
			file, header, err = r.FormFile("site")
			if err != nil {
				WriteJSONError(w, http.StatusBadRequest, "missing 'file' archive field")
				return
			}
		}
		defer file.Close()

		tempQuarantineID, err := randomHexName(8)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}

		tempDir := filepath.Join(deps.DataDir, "quarantine", "tmp_"+tempQuarantineID)
		if err := os.MkdirAll(tempDir, 0o755); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}
		removeTemp := true
		defer func() {
			if removeTemp {
				_ = os.RemoveAll(tempDir)
			}
		}()

		origName := header.Filename
		ext := ".zip"
		if strings.HasSuffix(strings.ToLower(origName), ".tar.gz") {
			ext = ".tar.gz"
		} else if strings.HasSuffix(strings.ToLower(origName), ".tgz") {
			ext = ".tgz"
		}
		archivePath := filepath.Join(tempDir, "payload"+ext)
		if err := saveStreamToPath(archivePath, file); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "upload failed to save")
			return
		}

		extractDir := filepath.Join(tempDir, "extracted")
		if err := os.MkdirAll(extractDir, 0o755); err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}

		mode := upload.ModeStatic
		if projectType == "dynamic" {
			mode = upload.ModeSource
		}
		result, err := upload.SafeExtractAuto(archivePath, origName, extractDir, deps.MaxExtractedBytes, deps.MaxExtractFiles, mode)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, "archive failed validation: "+err.Error())
			return
		}
		_ = upload.StripSingleTopFolder(extractDir)

		sourceType := "zip"
		if ext == ".tar.gz" || ext == ".tgz" {
			sourceType = "targz"
		}

		// Create project record
		projectID, err := deps.DB.CreateProject(db.CreateProjectParams{
			OwnerID:     &userID,
			Subdomain:   subdomain,
			ProjectType: projectType,
			SourceType:  sourceType,
			IsPublic:    isPublic,
			SPAFallback: true,
			Status:      "pending",
			ScanScore:   100,
		})
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to record project")
			return
		}

		deployID, err := deps.DB.CreateDeployment(db.Deployment{
			ProjectID:   projectID,
			Source:      sourceType,
			Status:      "queued",
			TriggeredBy: &userID,
		})
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, "failed to create deployment record")
			return
		}

		project, _ := deps.DB.GetProjectDetail(projectID)
		deps.DB.RecordAuditLog(&projectID, "project.created", &userID, fmt.Sprintf("subdomain=%s type=%s source=%s", subdomain, projectType, sourceType))

		// Dynamic app deployment runs asynchronously inside isolated Docker container
		if projectType == "dynamic" && deps.Deployer != nil {
			removeTemp = false
			deps.Deployer.DeployDynamicAsync(project, deployID, extractDir, tempDir, result.TotalBytes, &userID)
			WriteJSON(w, http.StatusAccepted, map[string]any{
				"status":        "building",
				"project_id":    projectID,
				"deployment_id": deployID,
				"subdomain":     subdomain,
				"project_type":  "dynamic",
				"message":       "Dynamic app queued for security scan and isolated container build",
			})
			return
		}

		// Static archive deployment (synchronous scan + instant publish!)
		if deps.Deployer != nil {
			res, err := deps.Deployer.ProcessStaticWorkspace(project, deployID, extractDir, result.TotalBytes, &userID, sourceType)
			if err != nil {
				_ = deps.DB.DeleteProjectForce(projectID)
				WriteJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			if res.Status == "rejected" {
				_ = deps.DB.DeleteProjectForce(projectID)
				WriteJSON(w, http.StatusBadRequest, map[string]any{
					"error":        "Security policy violation",
					"block_reason": res.Message,
					"score":        res.Score,
					"scan_score":   res.Score,
					"findings":     res.Findings,
				})
				return
			}
			code := http.StatusCreated
			if res.Status == "pending" {
				code = http.StatusAccepted
			}
			WriteJSON(w, code, res)
			return
		}

		WriteJSONError(w, http.StatusInternalServerError, "deploy manager not configured")
	}
}

func saveStreamToPath(path string, src io.Reader) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, src)
	return err
}

func randomHexName(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", b), nil
}

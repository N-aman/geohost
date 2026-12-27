package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

func handleProjectDBBranches(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, branchParam string) {
	pgSvc, err := deps.DB.GetProjectService(p.ID, "postgres")
	if err != nil || pgSvc == nil || pgSvc.ContainerID == "" {
		if r.Method == http.MethodGet {
			WriteJSON(w, http.StatusOK, map[string]any{"available": false, "branches": []runtime.DBBranchInfo{}})
			return
		}
		WriteJSONError(w, http.StatusBadRequest, "provision a PostgreSQL 16 sidecar first to use DB branching")
		return
	}
	primaryDB := pgSvc.DBName
	if primaryDB == "" {
		primaryDB = "app"
	}

	switch r.Method {
	case http.MethodGet:
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		branches, err := deps.Runtime.ListPostgresBranches(ctx, pgSvc.ContainerID, primaryDB)
		if err != nil {
			WriteJSONError(w, http.StatusBadGateway, "failed listing DB branches: "+err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"available":  true,
			"primary_db": primaryDB,
			"branches":   branches,
		})

	case http.MethodPost:
		var req struct {
			Name string `json:"name"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			WriteJSONError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		branchDB, err := runtime.SanitizeDBBranchName(req.Name)
		if err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if branchDB == primaryDB {
			WriteJSONError(w, http.StatusBadRequest, "branch name cannot match primary database")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		cloneMS, err := deps.Runtime.ClonePostgresBranch(ctx, pgSvc.ContainerID, primaryDB, branchDB)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "db_branch.created", &uid, "branch="+branchDB+" from="+primaryDB)
		WriteJSON(w, http.StatusCreated, map[string]any{
			"ok":       true,
			"branch":   branchDB,
			"from":     primaryDB,
			"clone_ms": cloneMS,
		})

	case http.MethodDelete:
		branchDB := strings.TrimSpace(branchParam)
		if branchDB == "" {
			WriteJSONError(w, http.StatusBadRequest, "branch name required")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := deps.Runtime.DropPostgresBranch(ctx, pgSvc.ContainerID, primaryDB, branchDB); err != nil {
			WriteJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "db_branch.dropped", &uid, "branch="+branchDB)
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})

	default:
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

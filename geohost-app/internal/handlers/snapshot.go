package handlers

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"geohost/internal/db"
)

func handleProjectSnapshot(deps APIv1Deps, w http.ResponseWriter, r *http.Request, uid int64, p *db.ProjectDetail, sub string) {
	if deps.Snapshots == nil {
		WriteJSONError(w, http.StatusServiceUnavailable, "gVisor snapshot manager unavailable")
		return
	}
	sub = strings.Trim(sub, "/")
	if sub == "bench" && r.Method == http.MethodPost {
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		res, err := deps.Snapshots.RunRoundTripBenchmark(ctx, p.ID)
		if err != nil {
			WriteJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		deps.DB.RecordAuditLog(&p.ID, "snapshot.bench", &uid, "restore_ms="+strconv.FormatInt(res.RestoreMS, 10)+" checkpoint_ms="+strconv.FormatInt(res.CheckpointMS, 10))
		WriteJSON(w, http.StatusOK, res)
		return
	}
	if r.Method == http.MethodGet {
		last, ok := deps.Snapshots.LastBenchmark(p.ID)
		WriteJSON(w, http.StatusOK, map[string]any{
			"has_benchmark": ok,
			"last":          last,
		})
		return
	}
	WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
}

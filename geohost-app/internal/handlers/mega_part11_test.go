package handlers

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"geohost/internal/db"
	"geohost/internal/edgeproxy"
)

func TestCaptureConfigDBBranchUploadAndGoogleAuth(t *testing.T) {
	apiDeps, _, uid, _, uTok, _ := setupMegaHandlersEnv(t, goruntime.GOOS != "windows")
	database := apiDeps.DB
	pid, _ := database.CreateProject(db.CreateProjectParams{OwnerID: &uid, Subdomain: "w11-proj", ProjectType: "dynamic", Status: "approved", ContainerPort: 3000})
	p, _ := database.GetProjectDetail(pid)

	req := func(m, target, body, ct string) *http.Request {
		r := httptest.NewRequest(m, target, strings.NewReader(body))
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		return r
	}

	// --- capture.go (all branches!) ---
	noCap := apiDeps
	noCap.EdgeCapture = nil
	handleProjectCaptures(noCap, httptest.NewRecorder(), req(http.MethodGet, "/", "", ""), uid, p, "")
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodGet, "/", "", ""), uid, p, "toggle")
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", "{bad", "application/json"), uid, p, "toggle")
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", `{"enabled":true}`, "application/json"), uid, p, "toggle")
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodGet, "/", "", ""), uid, p, "1/replay")
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", "", ""), uid, p, "bad/replay")
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", "", ""), uid, p, "999/replay")
	capRec := apiDeps.EdgeCapture.Record(edgeproxy.CapturedRequest{ProjectID: pid, Method: "GET", Path: "/"})
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", `{"target":"stable"}`, "application/json"), uid, p, string(rune('0'+capRec.ID))+"/replay")
	_ = database.SetCanaryTarget(pid, 1, "c", 16050, 20)
	apiDeps.Tunnels.Register("w11-proj", uid)
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodGet, "/", "", ""), uid, p, "")
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodDelete, "/", "", ""), uid, p, "")
	handleProjectCaptures(apiDeps, httptest.NewRecorder(), req(http.MethodPatch, "/", "", ""), uid, p, "")

	// --- configfile.go (all branches!) ---
	handleProjectConfig(apiDeps, httptest.NewRecorder(), req(http.MethodGet, "/", "", ""), uid, p)
	handleProjectConfig(apiDeps, httptest.NewRecorder(), req(http.MethodPut, "/", "{bad", "application/json"), uid, p)
	handleProjectConfig(apiDeps, httptest.NewRecorder(), req(http.MethodPut, "/", `{"raw":"[[redirects]]\nfrom = \"/a\"\nto = \"/b\"\nstatus = 301\n"}`, "application/json"), uid, p)
	handleProjectConfig(apiDeps, httptest.NewRecorder(), req(http.MethodPut, "/", "invalid === [toml", "text/plain"), uid, p)
	handleProjectConfig(apiDeps, httptest.NewRecorder(), req(http.MethodPut, "/", "   ", "text/plain"), uid, p)
	handleProjectConfig(apiDeps, httptest.NewRecorder(), req(http.MethodGet, "/", "", ""), uid, p)
	handleProjectConfig(apiDeps, httptest.NewRecorder(), req(http.MethodDelete, "/", "", ""), uid, p)

	// --- dbbranch.go (no pg + with pg all branches!) ---
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodGet, "/", "", ""), uid, p, "")
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", `{"name":"dev"}`, "application/json"), uid, p, "")
	_ = database.UpsertProjectService(db.ProjectService{ProjectID: pid, ServiceType: "postgres", ContainerID: "pg-w11", DBName: "app", Status: "running"}, "enc")
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodGet, "/", "", ""), uid, p, "")
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", "{bad", "application/json"), uid, p, "")
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", `{"name":"bad!name"}`, "application/json"), uid, p, "")
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", `{"name":"app"}`, "application/json"), uid, p, "")
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodPost, "/", `{"name":"feat_1"}`, "application/json"), uid, p, "")
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodDelete, "/", "", ""), uid, p, "")
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodDelete, "/", "", ""), uid, p, "feat_1")
	handleProjectDBBranches(apiDeps, httptest.NewRecorder(), req(http.MethodPatch, "/", "", ""), uid, p, "")

	// --- upload.go (scope deny, bad sub, quota, missing file, bad archive) ---
	readOnlyTok, _, _ := database.CreateAPIToken(uid, "ro", "read", time.Hour)
	upH := UploadHandler(UploadDeps{DB: database, DataDir: apiDeps.Cfg.DataDir, MaxUploadBytes: 1 << 20, MaxExtractedBytes: 1 << 20, MaxExtractFiles: 50, Deployer: apiDeps.Deployer})
	rRO := httptest.NewRequest(http.MethodPost, "/", nil)
	rRO.Header.Set("Authorization", "Bearer "+readOnlyTok)
	if w := httptest.NewRecorder(); func() int { upH.ServeHTTP(w, rRO); return w.Code }() != http.StatusForbidden {
		t.Fatal("expected 403 missing deploy scope")
	}
	makeUp := func(sub, fname, content string) *http.Request {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		_ = mw.WriteField("subdomain", sub)
		if fname != "" {
			fw, _ := mw.CreateFormFile("file", fname)
			_, _ = fw.Write([]byte(content))
		}
		_ = mw.Close()
		r := httptest.NewRequest(http.MethodPost, "/", &b)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		r.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
		r.Header.Set("Origin", "https://geohost.site")
		r.Host = "geohost.site"
		return r
	}
	upH.ServeHTTP(httptest.NewRecorder(), makeUp("bad!", "a.zip", "x"))
	upH.ServeHTTP(httptest.NewRecorder(), makeUp("w11-proj", "a.zip", "x"))
	upH.ServeHTTP(httptest.NewRecorder(), makeUp("w11-miss", "", ""))
	upH.ServeHTTP(httptest.NewRecorder(), makeUp("w11-badz", "a.zip", "not a zip"))
	// Legacy "site" field fallback
	var lb bytes.Buffer
	lmw := multipart.NewWriter(&lb)
	_ = lmw.WriteField("subdomain", "w11-legacy")
	lfw, _ := lmw.CreateFormFile("site", "site.zip")
	_, _ = lfw.Write([]byte("not a zip"))
	_ = lmw.Close()
	rl := httptest.NewRequest(http.MethodPost, "/", &lb)
	rl.Header.Set("Content-Type", lmw.FormDataContentType())
	rl.AddCookie(&http.Cookie{Name: "geohost_session", Value: uTok})
	rl.Header.Set("Origin", "https://geohost.site")
	rl.Host = "geohost.site"
	upH.ServeHTTP(httptest.NewRecorder(), rl)

	// --- auth_google.go finishGoogleLogin (missing email, unverified, valid, closed DB) ---
	w1 := httptest.NewRecorder()
	finishGoogleLogin(w1, database, map[string]any{}, "sub-1")
	if w1.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 missing email, got %d", w1.Code)
	}
	w2 := httptest.NewRecorder()
	finishGoogleLogin(w2, database, map[string]any{"email": "g@example.com", "email_verified": false}, "sub-2")
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unverified, got %d", w2.Code)
	}
	w3 := httptest.NewRecorder()
	finishGoogleLogin(w3, database, map[string]any{"email": "gok@example.com", "email_verified": true, "name": "G"}, "sub-3")
	if w3.Code != http.StatusOK {
		t.Fatalf("expected 200 google login, got %d", w3.Code)
	}
	closedDB, _ := db.Open(filepath.Join(t.TempDir(), "gc.db"))
	_ = closedDB.Close()
	w4 := httptest.NewRecorder()
	finishGoogleLogin(w4, closedDB, map[string]any{"email": "g2@example.com", "email_verified": true}, "sub-4")
	if w4.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 closed db, got %d", w4.Code)
	}
}

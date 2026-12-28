package handlers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"geohost/internal/config"
	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
)

func TestPprofPromoteAndRedeployValidationBranches(t *testing.T) {
	// AdminPprofHandler switch branches (fast non-blocking endpoints)
	h := AdminPprofHandler()
	for _, path := range []string{"/admin/debug/pprof/cmdline", "/admin/debug/pprof/symbol", "/admin/debug/pprof/"} {
		rr := httptest.NewRecorder()
		h(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("pprof %s: %d", path, rr.Code)
		}
	}

	// Promote route validation + redeploy no_cache validation via ProjectRouterHandler
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("w"), 32))
	uid, _ := d.CreatePasswordUser("pro@example.com", "password123", "Pro")
	pid, _ := d.CreatePendingProject("promote-val-app", &uid, 100, "")
	tok, _ := d.CreateSession(uid, time.Hour)
	deps := APIv1Deps{DB: d, Box: box, Cfg: &config.Config{PublicURL: "https://geohost.site"}}
	router := RequireAPIAuth(d, "deploy", ProjectRouterHandler(deps))

	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
		rr := httptest.NewRecorder()
		router(rr, r)
		return rr
	}
	base := "/api/v1/projects/" + strconv.FormatInt(pid, 10)
	if rr := call(http.MethodGet, base+"/promote", ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("promote GET: %d", rr.Code)
	}
	if rr := call(http.MethodPost, base+"/promote", `{"deployment_id":0}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("promote bad id: %d", rr.Code)
	}
	if rr := call(http.MethodGet, base+"/redeploy", ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("redeploy GET: %d", rr.Code)
	}
	if rr := call(http.MethodPost, base+"/redeploy", `{"no_cache":true}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("redeploy no repo: %d", rr.Code)
	}
	if rr := call(http.MethodGet, base+"/nonexistent-sub", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("unknown subroute: %d", rr.Code)
	}
}

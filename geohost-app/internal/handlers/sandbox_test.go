package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gecrypto "geohost/internal/crypto"
	"geohost/internal/db"
	"geohost/internal/scanner"
)

func TestSandboxCreateClaimAndReap(t *testing.T) {
	dir := t.TempDir()
	d, err := db.Open(filepath.Join(dir, "sb.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	box, _ := gecrypto.NewSecretBox(bytes.Repeat([]byte("q"), 32))
	sc := scanner.NewSafetyScanner()

	createH := SandboxCreateHandler(d, box, dir, "geohost.site", "https://geohost.site", sc)
	// Method & validation guards
	rrM := httptest.NewRecorder()
	createH(rrM, httptest.NewRequest(http.MethodGet, "/api/v1/sandbox", nil))
	if rrM.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rrM.Code)
	}
	rrEmpty := httptest.NewRecorder()
	createH(rrEmpty, httptest.NewRequest(http.MethodPost, "/api/v1/sandbox", strings.NewReader(`{"html":"  "}`)))
	if rrEmpty.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 empty html, got %d", rrEmpty.Code)
	}

	// Create valid sandbox
	rr := httptest.NewRecorder()
	createH(rr, httptest.NewRequest(http.MethodPost, "/api/v1/sandbox", strings.NewReader(`{"html":"<h1>Hi</h1>"}`)))
	if rr.Code != http.StatusCreated {
		t.Fatalf("sandbox create failed: %d %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		ProjectID  int64  `json:"project_id"`
		Subdomain  string `json:"subdomain"`
		ClaimToken string `json:"claim_token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if resp.ProjectID <= 0 || resp.ClaimToken == "" {
		t.Fatalf("unexpected sandbox response: %+v", resp)
	}

	// Claim requires auth
	claimH := RequireAuth(d, SandboxClaimHandler(d, box))
	rrUnauth := httptest.NewRecorder()
	claimH(rrUnauth, httptest.NewRequest(http.MethodPost, "/api/v1/sandbox/claim", strings.NewReader(`{"claim_token":"`+resp.ClaimToken+`"}`)))
	if rrUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth claim, got %d", rrUnauth.Code)
	}

	// Claim succeeds once, conflicts second time
	uid, _ := d.CreatePasswordUser("owner@example.com", "password123", "Owner")
	tok, _ := d.CreateSession(uid, time.Hour)
	reqClaim := httptest.NewRequest(http.MethodPost, "/api/v1/sandbox/claim", strings.NewReader(`{"claim_token":"`+resp.ClaimToken+`"}`))
	reqClaim.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	rrC := httptest.NewRecorder()
	claimH(rrC, reqClaim)
	if rrC.Code != http.StatusOK {
		t.Fatalf("claim failed: %d %s", rrC.Code, rrC.Body.String())
	}
	reqClaim2 := httptest.NewRequest(http.MethodPost, "/api/v1/sandbox/claim", strings.NewReader(`{"claim_token":"`+resp.ClaimToken+`"}`))
	reqClaim2.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	rrC2 := httptest.NewRecorder()
	claimH(rrC2, reqClaim2)
	if rrC2.Code != http.StatusConflict {
		t.Fatalf("expected 409 second claim, got %d", rrC2.Code)
	}

	// Bad claim token
	reqBad := httptest.NewRequest(http.MethodPost, "/api/v1/sandbox/claim", strings.NewReader(`{"claim_token":"invalid"}`))
	reqBad.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	rrBad := httptest.NewRecorder()
	claimH(rrBad, reqBad)
	if rrBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 bad token, got %d", rrBad.Code)
	}

	// Reap expired anonymous sandbox
	pid2, _ := d.CreatePendingProject("sb-expired1", nil, 100, "")
	expDir := filepath.Join(dir, "approved", "2")
	_ = os.MkdirAll(expDir, 0o755)
	_, _ = d.Conn().Exec(`UPDATE projects SET is_sandbox=1, sandbox_expires_at=? WHERE id=?`, time.Now().UTC().Add(-time.Hour), pid2)
	if n := ReapExpiredSandboxes(d, dir); n != 1 {
		t.Fatalf("expected 1 reaped sandbox, got %d", n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	StartSandboxReaper(ctx, d, dir)
	cancel()
}

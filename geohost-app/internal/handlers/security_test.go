package handlers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"geohost/internal/alerts"
	"geohost/internal/backup"
	"geohost/internal/db"
	"geohost/internal/edgeproxy"
)

func TestWSOriginBlocksTenantSubdomains(t *testing.T) {
	cases := []struct {
		name   string
		host   string
		origin string
		want   bool
	}{
		{"exact control plane", "geohost.site", "https://geohost.site", true},
		{"tenant subdomain CSWSH blocked", "geohost.site", "https://evil.geohost.site", false},
		{"unrelated origin blocked", "geohost.site", "https://attacker.com", false},
		{"empty origin blocked", "geohost.site", "", false},
		{"javascript scheme blocked", "geohost.site", "javascript://geohost.site", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/1/workspace/ws", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if got := wsUpgrader.CheckOrigin(req); got != tc.want {
				t.Fatalf("CheckOrigin(%q, %q) = %v, want %v", tc.host, tc.origin, got, tc.want)
			}
		})
	}
}

func TestGoogleOAuthFailsClosedWhenUnconfigured(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer d.Close()

	h := GoogleLoginHandler(d, "")
	req := httptest.NewRequest(http.MethodPost, "/auth/google", bytes.NewBufferString(`{"credential":"fake"}`))
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when GOOGLE_CLIENT_ID empty, got %d", rec.Code)
	}
}

func TestRequireAdminEnforcesCSRF(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer d.Close()

	uRes, err := d.Conn().Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('admin@example.com', 'x', 1)`)
	if err != nil {
		t.Fatalf("seed admin: %v", err)
	}
	uid, _ := uRes.LastInsertId()
	tok, err := d.CreateSession(uid, time.Hour)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	called := false
	h := RequireAdmin(d, func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	badReq := httptest.NewRequest(http.MethodPost, "/admin/approve", nil)
	badReq.Host = "geohost.site"
	badReq.Header.Set("Origin", "https://evil.geohost.site")
	badReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	badRec := httptest.NewRecorder()
	h(badRec, badReq)
	if badRec.Code != http.StatusForbidden || called {
		t.Fatalf("expected 403 CSRF block, got code=%d called=%v", badRec.Code, called)
	}

	okReq := httptest.NewRequest(http.MethodPost, "/admin/approve", nil)
	okReq.Host = "geohost.site"
	okReq.Header.Set("Origin", "https://geohost.site")
	okReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	okRec := httptest.NewRecorder()
	h(okRec, okReq)
	if okRec.Code != http.StatusOK || !called {
		t.Fatalf("expected 200 for same-origin admin POST, got code=%d called=%v", okRec.Code, called)
	}
}

func TestReadOnlyAPITokenBlockedOnProjectMutations(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer d.Close()

	uRes, _ := d.Conn().Exec(`INSERT INTO users (email, password_hash, is_admin) VALUES ('u@example.com', 'x', 0)`)
	uid, _ := uRes.LastInsertId()
	pRes, _ := d.Conn().Exec(`INSERT INTO projects (owner_id, subdomain, status, is_public) VALUES (?, 'scopeapp', 'approved', 1)`, uid)
	pid, _ := pRes.LastInsertId()
	plainTok, _, err := d.CreateAPIToken(uid, "ro-tok", "read", 0)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	h := RequireAPIAuth(d, "read", ProjectRouterHandler(APIv1Deps{
		DB:          d,
		EdgeRouting: edgeproxy.NewRoutingStore(),
	}))

	// Safe GET metadata allowed
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+itoa64(pid), nil)
	getReq.Header.Set("Authorization", "Bearer "+plainTok)
	getRec := httptest.NewRecorder()
	h(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("expected read token GET allowed, got %d (%s)", getRec.Code, getRec.Body.String())
	}

	// DELETE / PATCH / workspace must be rejected with 403
	for _, tc := range []struct{ method, path string }{
		{http.MethodDelete, "/api/v1/projects/" + itoa64(pid)},
		{http.MethodPut, "/api/v1/projects/" + itoa64(pid) + "/config"},
		{http.MethodGet, "/api/v1/projects/" + itoa64(pid) + "/workspace/files"},
		{http.MethodGet, "/api/v1/projects/" + itoa64(pid) + "/captures"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+plainTok)
		rec := httptest.NewRecorder()
		h(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for read-only token on %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}
}

func TestAdminAlertsAndBackupsHandlers(t *testing.T) {
	eng := alerts.NewEngine("", "")
	rec := httptest.NewRecorder()
	AdminAlertsHandler(eng)(rec, httptest.NewRequest(http.MethodGet, "/admin/alerts", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on alerts snapshot, got %d", rec.Code)
	}

	bDeps := BackupDeps{BackupDir: t.TempDir(), BackupSecret: "secret-key-test"}
	bRec := httptest.NewRecorder()
	AdminBackupsListHandler(bDeps)(bRec, httptest.NewRequest(http.MethodGet, "/admin/backups", nil))
	if bRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on backups list, got %d", bRec.Code)
	}

	dRec := httptest.NewRecorder()
	AdminBackupDownloadHandler(bDeps)(dRec, httptest.NewRequest(http.MethodGet, "/admin/backups/download?name=../../etc/passwd", nil))
	if dRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal backup name, got %d", dRec.Code)
	}

	rRec := httptest.NewRecorder()
	AdminBackupReplicateHandler(BackupDeps{BackupDir: t.TempDir(), BackupSecret: "k", S3: backup.S3Config{}})(
		rRec, httptest.NewRequest(http.MethodPost, "/admin/backups/replicate", nil),
	)
	if rRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when S3 unconfigured, got %d", rRec.Code)
	}
}

func itoa64(v int64) string {
	return string(bytes.TrimSpace(func() []byte {
		if v == 0 {
			return []byte("0")
		}
		var b [20]byte
		i := len(b)
		for v > 0 {
			i--
			b[i] = byte('0' + v%10)
			v /= 10
		}
		return b[i:]
	}()))
}

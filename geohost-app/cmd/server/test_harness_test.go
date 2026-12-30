package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"geohost/internal/config"
)

type testEnv struct {
	t      *testing.T
	app    *App
	server *httptest.Server
	client *http.Client
	origin string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		ListenAddr:        "127.0.0.1:0",
		DBPath:            filepath.Join(dir, "geohost.db"),
		DataDir:           filepath.Join(dir, "data"),
		BaseDomain:        "geohost.test",
		PublicURL:         "https://geohost.test",
		EncryptionKey:     bytes.Repeat([]byte("e"), 32),
		AnalyticsSecret:   "test-analytics-secret-0123456789",
		MaxUploadBytes:    10 << 20,
		MaxExtractedBytes: 25 << 20,
		MaxExtractFiles:   500,
		EnableDocker:      false,
		BuildTimeout:      30 * time.Second,
	}
	app, err := NewApp(cfg, nil)
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	srv := httptest.NewTLSServer(app.Handler)
	cfg.PublicURL = srv.URL
	t.Setenv("GEOHOST_PUBLIC_URL", srv.URL)
	t.Setenv("GEOHOST_BACKUP_DIR", filepath.Join(dir, "backups"))

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	client := srv.Client()
	client.Jar = jar
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	env := &testEnv{
		t:      t,
		app:    app,
		server: srv,
		client: client,
		origin: srv.URL,
	}
	t.Cleanup(func() {
		srv.Close()
		app.Close()
	})
	return env
}

func (e *testEnv) doJSON(method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.server.URL+path, rdr)
	if err != nil {
		e.t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Origin", e.origin)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.Header.Get("X-Request-Id") == "" {
		e.t.Fatalf("missing X-Request-Id header on %s %s", method, path)
	}
	return resp, data
}

func (e *testEnv) createAdmin(email, password, name string) int64 {
	e.t.Helper()
	uid, err := e.app.DB.CreatePasswordUser(email, password, name)
	if err != nil {
		e.t.Fatalf("create admin user %s: %v", email, err)
	}
	if _, err := e.app.DB.Conn().Exec(`UPDATE users SET is_admin = 1 WHERE id = ?`, uid); err != nil {
		e.t.Fatalf("promote admin %s: %v", email, err)
	}
	return uid
}

func (e *testEnv) newClient() *http.Client {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := e.server.Client()
	c.Jar = jar
	return c
}

func mustJSONMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("invalid json %q: %v", string(raw), err)
	}
	return m
}

func contains(b []byte, sub string) bool {
	return strings.Contains(string(b), sub)
}

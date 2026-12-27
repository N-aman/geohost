package edgeproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestCaptureRedactsSecretsAndReplaysWithDiff(t *testing.T) {
	cs := NewCaptureStore()
	cs.SetEnabled(1, true)
	if !cs.IsEnabled(1) {
		t.Fatal("expected capture enabled")
	}

	rec := cs.Record(CapturedRequest{
		ProjectID:     1,
		Method:        "POST",
		Path:          "/api/login",
		Query:         "api_key=supersecret&page=2",
		Host:          "demo.geohost.site",
		Track:         "stable",
		ReqHeaders:    map[string]string{"authorization": "Bearer abc", "content-type": "application/json", "cookie": "sid=xyz"},
		ReqBody:       `{"email":"a@b.com","password":"hunter2","token":"tok_123"}`,
		ReqContentTyp: "application/json",
		Status:        500,
		LatencyMS:     42,
		RespHeaders:   map[string]string{"content-type": "application/json", "set-cookie": "a=b"},
		RespBody:      `{"error":"boom"}`,
	})

	if rec.ReqHeaders["authorization"] != "[REDACTED]" || rec.ReqHeaders["cookie"] != "[REDACTED]" || rec.RespHeaders["set-cookie"] != "[REDACTED]" {
		t.Fatalf("sensitive headers not redacted: %+v / %+v", rec.ReqHeaders, rec.RespHeaders)
	}
	if strings.Contains(rec.Query, "supersecret") || !strings.Contains(rec.Query, "page=2") {
		t.Fatalf("query redaction failed: %s", rec.Query)
	}
	if strings.Contains(rec.ReqBody, "hunter2") || strings.Contains(rec.ReqBody, "tok_123") || !strings.Contains(rec.ReqBody, "a@b.com") {
		t.Fatalf("JSON body redaction failed: %s", rec.ReqBody)
	}

	// Spin up fixed canary server returning 200 OK to prove real HTTP replay + diff
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-GeoHost-Replay") != "1" {
			t.Errorf("expected X-GeoHost-Replay header")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	diff, err := ReplayCapture(context.Background(), rec, ReplayOverride{Target: "canary"}, 0, port, nil)
	if err != nil {
		t.Fatalf("replay failed: %v", err)
	}
	if diff.OriginalStatus != 500 || diff.ReplayStatus != 200 || !diff.StatusChanged || diff.BodyIdentical {
		t.Fatalf("unexpected replay diff: %+v", diff)
	}
}

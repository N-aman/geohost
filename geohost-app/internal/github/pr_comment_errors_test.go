package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpsertPRCommentAndErrorPaths(t *testing.T) {
	mode := "create"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/issues/5/comments"):
			if mode == "patch" {
				_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 99, "body": "<!-- bot -->\nold"}})
			} else {
				_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 10, "body": "human comment"}})
			}
		case r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/issues/comments/99"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/issues/5/comments"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"boom"}`))
		}
	}))
	defer srv.Close()

	c := NewClient("cid", "csec", "https://geohost.site/cb")
	c.APIBaseURL = srv.URL
	c.OAuthTokenURL = srv.URL + "/tok"

	// Invalid args
	if err := c.UpsertPRComment(context.Background(), "tok", "bad", 5, "m", "b"); err == nil {
		t.Fatal("expected invalid args error")
	}
	// Create path
	if err := c.UpsertPRComment(context.Background(), "tok", "org/repo", 5, "<!-- bot -->", "hello"); err != nil {
		t.Fatalf("create PR comment failed: %v", err)
	}
	// Patch existing sticky comment path
	mode = "patch"
	if err := c.UpsertPRComment(context.Background(), "tok", "org/repo", 5, "<!-- bot -->", "updated"); err != nil {
		t.Fatalf("patch PR comment failed: %v", err)
	}
	// API 500 error path
	if err := c.ReportCommitStatus(context.Background(), "tok", "org/repo", "abc", "success", "ok", "https://geohost.site"); err == nil {
		t.Fatal("expected 500 error")
	}
	// FormatUserID
	if FormatUserID(42) != "42" {
		t.Fatal("unexpected FormatUserID")
	}
}

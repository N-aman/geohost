package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGitHubClientFullMocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.FormValue("code") == "bad" {
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code", "error_description": "expired"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "gho_test123"})
		case r.URL.Path == "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 99, "login": "octocat", "name": "Octo"})
		case r.URL.Path == "/user/emails":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"email": "sec@example.com", "primary": false, "verified": true},
				{"email": "octo@example.com", "primary": true, "verified": true},
			})
		case r.URL.Path == "/user/repos":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 1, "full_name": "octocat/hello", "name": "hello", "default_branch": "main"},
			})
		case r.URL.Path == "/repos/octocat/hello/branches":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "main"}, {"name": "dev"}})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octocat/hello/hooks":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 777})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octocat/hello/statuses/abc123":
			w.WriteHeader(http.StatusCreated)
		case r.URL.Path == "/repos/octocat/fail/branches":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := NewClient("cid", "csec", "https://geohost.site/auth/github/callback")
	c.APIBaseURL = srv.URL
	c.OAuthTokenURL = srv.URL + "/login/oauth/access_token"
	ctx := context.Background()

	if u := c.AuthorizeURL("state123"); !strings.Contains(u, "state=state123") || !strings.Contains(u, "client_id=cid") {
		t.Fatalf("unexpected AuthorizeURL: %s", u)
	}
	tok, err := c.ExchangeCode(ctx, "good")
	if err != nil || tok != "gho_test123" {
		t.Fatalf("ExchangeCode good failed: tok=%q err=%v", tok, err)
	}
	if _, err := c.ExchangeCode(ctx, "bad"); err == nil {
		t.Fatalf("expected ExchangeCode bad error")
	}
	prof, err := c.GetUser(ctx, tok)
	if err != nil || prof.Email != "octo@example.com" || prof.Login != "octocat" {
		t.Fatalf("unexpected GetUser: %+v err=%v", prof, err)
	}
	repos, err := c.ListRepos(ctx, tok)
	if err != nil || len(repos) != 1 || repos[0].FullName != "octocat/hello" {
		t.Fatalf("unexpected ListRepos: %+v err=%v", repos, err)
	}
	branches, err := c.ListBranches(ctx, tok, "octocat/hello")
	if err != nil || len(branches) != 2 {
		t.Fatalf("unexpected ListBranches: %+v err=%v", branches, err)
	}
	if _, err := c.ListBranches(ctx, tok, "invalid"); err == nil {
		t.Fatalf("expected invalid full_name rejected")
	}
	if _, err := c.ListBranches(ctx, tok, "octocat/fail"); err == nil {
		t.Fatalf("expected 404 error returned")
	}
	hookID, err := c.CreateWebhook(ctx, tok, "octocat/hello", "https://geohost.site/webhooks/github/1", "sec")
	if err != nil || hookID != 777 {
		t.Fatalf("unexpected CreateWebhook: id=%d err=%v", hookID, err)
	}
	if _, err := c.CreateWebhook(ctx, tok, "bad", "https://x", "s"); err == nil {
		t.Fatalf("expected invalid webhook repo rejected")
	}
	if err := c.ReportCommitStatus(ctx, tok, "octocat/hello", "abc123", "success", strings.Repeat("a", 200), "https://geohost.site"); err != nil {
		t.Fatalf("ReportCommitStatus failed: %v", err)
	}
	if err := c.ReportCommitStatus(ctx, "", "octocat/hello", "abc", "success", "d", "u"); err != nil {
		t.Fatalf("expected empty token noop")
	}
}

package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListReposAndDefaultURLs(t *testing.T) {
	cDefault := NewClient("id", "sec", "https://cb")
	if cDefault.baseURL() == "" || cDefault.tokenURL() == "" {
		t.Fatal("expected non-empty default GitHub URLs")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`null`))
	}))
	defer srv.Close()

	c := NewClient("id", "sec", "https://cb")
	c.APIBaseURL = srv.URL
	repos, err := c.ListRepos(context.Background(), "tok")
	if err != nil || repos == nil || len(repos) != 0 {
		t.Fatalf("expected empty non-nil slice for null JSON, got %#v err=%v", repos, err)
	}
}

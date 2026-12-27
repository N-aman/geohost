// Package github implements GitHub OAuth integration, repository/branch
// discovery, webhook management, constant-time HMAC-SHA256 webhook signature
// verification, and commit status reporting.
package github

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	apiBaseURL   = "https://api.github.com"
	oauthAuthURL = "https://github.com/login/oauth/authorize"
	oauthTokURL  = "https://github.com/login/oauth/access_token"
)

type Client struct {
	ClientID      string
	ClientSecret  string
	RedirectURL   string
	APIBaseURL    string // optional override for tests (defaults to https://api.github.com)
	OAuthTokenURL string // optional override for tests (defaults to https://github.com/login/oauth/access_token)
	HTTP          *http.Client
}

func (c *Client) baseURL() string {
	if c != nil && c.APIBaseURL != "" {
		return strings.TrimRight(c.APIBaseURL, "/")
	}
	return apiBaseURL
}

func (c *Client) tokenURL() string {
	if c != nil && c.OAuthTokenURL != "" {
		return c.OAuthTokenURL
	}
	return oauthTokURL
}

func NewClient(clientID, clientSecret, redirectURL string) *Client {
	return &Client{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  redirectURL,
		HTTP:         &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) Configured() bool {
	return c != nil && c.ClientID != "" && c.ClientSecret != ""
}

// AuthorizeURL builds the GitHub OAuth authorization URL with CSRF state.
func (c *Client) AuthorizeURL(state string) string {
	v := url.Values{}
	v.Set("client_id", c.ClientID)
	v.Set("redirect_uri", c.RedirectURL)
	v.Set("scope", "read:user user:email repo admin:repo_hook")
	v.Set("state", state)
	return oauthAuthURL + "?" + v.Encode()
}

// ExchangeCode swaps an OAuth authorization code for an access token.
func (c *Client) ExchangeCode(ctx context.Context, code string) (string, error) {
	form := url.Values{}
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.ClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", c.RedirectURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var payload struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", fmt.Errorf("decoding GitHub token response: %w", err)
	}
	if payload.Error != "" || payload.AccessToken == "" {
		return "", fmt.Errorf("GitHub OAuth error: %s %s", payload.Error, payload.ErrorDesc)
	}
	return payload.AccessToken, nil
}

type UserProfile struct {
	ID       int64  `json:"id"`
	Login    string `json:"login"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	Avatar   string `json:"avatar_url"`
}

func (c *Client) GetUser(ctx context.Context, token string) (*UserProfile, error) {
	var u UserProfile
	if err := c.doAPI(ctx, token, http.MethodGet, "/user", nil, &u); err != nil {
		return nil, err
	}
	if u.Email == "" {
		var emails []struct {
			Email    string `json:"email"`
			Primary  bool   `json:"primary"`
			Verified bool   `json:"verified"`
		}
		if err := c.doAPI(ctx, token, http.MethodGet, "/user/emails", nil, &emails); err == nil {
			for _, e := range emails {
				if e.Primary && e.Verified {
					u.Email = e.Email
					break
				}
			}
		}
	}
	return &u, nil
}

type Repo struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	Name          string `json:"name"`
	Private       bool   `json:"private"`
	CloneURL      string `json:"clone_url"`
	DefaultBranch string `json:"default_branch"`
	Description   string `json:"description"`
	Language      string `json:"language"`
	UpdatedAt     string `json:"updated_at"`
}

func (c *Client) ListRepos(ctx context.Context, token string) ([]Repo, error) {
	var repos []Repo
	if err := c.doAPI(ctx, token, http.MethodGet, "/user/repos?sort=updated&per_page=100&affiliation=owner,collaborator,organization_member", nil, &repos); err != nil {
		return nil, err
	}
	if repos == nil {
		repos = []Repo{}
	}
	return repos, nil
}

type Branch struct {
	Name string `json:"name"`
}

func (c *Client) ListBranches(ctx context.Context, token, fullName string) ([]Branch, error) {
	parts := strings.Split(fullName, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, fmt.Errorf("invalid repo full_name %q", fullName)
	}
	var branches []Branch
	path := fmt.Sprintf("/repos/%s/%s/branches?per_page=100", url.PathEscape(parts[0]), url.PathEscape(parts[1]))
	if err := c.doAPI(ctx, token, http.MethodGet, path, nil, &branches); err != nil {
		return nil, err
	}
	if branches == nil {
		branches = []Branch{}
	}
	return branches, nil
}

// CreateWebhook registers a push webhook on the given repository.
func (c *Client) CreateWebhook(ctx context.Context, token, fullName, webhookURL, secret string) (int64, error) {
	parts := strings.Split(fullName, "/")
	if len(parts) != 2 {
		return 0, fmt.Errorf("invalid repo full_name %q", fullName)
	}
	body := map[string]any{
		"name":   "web",
		"active": true,
		"events": []string{"push"},
		"config": map[string]string{
			"url":          webhookURL,
			"content_type": "json",
			"secret":       secret,
			"insecure_ssl": "0",
		},
	}
	var resp struct {
		ID int64 `json:"id"`
	}
	path := fmt.Sprintf("/repos/%s/%s/hooks", url.PathEscape(parts[0]), url.PathEscape(parts[1]))
	if err := c.doAPI(ctx, token, http.MethodPost, path, body, &resp); err != nil {
		return 0, err
	}
	return resp.ID, nil
}

// ReportCommitStatus updates GitHub commit check status (pending, success, failure, error).
func (c *Client) ReportCommitStatus(ctx context.Context, token, fullName, sha, state, desc, targetURL string) error {
	if token == "" || fullName == "" || sha == "" {
		return nil
	}
	parts := strings.Split(fullName, "/")
	if len(parts) != 2 {
		return fmt.Errorf("invalid repo full_name")
	}
	if len(desc) > 140 {
		desc = desc[:140]
	}
	body := map[string]string{
		"state":       state,
		"description": desc,
		"context":     "geohost/deploy",
		"target_url":  targetURL,
	}
	path := fmt.Sprintf("/repos/%s/%s/statuses/%s", url.PathEscape(parts[0]), url.PathEscape(parts[1]), url.PathEscape(sha))
	return c.doAPI(ctx, token, http.MethodPost, path, body, nil)
}

func (c *Client) doAPI(ctx context.Context, token, method, path string, body any, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL()+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "GeoHost-PaaS/3.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("GitHub API %s %s returned %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	if out != nil && len(respBody) > 0 {
		return json.Unmarshal(respBody, out)
	}
	return nil
}

// VerifyWebhookSignature validates GitHub's X-Hub-Signature-256 header using
// constant-time HMAC-SHA256 comparison to prevent timing attacks and spoofing.
func VerifyWebhookSignature(secret string, body []byte, sigHeader string) bool {
	if secret == "" || !strings.HasPrefix(sigHeader, "sha256=") {
		return false
	}
	sigHex := strings.TrimPrefix(sigHeader, "sha256=")
	sigBytes, err := hex.DecodeString(sigHex)
	if err != nil || len(sigBytes) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := mac.Sum(nil)
	return hmac.Equal(expected, sigBytes)
}

// UpsertPRComment creates or updates a single sticky bot comment on a GitHub PR
// matched by marker (e.g. "<!-- geohost-preview-bot -->"), keeping PR threads clean.
func (c *Client) UpsertPRComment(ctx context.Context, token, fullName string, prNumber int, marker, body string) error {
	parts := strings.Split(fullName, "/")
	if len(parts) != 2 || prNumber <= 0 || token == "" {
		return fmt.Errorf("invalid PR comment arguments")
	}
	if marker != "" && !strings.Contains(body, marker) {
		body = marker + "\n" + body
	}
	owner := url.PathEscape(parts[0])
	repo := url.PathEscape(parts[1])
	listPath := fmt.Sprintf("/repos/%s/%s/issues/%d/comments?per_page=50", owner, repo, prNumber)
	var comments []struct {
		ID   int64  `json:"id"`
		Body string `json:"body"`
	}
	if err := c.doAPI(ctx, token, http.MethodGet, listPath, nil, &comments); err == nil && marker != "" {
		for _, cm := range comments {
			if strings.Contains(cm.Body, marker) {
				patchPath := fmt.Sprintf("/repos/%s/%s/issues/comments/%d", owner, repo, cm.ID)
				return c.doAPI(ctx, token, http.MethodPatch, patchPath, map[string]string{"body": body}, nil)
			}
		}
	}
	postPath := fmt.Sprintf("/repos/%s/%s/issues/%d/comments", owner, repo, prNumber)
	return c.doAPI(ctx, token, http.MethodPost, postPath, map[string]string{"body": body}, nil)
}

func FormatUserID(id int64) string {
	return strconv.FormatInt(id, 10)
}

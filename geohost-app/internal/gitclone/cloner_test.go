package gitclone

import (
	"encoding/base64"
	"net"
	"strings"
	"testing"
)

func TestValidateGitURL(t *testing.T) {
	cases := []struct {
		url    string
		wantOK bool
	}{
		{"https://github.com/owner/repo.git", true},
		{"https://gitlab.com/org/site", true},
		{"ext::sh -c id%foo", false},
		{"file:///etc/passwd", false},
		{"git://github.com/owner/repo.git", false},
		{"ssh://git@github.com/owner/repo.git", false},
		{"http://github.com/owner/repo.git", false},
		{"https://user:pass@github.com/owner/repo.git", false},
		{"https://127.0.0.1/repo.git", false},
		{"https://169.254.169.254/latest/meta-data/", false},
		{"https://localhost/repo.git", false},
		{"https://github.com:8443/owner/repo.git", false},
		{"--upload-pack=evil", false},
		{"https://10.0.0.1/internal/repo.git", false},
		{"https://192.168.1.1/repo.git", false},
	}

	for _, c := range cases {
		_, err := ValidateGitURL(c.url)
		if (err == nil) != c.wantOK {
			t.Errorf("ValidateGitURL(%q) err=%v, wantOK=%v", c.url, err, c.wantOK)
		}
	}
}

func TestValidateBranch(t *testing.T) {
	cases := []struct {
		branch string
		wantOK bool
	}{
		{"main", true},
		{"feature/auth-v2", true},
		{"release-1.0.3", true},
		{"--exec=bad", false},
		{"../evil", false},
		{"bad branch", false},
		{"", false},
	}
	for _, c := range cases {
		err := ValidateBranch(c.branch)
		if (err == nil) != c.wantOK {
			t.Errorf("ValidateBranch(%q) err=%v, wantOK=%v", c.branch, err, c.wantOK)
		}
	}
}

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{"127.0.0.1", "10.1.2.3", "172.16.0.5", "192.168.1.10", "169.254.169.254", "::1", "fe80::1", "fc00::1", "0.0.0.0"}
	for _, ipStr := range blocked {
		if !IsBlockedIP(net.ParseIP(ipStr)) {
			t.Errorf("expected %s to be blocked", ipStr)
		}
	}
	allowed := []string{"140.82.121.4", "1.1.1.1", "8.8.8.8"}
	for _, ipStr := range allowed {
		if IsBlockedIP(net.ParseIP(ipStr)) {
			t.Errorf("expected %s to be allowed", ipStr)
		}
	}
}

func TestGitHubBasicAuthHeader(t *testing.T) {
	hdr := GitHubBasicAuthHeader("gho_testtoken123")
	if !strings.HasPrefix(hdr, "Authorization: Basic ") {
		t.Fatalf("expected Basic auth header for Git smart HTTP, got %q", hdr)
	}
	b64 := strings.TrimPrefix(hdr, "Authorization: Basic ")
	dec, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || string(dec) != "x-access-token:gho_testtoken123" {
		t.Fatalf("unexpected decoded credentials: %q err=%v", string(dec), err)
	}
}

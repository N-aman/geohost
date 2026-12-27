// Package gitclone performs hardened, SSRF-proof and RCE-proof shallow clones
// of HTTPS Git repositories for multi-tenant deployments.
package gitclone

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	branchPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/\-]{0,127}$`)
	// blockedCIDRs denies all non-public IP ranges to prevent SSRF against
	// localhost services, RFC1918 networks, link-local, and cloud IMDS.
	blockedCIDRs []*net.IPNet
)

func init() {
	cidrs := []string{
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"192.168.0.0/16",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"224.0.0.0/4",
		"240.0.0.0/4",
		"::/128",
		"::1/128",
		"fc00::/7",
		"fe80::/10",
		"ff00::/8",
	}
	for _, c := range cidrs {
		_, ipNet, err := net.ParseCIDR(c)
		if err == nil {
			blockedCIDRs = append(blockedCIDRs, ipNet)
		}
	}
}

// ValidateGitURL enforces strict HTTPS-only Git URLs with no embedded
// credentials, no dangerous schemes (ext::, file::, git://, ssh://), and no
// leading option characters.
func ValidateGitURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("repository URL is required")
	}
	if strings.HasPrefix(trimmed, "-") {
		return nil, fmt.Errorf("invalid repository URL")
	}
	if strings.ContainsAny(trimmed, "\r\n\t \x00") {
		return nil, fmt.Errorf("repository URL contains invalid whitespace or control characters")
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid URL syntax: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("only https:// repository URLs are allowed (got %q)", u.Scheme)
	}
	if u.User != nil {
		return nil, fmt.Errorf("embedded credentials in repository URL are not allowed")
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("repository URL must include a hostname")
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") || strings.HasSuffix(lowerHost, ".internal") {
		return nil, fmt.Errorf("repository host %q is forbidden", host)
	}
	if ip := net.ParseIP(host); ip != nil && IsBlockedIP(ip) {
		return nil, fmt.Errorf("repository IP %s is in a blocked private/internal range", ip.String())
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("only standard HTTPS port 443 is allowed (got %q)", port)
	}
	if u.Path == "" || u.Path == "/" {
		return nil, fmt.Errorf("repository URL must include a repository path")
	}
	return u, nil
}

// ValidateBranch enforces safe Git branch names and rejects flag injection and traversal.
func ValidateBranch(branch string) error {
	b := strings.TrimSpace(branch)
	if b == "" {
		return fmt.Errorf("branch name is required")
	}
	if strings.Contains(b, "..") || strings.HasPrefix(b, "-") || strings.HasSuffix(b, "/") || strings.Contains(b, "//") || strings.Contains(b, "\\") {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	if !branchPattern.MatchString(b) {
		return fmt.Errorf("invalid branch name %q", branch)
	}
	return nil
}

// IsBlockedIP reports whether ip falls into loopback, private, link-local,
// multicast, reserved, or cloud metadata address space.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return true
	}
	for _, n := range blockedCIDRs {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// VerifyPublicHost resolves host via DNS and rejects any record pointing to a
// blocked internal/private IP (mitigating DNS-based SSRF).
func VerifyPublicHost(ctx context.Context, host string) error {
	if ip := net.ParseIP(host); ip != nil {
		if IsBlockedIP(ip) {
			return fmt.Errorf("blocked target IP %s", ip.String())
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("DNS lookup failed for %q: %w", host, err)
	}
	if len(ips) == 0 {
		return fmt.Errorf("no DNS records found for %q", host)
	}
	for _, addr := range ips {
		if IsBlockedIP(addr.IP) {
			return fmt.Errorf("host %q resolves to blocked internal IP %s", host, addr.IP.String())
		}
	}
	return nil
}

// CloneResult summarizes a completed safe clone.
type CloneResult struct {
	CommitSHA string
	CommitMsg string
	TotalSize int64
	FileCount int
}

// Options configures a hardened git clone.
type Options struct {
	RepoURL      string
	Branch       string
	DestDir      string
	AuthToken    string // Optional GitHub OAuth token (passed via GIT_ASKPASS-free header, never logged or saved)
	MaxBytes     int64
	Timeout      time.Duration
	SkipDNSCheck bool // Unit tests only
}

// GitAvailable returns true if the git binary is installed.
func GitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// GitHubBasicAuthHeader builds the HTTP Basic header value required by
// GitHub's HTTPS Git smart protocol for OAuth/App tokens ("x-access-token:<token>").
func GitHubBasicAuthHeader(token string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	return "Authorization: Basic " + encoded
}

// Clone performs a shallow, hardened clone of RepoURL into DestDir and strips .git/.
func Clone(ctx context.Context, opts Options) (*CloneResult, error) {
	parsed, err := ValidateGitURL(opts.RepoURL)
	if err != nil {
		return nil, err
	}
	branch := strings.TrimSpace(opts.Branch)
	if branch == "" {
		branch = "main"
	}
	if err := ValidateBranch(branch); err != nil {
		return nil, err
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 60 * time.Second
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = 200 * 1024 * 1024
	}

	cctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	if !opts.SkipDNSCheck {
		if err := VerifyPublicHost(cctx, parsed.Hostname()); err != nil {
			return nil, fmt.Errorf("SSRF check rejected host: %w", err)
		}
	}

	if err := os.MkdirAll(opts.DestDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating clone destination: %w", err)
	}

	// Build hardened git command with all dangerous protocols/hooks/symlinks disabled.
	args := []string{
		"-c", "protocol.allow=never",
		"-c", "protocol.https.allow=always",
		"-c", "protocol.ext.allow=never",
		"-c", "protocol.file.allow=never",
		"-c", "protocol.git.allow=never",
		"-c", "protocol.ssh.allow=never",
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.symlinks=false",
		"-c", "core.fsmonitor=false",
		"-c", "transfer.fsckObjects=true",
		"-c", "advice.detachedHead=false",
	}

	// If an authenticated GitHub token is provided, inject it via HTTP header
	// (only for github.com so tokens are never sent to arbitrary hosts).
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"GIT_ALLOW_PROTOCOL=https",
		"GIT_TERMINAL_PROMPT=0",
		"HOME=" + os.TempDir(),
	}
	var authHeaderVal string
	if opts.AuthToken != "" && strings.EqualFold(parsed.Hostname(), "github.com") {
		authHeaderVal = GitHubBasicAuthHeader(opts.AuthToken)
		env = append(env, "GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.https://github.com/.extraheader",
			"GIT_CONFIG_VALUE_0="+authHeaderVal)
	}

	args = append(args,
		"clone",
		"--depth=1",
		"--single-branch",
		"--no-tags",
		"--branch", branch,
		"--",
		parsed.String(),
		opts.DestDir,
	)

	var stderr bytes.Buffer
	cmd := exec.CommandContext(cctx, "git", args...)
	cmd.Env = env
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// Redact any accidental token echo
		msg := strings.TrimSpace(stderr.String())
		if opts.AuthToken != "" {
			msg = strings.ReplaceAll(msg, opts.AuthToken, "[REDACTED]")
		}
		if authHeaderVal != "" {
			msg = strings.ReplaceAll(msg, authHeaderVal, "[REDACTED]")
		}
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return nil, fmt.Errorf("git clone failed: %s (%w)", msg, err)
	}

	return finalizeClonedRepo(cctx, opts.DestDir, opts.MaxBytes)
}

func finalizeClonedRepo(ctx context.Context, destDir string, maxBytes int64) (*CloneResult, error) {
	// Extract commit SHA & subject before removing .git
	sha, msg := readHeadCommit(ctx, destDir)

	// Always strip .git directory so hooks, objects, or config can never persist
	_ = os.RemoveAll(filepath.Join(destDir, ".git"))

	// Enforce total size cap and remove any symlinks defensively
	res := &CloneResult{
		CommitSHA: sha,
		CommitMsg: msg,
	}
	err := filepath.WalkDir(destDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("cloned repository contains symbolic link %q, rejected", path)
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		res.TotalSize += info.Size()
		res.FileCount++
		if res.TotalSize > maxBytes {
			return fmt.Errorf("cloned repository exceeds size cap of %d bytes", maxBytes)
		}
		return nil
	})
	if err != nil {
		_ = os.RemoveAll(destDir)
		return nil, err
	}

	return res, nil
}

func readHeadCommit(ctx context.Context, dir string) (sha, subject string) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "log", "-1", "--format=%H%n%s").Output()
	if err != nil {
		return "", ""
	}
	lines := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)
	if len(lines) >= 1 {
		sha = strings.TrimSpace(lines[0])
		if len(sha) > 12 {
			sha = sha[:12]
		}
	}
	if len(lines) >= 2 {
		subject = strings.TrimSpace(lines[1])
		if len(subject) > 140 {
			subject = subject[:140]
		}
	}
	return sha, subject
}

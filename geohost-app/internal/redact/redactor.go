// Package redact strips sensitive secret values (decrypted project env vars
// and common credential token prefixes) from build logs, runtime logs, and
// error messages before they are buffered, persisted, or streamed via SSE.
package redact

import (
	"regexp"
	"sort"
	"strings"
)

var patternRules = []struct {
	rx   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`gh_live_[A-Za-z0-9_]{16,}`), "[REDACTED:GEOHOST_TOKEN]"},
	{regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{20,}`), "[REDACTED:GITHUB_TOKEN]"},
	{regexp.MustCompile(`AKIA[0-9A-Z]{16}`), "[REDACTED:AWS_KEY]"},
	{regexp.MustCompile(`sk-[A-Za-z0-9_\-]{20,}`), "[REDACTED:API_KEY]"},
	{regexp.MustCompile(`AIza[0-9A-Za-z\-_]{35}`), "[REDACTED:GOOGLE_KEY]"},
	{regexp.MustCompile(`(?i)(postgres(?:ql)?|mysql|redis|mongodb)://[^:\s]+:[^@\s]+@`), "$1://[REDACTED]:[REDACTED]@"},
}

type secretEntry struct {
	key string
	val string
}

// Redactor deterministically masks exact secret values and known token formats.
type Redactor struct {
	entries []secretEntry
}

// New creates a Redactor from project env vars (values shorter than 4 chars are
// skipped to avoid corrupting ordinary log text).
func New(env map[string]string) *Redactor {
	var entries []secretEntry
	for k, v := range env {
		trimmed := strings.TrimSpace(v)
		if len(trimmed) < 4 {
			continue
		}
		entries = append(entries, secretEntry{key: k, val: trimmed})
	}
	// Replace longer secrets first so partial substrings never leak tails.
	sort.Slice(entries, func(i, j int) bool {
		return len(entries[i].val) > len(entries[j].val)
	})
	return &Redactor{entries: entries}
}

// Apply returns s with all configured secrets and known credential formats redacted.
func (r *Redactor) Apply(s string) string {
	if s == "" {
		return s
	}
	out := s
	if r != nil {
		for _, e := range r.entries {
			if strings.Contains(out, e.val) {
				out = strings.ReplaceAll(out, e.val, "[REDACTED:"+e.key+"]")
			}
		}
	}
	for _, rule := range patternRules {
		out = rule.rx.ReplaceAllString(out, rule.repl)
	}
	return out
}

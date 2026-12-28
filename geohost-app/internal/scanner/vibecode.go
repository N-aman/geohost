package scanner

import (
	"regexp"
	"strings"
)

// VibeFinding reports a common security mistake frequently introduced by AI app builders
// (Lovable, Bolt, v0, Cursor) before shipping to production.
type VibeFinding struct {
	RuleID      string `json:"rule_id"`
	Severity    string `json:"severity"` // high | medium | info
	File        string `json:"file"`
	Message     string `json:"message"`
	Remediation string `json:"remediation"`
}

var (
	rePublicSecretKey = regexp.MustCompile(`(?i)\b(NEXT_PUBLIC_|VITE_|REACT_APP_)[A-Z0-9_]*(SECRET|PRIVATE|SERVICE_ROLE|DATABASE_URL|API_SECRET|STRIPE_SECRET)[A-Z0-9_]*\b`)
	reOpenCORS        = regexp.MustCompile(`(?i)(Access-Control-Allow-Origin['":\s]+\*|origin\s*:\s*['"]\*['"]|cors\(\s*\))`)
	reSQLConcat       = regexp.MustCompile(`(?i)(SELECT|DELETE|UPDATE|INSERT)\s+.*(\$\{|\+\s*req\.|\+\s*params\.)`)
	reDangerInnerHTML = regexp.MustCompile(`dangerouslySetInnerHTML`)
)

// AuditVibeCode scans source file contents (path -> body) for classic AI-generated
// production footguns and returns actionable findings with fix hints.
func AuditVibeCode(files map[string]string) []VibeFinding {
	var out []VibeFinding
	for path, body := range files {
		low := strings.ToLower(path)
		if strings.Contains(low, "node_modules/") || strings.HasSuffix(low, ".lock") || strings.HasSuffix(low, ".md") {
			continue
		}
		if m := rePublicSecretKey.FindString(body); m != "" {
			out = append(out, VibeFinding{
				RuleID:      "public_secret_prefix",
				Severity:    "high",
				File:        path,
				Message:     "Client-exposed env prefix used for sensitive key: " + m,
				Remediation: "Remove NEXT_PUBLIC_/VITE_ prefix, move the call to a server route, and set GeoHost env scope to runtime.",
			})
		}
		if reOpenCORS.MatchString(body) {
			out = append(out, VibeFinding{
				RuleID:      "wildcard_cors",
				Severity:    "medium",
				File:        path,
				Message:     "Permissive wildcard CORS (*) detected",
				Remediation: "Restrict CORS origin to your exact production domain(s) instead of '*'.",
			})
		}
		if reSQLConcat.MatchString(body) {
			out = append(out, VibeFinding{
				RuleID:      "sql_string_interpolation",
				Severity:    "high",
				File:        path,
				Message:     "Potential SQL injection via string concatenation/template literal",
				Remediation: "Use parameterized queries (? / $1) instead of string interpolation.",
			})
		}
		if reDangerInnerHTML.MatchString(body) {
			out = append(out, VibeFinding{
				RuleID:      "dangerously_set_inner_html",
				Severity:    "medium",
				File:        path,
				Message:     "dangerouslySetInnerHTML can introduce XSS if fed untrusted data",
				Remediation: "Sanitize HTML with DOMPurify or render safe JSX text nodes.",
			})
		}
	}
	return out
}

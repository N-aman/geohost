package scanner

import "testing"

func TestAuditVibeCodeDetectsFootguns(t *testing.T) {
	files := map[string]string{
		"src/config.ts": `export const k = import.meta.env.VITE_SUPABASE_SERVICE_ROLE_KEY`,
		"server/api.js": `app.use(cors()); const q = "SELECT * FROM users WHERE id=" + req.params.id;`,
		"src/View.jsx":  `<div dangerouslySetInnerHTML={{ __html: html }} />`,
		"README.md":     `VITE_DATABASE_URL should never be used`,
	}
	findings := AuditVibeCode(files)
	seen := map[string]bool{}
	for _, f := range findings {
		seen[f.RuleID] = true
		if f.Remediation == "" {
			t.Fatalf("missing remediation on %+v", f)
		}
	}
	for _, want := range []string{"public_secret_prefix", "wildcard_cors", "sql_string_interpolation", "dangerously_set_inner_html"} {
		if !seen[want] {
			t.Fatalf("expected finding %q, got %+v", want, findings)
		}
	}
	if len(findings) != 4 {
		t.Fatalf("expected README.md ignored and 4 findings total, got %d: %+v", len(findings), findings)
	}
}

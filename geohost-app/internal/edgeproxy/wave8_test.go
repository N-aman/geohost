package edgeproxy

import (
	"strings"
	"testing"
)

func TestCaptureTruncationAndInlineRedaction(t *testing.T) {
	cs := NewCaptureStore()
	rec := cs.Record(CapturedRequest{
		ProjectID:     9,
		Method:        "POST",
		Path:          "/login",
		ReqContentTyp: "application/json",
		ReqBody:       `{"password":"secret"` + strings.Repeat(" ", maxCaptureReqBody+10),
		RespHeaders:   map[string]string{"content-type": "application/json"},
		RespBody:      strings.Repeat("x", maxCaptureRespBody+10),
	})
	if !rec.ReqTruncated || !rec.RespTruncated {
		t.Fatalf("expected both bodies truncated, got req=%v resp=%v", rec.ReqTruncated, rec.RespTruncated)
	}
	if rec.ReqBody != "[REDACTED_SENSITIVE_BODY]" {
		t.Fatalf("expected redacted truncated sensitive JSON, got %q", rec.ReqBody)
	}
	// Non-sensitive malformed JSON stays intact
	if got := redactSensitiveInline("{broken: 1}"); got != "{broken: 1}" {
		t.Fatalf("unexpected inline redaction: %q", got)
	}
	// Form-urlencoded body redaction
	if got := redactBodyIfJSON("user=bob&password=123", "application/x-www-form-urlencoded"); !strings.Contains(got, "REDACTED") {
		t.Fatalf("expected form redaction, got %q", got)
	}
	// Invalid query returns raw
	if got := redactQuery("a=%ZZ"); got != "a=%ZZ" {
		t.Fatalf("expected raw invalid query, got %q", got)
	}
}

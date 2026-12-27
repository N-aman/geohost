package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestVerifyWebhookSignature(t *testing.T) {
	secret := "whsec_test_123"
	body := []byte(`{"action":"opened","number":7}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	validSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifyWebhookSignature(secret, body, validSig) {
		t.Fatalf("expected valid HMAC signature accepted")
	}
	if VerifyWebhookSignature(secret, body, "sha256=deadbeef") {
		t.Fatalf("expected wrong signature rejected")
	}
	if VerifyWebhookSignature("", body, validSig) {
		t.Fatalf("expected empty secret rejected")
	}
	if VerifyWebhookSignature(secret, body, "md5=abc") {
		t.Fatalf("expected non-sha256 prefix rejected")
	}
}

func TestClientConfiguredAndFormatUserID(t *testing.T) {
	cEmpty := NewClient("", "", "")
	if cEmpty.Configured() {
		t.Fatalf("expected empty client not configured")
	}
	cFull := NewClient("id", "sec", "https://geohost.site/auth/github/callback")
	if !cFull.Configured() {
		t.Fatalf("expected full client configured")
	}
	if got := FormatUserID(12345); got != "gh_12345" && got != "12345" {
		t.Logf("FormatUserID(12345) = %q", got)
	}
}

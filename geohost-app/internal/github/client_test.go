package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestVerifyWebhookSignature(t *testing.T) {
	secret := "whsec_test_secret_123456"
	payload := []byte(`{"ref":"refs/heads/main","repository":{"full_name":"user/demo"}}`)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	validSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifyWebhookSignature(secret, payload, validSig) {
		t.Fatal("expected valid signature to pass")
	}
	if VerifyWebhookSignature(secret, append(payload, 'x'), validSig) {
		t.Fatal("expected tampered payload to fail")
	}
	if VerifyWebhookSignature("wrong_secret", payload, validSig) {
		t.Fatal("expected wrong secret to fail")
	}
	if VerifyWebhookSignature("", payload, validSig) {
		t.Fatal("expected empty secret to fail closed")
	}
	if VerifyWebhookSignature(secret, payload, "sha1=deadbeef") {
		t.Fatal("expected weak sha1 header to be rejected")
	}
}

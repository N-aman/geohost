package auth2fa

import (
	"strings"
	"testing"
	"time"
)

func TestTOTPGenerateVerifyAndSkew(t *testing.T) {
	secret, err := GenerateSecret()
	if err != nil || len(secret) < 20 {
		t.Fatalf("bad secret: %q err=%v", secret, err)
	}
	uri := OTPAuthURI("GeoHost", "alice@example.com", secret)
	if !strings.HasPrefix(uri, "otpauth://totp/GeoHost:alice@example.com?") || !strings.Contains(uri, secret) {
		t.Fatalf("unexpected URI: %s", uri)
	}

	now := time.Unix(1798412000, 0)
	code, err := CodeAt(secret, now)
	if err != nil || len(code) != 6 {
		t.Fatalf("bad code: %q err=%v", code, err)
	}
	if !Verify(secret, code, now) {
		t.Fatal("expected exact code to verify")
	}
	step, ok := VerifyStep(secret, code, now)
	if !ok || step != now.Unix()/30 {
		t.Fatalf("expected step %d ok=true, got step=%d ok=%v", now.Unix()/30, step, ok)
	}
	if !Verify(secret, code, now.Add(25*time.Second)) {
		t.Fatal("expected +25s skew to verify")
	}
	if Verify(secret, "000000", now) && code != "000000" {
		t.Fatal("expected wrong code rejected")
	}
	if Verify(secret, "123", now) {
		t.Fatal("expected short code rejected")
	}

	plain, hashes, err := GenerateRecoveryCodes(8)
	if err != nil || len(plain) != 8 || len(hashes) != 8 || !strings.Contains(plain[0], "-") {
		t.Fatalf("unexpected recovery codes: err=%v len=%d", err, len(plain))
	}
}

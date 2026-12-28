package auth2fa

import (
	"testing"
	"time"
)

func TestTOTPEdgeCases(t *testing.T) {
	if _, err := CodeAt("!!!not-base32!!!", time.Now()); err == nil {
		t.Fatal("expected error for invalid base32 secret")
	}
	if Verify("!!!not-base32!!!", "123456", time.Now()) {
		t.Fatal("expected false for invalid secret")
	}
	sec, err := GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	if Verify(sec, "12", time.Now()) {
		t.Fatal("expected false for short code")
	}
	plain, hashes, err := GenerateRecoveryCodes(0)
	if err != nil || len(plain) != 8 || len(hashes) != 8 {
		t.Fatalf("expected default 8 recovery codes, got %d/%d err=%v", len(plain), len(hashes), err)
	}
}

package auth2fa

import "testing"

func TestRecoveryCodeCustomCountAndURI(t *testing.T) {
	plain, hashes, err := GenerateRecoveryCodes(4)
	if err != nil || len(plain) != 4 || len(hashes) != 4 {
		t.Fatalf("expected 4 recovery codes, got %d/%d err=%v", len(plain), len(hashes), err)
	}
	uri := OTPAuthURI("GeoHost", "dev@geohost.site", "JBSWY3DPEHPK3PXP")
	if uri == "" {
		t.Fatal("expected non-empty otpauth URI")
	}
}

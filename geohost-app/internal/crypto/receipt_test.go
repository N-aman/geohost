package crypto

import "testing"

func TestSignAndVerifyBuildReceipt(t *testing.T) {
	r := BuildReceipt{
		ProjectID:    1,
		Subdomain:    "bloomberg-terminal",
		DeploymentID: 8,
		ImageTag:     "geohost/app-1:8",
		ImageDigest:  "sha256:deadbeefcafebabe",
		CommitSHA:    "d49373fe80d2",
		Framework:    "nextjs",
		Runtime:      "runsc",
		ScanScore:    100,
		EnvKeyCount:  7,
	}
	signed, err := SignBuildReceipt(r, "test-master-secret-key-32bytes!!")
	if err != nil {
		t.Fatalf("sign failed: %v", err)
	}
	ok, err := VerifyBuildReceipt(signed)
	if err != nil || !ok {
		t.Fatalf("expected receipt to verify, ok=%v err=%v", ok, err)
	}
	// Tampering any field must invalidate signature
	tampered := signed
	tampered.ScanScore = 99
	ok, _ = VerifyBuildReceipt(tampered)
	if ok {
		t.Fatalf("tampered receipt must fail verification")
	}
}

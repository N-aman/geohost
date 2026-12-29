package crypto

import "testing"

func TestVerifyBuildReceiptErrorBranches(t *testing.T) {
	secret := "test-receipt-master-secret-0123456789"
	signed, err := SignBuildReceipt(BuildReceipt{
		ProjectID: 1, Subdomain: "app", DeploymentID: 1, ImageTag: "img:1",
		ImageDigest: "sha256:123", Runtime: "runsc", ScanScore: 100,
	}, secret)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyBuildReceipt(signed); !ok || err != nil {
		t.Fatalf("expected valid receipt, ok=%v err=%v", ok, err)
	}
	badPub := signed
	badPub.PublicKeyB64 = "!!!invalid!!!"
	if ok, _ := VerifyBuildReceipt(badPub); ok {
		t.Fatal("expected bad pubkey b64 to fail")
	}
	shortPub := signed
	shortPub.PublicKeyB64 = "YWJj"
	if ok, _ := VerifyBuildReceipt(shortPub); ok {
		t.Fatal("expected short pubkey to fail")
	}
	badSig := signed
	badSig.SignatureB64 = "!!!invalid!!!"
	if ok, _ := VerifyBuildReceipt(badSig); ok {
		t.Fatal("expected bad sig b64 to fail")
	}
	tampered := signed
	tampered.ScanScore = 10
	if ok, _ := VerifyBuildReceipt(tampered); ok {
		t.Fatal("expected tampered receipt to fail")
	}
}

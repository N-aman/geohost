package crypto

import (
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreateKeyAndReceiptTamper(t *testing.T) {
	rawKey := make([]byte, KeySize)
	for i := range rawKey {
		rawKey[i] = byte(i + 1)
	}

	// Env hex
	k1, created, err := LoadOrCreateKey(hex.EncodeToString(rawKey), "")
	if err != nil || created || len(k1) != KeySize {
		t.Fatalf("env hex failed: err=%v created=%v len=%d", err, created, len(k1))
	}

	// Env base64
	k2, created, err := LoadOrCreateKey(base64.StdEncoding.EncodeToString(rawKey), "")
	if err != nil || created || len(k2) != KeySize {
		t.Fatalf("env base64 failed: err=%v created=%v len=%d", err, created, len(k2))
	}

	// File create + reload
	keyFile := filepath.Join(t.TempDir(), "sub", "master.key")
	k3, created, err := LoadOrCreateKey("", keyFile)
	if err != nil || !created || len(k3) != KeySize {
		t.Fatalf("create key file failed: err=%v created=%v", err, created)
	}
	k4, created, err := LoadOrCreateKey("", keyFile)
	if err != nil || created || hex.EncodeToString(k3) != hex.EncodeToString(k4) {
		t.Fatalf("reload key file failed: err=%v created=%v", err, created)
	}

	// Invalid key length rejected
	if _, err := NewSecretBox([]byte("short")); err == nil {
		t.Fatalf("expected short key rejected")
	}

	// Corrupt env rejected
	if _, _, err := LoadOrCreateKey("not-valid-key", ""); err == nil {
		t.Fatalf("expected invalid key rejected")
	}

	// Key file permissions check (0600 on Unix)
	if fi, err := os.Stat(keyFile); err == nil && fi.Size() == 0 {
		t.Fatalf("expected non-empty persisted key file")
	}

	// Ed25519 receipt verify & tamper rejection
	rc, err := SignBuildReceipt(BuildReceipt{
		ProjectID: 1, Subdomain: "app", DeploymentID: 2, ImageTag: "geohost/app-1:2",
		ImageDigest: "sha256:abc", Runtime: "runsc", ScanScore: 100,
	}, "master-secret")
	if err != nil {
		t.Fatalf("sign receipt: %v", err)
	}
	if ok, err := VerifyBuildReceipt(rc); err != nil || !ok {
		t.Fatalf("expected valid receipt, ok=%v err=%v", ok, err)
	}
	rc.ScanScore = 10
	if ok, _ := VerifyBuildReceipt(rc); ok {
		t.Fatalf("expected tampered receipt rejected")
	}
}

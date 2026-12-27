package crypto

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretBoxAndKeyLoadingEdgeCases(t *testing.T) {
	// Invalid key length
	if _, err := NewSecretBox([]byte("short")); err == nil {
		t.Fatal("expected short key error")
	}
	// Raw base64 env key
	raw := make([]byte, KeySize)
	for i := range raw {
		raw[i] = byte(i + 1)
	}
	k1, created, err := LoadOrCreateKey(base64.RawStdEncoding.EncodeToString(raw), "")
	if err != nil || created || len(k1) != KeySize {
		t.Fatalf("raw base64 LoadOrCreateKey failed: created=%v err=%v", created, err)
	}
	// Invalid env key
	if _, _, err := LoadOrCreateKey("not-a-valid-key", ""); err == nil {
		t.Fatal("expected invalid env key error")
	}
	// Ephemeral fallback (empty env and path)
	k2, created2, err := LoadOrCreateKey("", "")
	if err != nil || !created2 || len(k2) != KeySize {
		t.Fatalf("ephemeral key failed: created=%v err=%v", created2, err)
	}
	// Corrupt key file
	badPath := filepath.Join(t.TempDir(), "bad.key")
	_ = os.WriteFile(badPath, []byte("oops"), 0o600)
	if _, _, err := LoadOrCreateKey("", badPath); err == nil {
		t.Fatal("expected corrupt keyfile error")
	}
	// Unreadable key file (is a directory)
	dirPath := t.TempDir()
	if _, _, err := LoadOrCreateKey("", dirPath); err == nil {
		t.Fatal("expected directory read error")
	}
	// Generate & reload key file
	goodPath := filepath.Join(t.TempDir(), "sub", "enc.key")
	if _, cr, err := LoadOrCreateKey("", goodPath); err != nil || !cr {
		t.Fatalf("create keyfile failed: cr=%v err=%v", cr, err)
	}
	if _, cr, err := LoadOrCreateKey("", goodPath); err != nil || cr {
		t.Fatalf("reload keyfile failed: cr=%v err=%v", cr, err)
	}
	// Decrypt error branches
	box, _ := NewSecretBox(raw)
	for _, bad := range []string{"plain", "v1:!!!", "v1:" + base64.StdEncoding.EncodeToString([]byte("tiny"))} {
		if _, err := box.Decrypt(bad); err == nil {
			t.Fatalf("expected decrypt failure for %q", bad)
		}
	}
	ct, _ := box.Encrypt("secret")
	if _, err := box.Decrypt(ct[:len(ct)-4] + "AAAA"); err == nil && !strings.HasSuffix(ct, "AAAA") {
		t.Fatal("expected tampered ciphertext error")
	}
	// RandomHex
	hx, err := RandomHex(8)
	if err != nil || len(hx) != 16 {
		t.Fatalf("RandomHex got %q err=%v", hx, err)
	}
}

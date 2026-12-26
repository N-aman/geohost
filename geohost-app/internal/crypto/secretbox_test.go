package crypto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecretBoxRoundTripAndTamperDetection(t *testing.T) {
	key := make([]byte, KeySize)
	for i := range key {
		key[i] = byte(i + 1)
	}
	box, err := NewSecretBox(key)
	if err != nil {
		t.Fatalf("NewSecretBox failed: %v", err)
	}

	secret := "gho_super_secret_token_value_123456"
	enc1, err := box.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt 1 failed: %v", err)
	}
	enc2, err := box.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt 2 failed: %v", err)
	}
	if enc1 == enc2 {
		t.Fatal("expected random nonces to produce distinct ciphertexts")
	}
	if !strings.HasPrefix(enc1, "v1:") {
		t.Fatalf("expected v1: prefix, got %q", enc1)
	}

	dec, err := box.Decrypt(enc1)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if dec != secret {
		t.Fatalf("got %q, want %q", dec, secret)
	}

	// Tamper detection
	tampered := enc1[:len(enc1)-2] + "AA"
	if tampered == enc1 {
		tampered = enc1[:len(enc1)-2] + "BB"
	}
	if _, err := box.Decrypt(tampered); err == nil {
		t.Fatal("expected tampered ciphertext to fail decryption")
	}
}

func TestLoadOrCreateKeyPersistence(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, ".geohost.key")

	k1, created1, err := LoadOrCreateKey("", keyFile)
	if err != nil {
		t.Fatalf("first LoadOrCreateKey failed: %v", err)
	}
	if !created1 || len(k1) != KeySize {
		t.Fatalf("unexpected first key result: created=%v len=%d", created1, len(k1))
	}

	k2, created2, err := LoadOrCreateKey("", keyFile)
	if err != nil {
		t.Fatalf("second LoadOrCreateKey failed: %v", err)
	}
	if created2 {
		t.Fatal("expected second call to load existing key")
	}
	if string(k1) != string(k2) {
		t.Fatal("expected loaded key to match created key")
	}

	if _, err := os.Stat(keyFile); err != nil {
		t.Fatalf("expected key file to exist: %v", err)
	}
}

package backup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupCryptoAndConfigEdgeCases(t *testing.T) {
	t.Setenv("GEOHOST_S3_REGION", "")
	t.Setenv("GEOHOST_S3_ENDPOINT", "https://s3.example.com/")
	t.Setenv("GEOHOST_S3_BUCKET", "bkt")
	t.Setenv("GEOHOST_S3_ACCESS_KEY", "ak")
	t.Setenv("GEOHOST_S3_SECRET_KEY", "sk")
	cfg := LoadS3ConfigFromEnv()
	if cfg.Region != "auto" || cfg.Endpoint != "https://s3.example.com" || !cfg.Configured() {
		t.Fatalf("unexpected S3Config: %+v", cfg)
	}

	// Bad key lengths & corrupt blobs
	if _, err := EncryptBytes([]byte("hi"), []byte("short")); err == nil {
		t.Fatal("expected short encrypt key error")
	}
	if _, err := DecryptBytes([]byte("hi"), []byte("short")); err == nil {
		t.Fatal("expected short decrypt key error")
	}
	k := DeriveBackupKey("secret")
	if _, err := DecryptBytes([]byte("not-ghbk"), k); err == nil {
		t.Fatal("expected invalid format error")
	}
	ct, err := EncryptBytes([]byte("hello backup"), k)
	if err != nil {
		t.Fatal(err)
	}
	pt, err := DecryptBytes(ct, k)
	if err != nil || string(pt) != "hello backup" {
		t.Fatalf("roundtrip failed: %q %v", pt, err)
	}
	// Corrupt tag
	ct[len(ct)-1] ^= 0xFF
	if _, err := DecryptBytes(ct, k); err == nil {
		t.Fatal("expected auth tag failure")
	}
	// IsValidBackupName traversal rejection
	if IsValidBackupName("../geohost-2026-01-01.db.gz") {
		t.Fatal("expected traversal rejected")
	}
	// ListBackups non-existent dir
	if list, err := ListBackups(filepath.Join(t.TempDir(), "missing")); err != nil || len(list) != 0 {
		t.Fatalf("expected empty list, got %v %v", list, err)
	}
	// Write dummy file and list
	d := t.TempDir()
	_ = os.WriteFile(filepath.Join(d, "geohost-20261227T010203Z.db.gz"), []byte("gz"), 0o600)
	if list, err := ListBackups(d); err != nil || len(list) != 1 {
		t.Fatalf("expected 1 backup, got %v %v", list, err)
	}
}

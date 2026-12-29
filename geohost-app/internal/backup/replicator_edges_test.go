package backup

import (
	"context"
	"testing"
	"time"
)

func TestBackupCryptoAndUploadErrorEdges(t *testing.T) {
	if _, err := EncryptBytes([]byte("x"), []byte("short")); err == nil {
		t.Fatal("expected short key error on encrypt")
	}
	if _, err := DecryptBytes([]byte("x"), []byte("short")); err == nil {
		t.Fatal("expected short key error on decrypt")
	}
	if _, err := DecryptBytes([]byte("BADMAGIC0000000000000000000000000000"), DeriveBackupKey("s")); err == nil {
		t.Fatal("expected bad magic error")
	}
	if err := UploadS3(context.Background(), S3Config{}, "k", []byte("d"), time.Now()); err == nil {
		t.Fatal("expected incomplete config error")
	}
	if list, err := ListBackups(t.TempDir()); err != nil || len(list) != 0 {
		t.Fatalf("expected empty backup list, got %v %v", list, err)
	}
}

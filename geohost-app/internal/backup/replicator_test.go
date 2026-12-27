package backup

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEncryptDecryptRoundTripAndTamper(t *testing.T) {
	key := DeriveBackupKey("super-secret-master-key")
	plain := []byte("sqlite-backup-payload-1234567890")

	enc, err := EncryptBytes(plain, key)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if bytes.Equal(enc, plain) || !bytes.HasPrefix(enc, encMagic) {
		t.Fatalf("unexpected ciphertext format")
	}

	got, err := DecryptBytes(enc, key)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("decrypt mismatch: err=%v got=%q", err, got)
	}

	// Tampered byte must fail GCM authentication
	tampered := append([]byte{}, enc...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := DecryptBytes(tampered, key); err == nil {
		t.Fatalf("expected tampered ciphertext to fail authentication")
	}
}

func TestIsValidBackupNameAndList(t *testing.T) {
	if !IsValidBackupName("geohost-20261227T174429Z.db.gz") {
		t.Fatalf("expected valid backup name accepted")
	}
	for _, bad := range []string{"../etc/passwd", "geohost-bad.db.gz", "foo/geohost-20261227T174429Z.db.gz"} {
		if IsValidBackupName(bad) {
			t.Fatalf("expected unsafe backup name rejected: %q", bad)
		}
	}

	dir := t.TempDir()
	f := filepath.Join(dir, "geohost-20261227T174429Z.db.gz")
	_ = os.WriteFile(f, []byte("gzipdata"), 0o600)
	_ = os.WriteFile(f+".sha256", []byte("deadbeef  geohost-20261227T174429Z.db.gz\n"), 0o600)

	list, err := ListBackups(dir)
	if err != nil || len(list) != 1 || !list[0].HasChecksum || list[0].SHA256 != "deadbeef" {
		t.Fatalf("unexpected list result: err=%v list=%+v", err, list)
	}
}

func TestUploadS3SigV4(t *testing.T) {
	var gotAuth, gotPath, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotMethod = r.Method
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := S3Config{
		Endpoint:  srv.URL,
		Bucket:    "geohost-backups",
		Region:    "auto",
		AccessKey: "AKIAEXAMPLE",
		SecretKey: "SECRETEXAMPLE",
	}
	err := UploadS3(context.Background(), cfg, "geohost-20261227T174429Z.db.gz.enc", []byte("encrypted"), time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("UploadS3 failed: %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/geohost-backups/geohost-20261227T174429Z.db.gz.enc" {
		t.Fatalf("unexpected request: %s %s", gotMethod, gotPath)
	}
	if !strings.HasPrefix(gotAuth, "AWS4-HMAC-SHA256 Credential=AKIAEXAMPLE/20261227/auto/s3/aws4_request") {
		t.Fatalf("unexpected SigV4 Authorization header: %q", gotAuth)
	}
}

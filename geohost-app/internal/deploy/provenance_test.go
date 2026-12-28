package deploy

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

func TestSLSAProvenanceSignAndVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	st := BuildSLSAProvenance(
		"geohost/app-1:8",
		DigestBytes([]byte("artifact")),
		"https://github.com/N-aman/bloomberg-terminal",
		"d49373fe80d2",
		"https://geohost.site/builder/oracle-arm64",
		now, now.Add(30*time.Second),
		priv,
	)
	if !VerifySLSAProvenance(st, pub) {
		t.Fatal("expected valid SLSA provenance signature")
	}
	tampered := st
	tampered.Subject = []InTotoSubject{{Name: "evil", Digest: map[string]string{"sha256": DigestBytes([]byte("other"))}}}
	if VerifySLSAProvenance(tampered, pub) {
		t.Fatal("expected tampered statement rejected")
	}
	if VerifySLSAProvenance(st, nil) {
		t.Fatal("expected nil pubkey rejected")
	}
}

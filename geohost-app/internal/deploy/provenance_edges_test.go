package deploy

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

func TestSLSAProvenanceEdgeCases(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC()

	// Unsigned statement fails verify
	unsigned := BuildSLSAProvenance("img:1", DigestBytes([]byte("abc")), "https://github.com/a/b", "deadbeef", "builder", now, now, nil)
	if VerifySLSAProvenance(unsigned, pub) {
		t.Fatal("unsigned statement must not verify")
	}

	// Signed verifies with matching pubkey, fails with wrong pubkey or bad base64
	signed := BuildSLSAProvenance("img:1", DigestBytes([]byte("abc")), "https://github.com/a/b", "deadbeef", "builder", now, now, priv)
	if !VerifySLSAProvenance(signed, pub) {
		t.Fatal("expected valid signature to verify")
	}
	if VerifySLSAProvenance(signed, pub2) {
		t.Fatal("wrong pubkey must not verify")
	}
	if VerifySLSAProvenance(signed, ed25519.PublicKey([]byte("short"))) {
		t.Fatal("short pubkey must not verify")
	}
	badSig := signed
	badSig.Signature = "!!!not-base64!!!"
	if VerifySLSAProvenance(badSig, pub) {
		t.Fatal("invalid base64 signature must not verify")
	}
	tampered := signed
	tampered.Subject = []InTotoSubject{{Name: "evil:1", Digest: map[string]string{"sha256": "0000"}}}
	if VerifySLSAProvenance(tampered, pub) {
		t.Fatal("tampered statement must not verify")
	}
}

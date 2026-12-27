package crypto

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// BuildReceipt is an immutable SLSA-style cryptographic attestation proving
// exactly which commit, digest, runtime sandbox, and security audit produced
// a live deployment. Zero secret values are ever included.
type BuildReceipt struct {
	Version      string    `json:"version"`
	ProjectID    int64     `json:"project_id"`
	Subdomain    string    `json:"subdomain"`
	DeploymentID int64     `json:"deployment_id"`
	ImageTag     string    `json:"image_tag"`
	ImageDigest  string    `json:"image_digest"`
	CommitSHA    string    `json:"commit_sha,omitempty"`
	Framework    string    `json:"framework,omitempty"`
	Runtime      string    `json:"runtime"`
	ScanScore    int       `json:"scan_score"`
	EnvKeyCount  int       `json:"env_key_count"`
	BuiltAt      time.Time `json:"built_at"`
	SignerKeyID  string    `json:"signer_key_id"`
	PublicKeyB64 string    `json:"public_key_b64"`
	SignatureB64 string    `json:"signature_b64"`
}

// DeriveReceiptSigner deterministically derives an Ed25519 signing keypair from
// the instance's master secret using domain-separated SHA-256.
func DeriveReceiptSigner(masterSecret string) (ed25519.PublicKey, ed25519.PrivateKey, string) {
	sum := sha256.Sum256([]byte("geohost-build-receipt-ed25519-v1:" + masterSecret))
	priv := ed25519.NewKeyFromSeed(sum[:])
	pub := priv.Public().(ed25519.PublicKey)
	fp := sha256.Sum256(pub)
	return pub, priv, hex.EncodeToString(fp[:8])
}

func (r BuildReceipt) canonicalPayload() ([]byte, error) {
	cp := r
	cp.SignatureB64 = ""
	return json.Marshal(cp)
}

// SignBuildReceipt signs a BuildReceipt payload with Ed25519 and embeds the
// signer key fingerprint and base64 public key for offline third-party verification.
func SignBuildReceipt(r BuildReceipt, masterSecret string) (BuildReceipt, error) {
	pub, priv, keyID := DeriveReceiptSigner(masterSecret)
	if r.Version == "" {
		r.Version = "geohost-slsa-lite/v1"
	}
	if r.BuiltAt.IsZero() {
		r.BuiltAt = time.Now().UTC()
	}
	r.SignerKeyID = keyID
	r.PublicKeyB64 = base64.StdEncoding.EncodeToString(pub)
	r.SignatureB64 = ""
	payload, err := r.canonicalPayload()
	if err != nil {
		return r, fmt.Errorf("marshaling receipt payload: %w", err)
	}
	sig := ed25519.Sign(priv, payload)
	r.SignatureB64 = base64.StdEncoding.EncodeToString(sig)
	return r, nil
}

// VerifyBuildReceipt independently verifies a signed BuildReceipt using its embedded Ed25519 key.
func VerifyBuildReceipt(r BuildReceipt) (bool, error) {
	pub, err := base64.StdEncoding.DecodeString(r.PublicKeyB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return false, fmt.Errorf("invalid public key")
	}
	sig, err := base64.StdEncoding.DecodeString(r.SignatureB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false, fmt.Errorf("invalid signature")
	}
	payload, err := r.canonicalPayload()
	if err != nil {
		return false, err
	}
	return ed25519.Verify(ed25519.PublicKey(pub), payload, sig), nil
}

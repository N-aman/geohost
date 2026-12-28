package deploy

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"time"
)

// InTotoStatement models a SLSA v1.2-compatible in-toto provenance envelope for built releases.
type InTotoStatement struct {
	Type          string           `json:"_type"`
	PredicateType string           `json:"predicateType"`
	Subject       []InTotoSubject  `json:"subject"`
	Predicate     SLSAPredicate    `json:"predicate"`
	Signature     string           `json:"signature,omitempty"`
}

type InTotoSubject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

type SLSAPredicate struct {
	BuildDefinition struct {
		BuildType          string            `json:"buildType"`
		ExternalParameters map[string]string `json:"externalParameters"`
	} `json:"buildDefinition"`
	RunDetails struct {
		BuilderID  string `json:"builderId"`
		StartedOn  string `json:"startedOn"`
		FinishedOn string `json:"finishedOn"`
	} `json:"runDetails"`
}

// BuildSLSAProvenance constructs and optionally Ed25519-signs a SLSA v1.2 in-toto statement.
func BuildSLSAProvenance(name, artifactDigestHex, repoURL, commitSHA, builderID string, started, finished time.Time, privKey ed25519.PrivateKey) InTotoStatement {
	st := InTotoStatement{
		Type:          "https://in-toto.io/Statement/v1",
		PredicateType: "https://slsa.dev/provenance/v1",
		Subject: []InTotoSubject{
			{Name: name, Digest: map[string]string{"sha256": artifactDigestHex}},
		},
	}
	st.Predicate.BuildDefinition.BuildType = "https://geohost.site/builds/v1"
	st.Predicate.BuildDefinition.ExternalParameters = map[string]string{
		"repo_url":   repoURL,
		"commit_sha": commitSHA,
	}
	st.Predicate.RunDetails.BuilderID = builderID
	st.Predicate.RunDetails.StartedOn = started.UTC().Format(time.RFC3339)
	st.Predicate.RunDetails.FinishedOn = finished.UTC().Format(time.RFC3339)

	if len(privKey) == ed25519.PrivateKeySize {
		canonical, _ := json.Marshal(st)
		sum := sha256.Sum256(canonical)
		sig := ed25519.Sign(privKey, sum[:])
		st.Signature = base64.StdEncoding.EncodeToString(sig)
	}
	return st
}

// VerifySLSAProvenance verifies the Ed25519 signature over the unsigned statement digest.
func VerifySLSAProvenance(st InTotoStatement, pubKey ed25519.PublicKey) bool {
	if len(pubKey) != ed25519.PublicKeySize || st.Signature == "" {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(st.Signature)
	if err != nil {
		return false
	}
	unsigned := st
	unsigned.Signature = ""
	canonical, _ := json.Marshal(unsigned)
	sum := sha256.Sum256(canonical)
	return ed25519.Verify(pubKey, sum[:], sig)
}

// DigestBytes returns the lowercase hex SHA-256 digest of data.
func DigestBytes(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

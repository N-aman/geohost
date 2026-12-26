// Package crypto provides authenticated encryption (AES-256-GCM) for sensitive
// platform secrets stored at rest (environment variables, GitHub OAuth tokens,
// and per-project webhook secrets) as well as CSPRNG key management.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const KeySize = 32 // AES-256

var ErrDecryptFailed = errors.New("failed to decrypt secret")

// SecretBox wraps an AES-256-GCM AEAD cipher for encrypting secrets at rest.
type SecretBox struct {
	aead cipher.AEAD
}

// NewSecretBox creates a SecretBox from a 32-byte key.
func NewSecretBox(key []byte) (*SecretBox, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("invalid encryption key length: got %d, want %d bytes", len(key), KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("initializing AES cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("initializing GCM: %w", err)
	}
	return &SecretBox{aead: aead}, nil
}

// LoadOrCreateKey loads a 32-byte key from envValue (hex or base64), or from
// keyFilePath on disk. If neither exists, it generates a fresh CSPRNG key and
// atomically persists it with mode 0600 so secrets survive restarts without
// ever resorting to hardcoded default keys.
func LoadOrCreateKey(envValue, keyFilePath string) ([]byte, bool, error) {
	if trimmed := strings.TrimSpace(envValue); trimmed != "" {
		k, err := parseKey(trimmed)
		if err != nil {
			return nil, false, fmt.Errorf("parsing encryption key from env: %w", err)
		}
		return k, false, nil
	}

	if keyFilePath != "" {
		if raw, err := os.ReadFile(keyFilePath); err == nil {
			k, err := parseKey(strings.TrimSpace(string(raw)))
			if err != nil {
				return nil, false, fmt.Errorf("parsing key file %q: %w", keyFilePath, err)
			}
			return k, false, nil
		} else if !os.IsNotExist(err) {
			return nil, false, fmt.Errorf("reading key file %q: %w", keyFilePath, err)
		}

		key := make([]byte, KeySize)
		if _, err := rand.Read(key); err != nil {
			return nil, false, fmt.Errorf("generating encryption key: %w", err)
		}

		if err := os.MkdirAll(filepath.Dir(keyFilePath), 0o700); err != nil {
			return nil, false, fmt.Errorf("creating key dir: %w", err)
		}
		encoded := hex.EncodeToString(key) + "\n"
		if err := os.WriteFile(keyFilePath, []byte(encoded), 0o600); err != nil {
			return nil, false, fmt.Errorf("persisting key file %q: %w", keyFilePath, err)
		}
		return key, true, nil
	}

	// Ephemeral fallback (e.g. unit tests without a DataDir)
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, false, fmt.Errorf("generating ephemeral key: %w", err)
	}
	return key, true, nil
}

func parseKey(s string) ([]byte, error) {
	if len(s) == KeySize*2 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == KeySize {
			return b, nil
		}
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) == KeySize {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil && len(b) == KeySize {
		return b, nil
	}
	return nil, fmt.Errorf("key must be 32 bytes encoded as 64 hex chars or base64")
}

// Encrypt encrypts plaintext with a fresh random nonce and returns a versioned
// string prefixed with "v1:" containing base64(nonce || ciphertext || tag).
func (s *SecretBox) Encrypt(plaintext string) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generating nonce: %w", err)
	}
	sealed := s.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return "v1:" + base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt decodes and authenticates a value produced by Encrypt.
func (s *SecretBox) Decrypt(ciphertext string) (string, error) {
	if !strings.HasPrefix(ciphertext, "v1:") {
		return "", ErrDecryptFailed
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, "v1:"))
	if err != nil {
		return "", ErrDecryptFailed
	}
	nonceSize := s.aead.NonceSize()
	if len(raw) < nonceSize+s.aead.Overhead() {
		return "", ErrDecryptFailed
	}
	nonce, data := raw[:nonceSize], raw[nonceSize:]
	plain, err := s.aead.Open(nil, nonce, data, nil)
	if err != nil {
		return "", ErrDecryptFailed
	}
	return string(plain), nil
}

// RandomHex generates n cryptographically random bytes encoded as lowercase hex.
func RandomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

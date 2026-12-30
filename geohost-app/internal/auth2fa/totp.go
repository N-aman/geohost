// Package auth2fa implements zero-dependency RFC 6238 TOTP verification and
// one-time hashed recovery codes for optional 2FA on password logins.
package auth2fa

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const periodSeconds = 30

// GenerateSecret returns a random base32-encoded 160-bit TOTP secret (no padding).
func GenerateSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b), nil
}

// OTPAuthURI builds an otpauth:// URI compatible with Google Authenticator / 1Password / Authy.
func OTPAuthURI(issuer, account, secret string) string {
	u := url.URL{
		Scheme: "otpauth",
		Host:   "totp",
		Path:   fmt.Sprintf("/%s:%s", issuer, account),
	}
	q := u.Query()
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	u.RawQuery = q.Encode()
	return u.String()
}

// CodeAt computes the 6-digit RFC 6238 TOTP code for secret at timestamp t.
func CodeAt(secret string, t time.Time) (string, error) {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(clean)
	if err != nil {
		return "", fmt.Errorf("invalid base32 secret: %w", err)
	}
	counter := uint64(t.Unix() / periodSeconds)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (uint32(sum[off]&0x7f) << 24) |
		(uint32(sum[off+1]) << 16) |
		(uint32(sum[off+2]) << 8) |
		uint32(sum[off+3])
	return fmt.Sprintf("%06d", bin%1_000_000), nil
}

// Verify checks code against secret with ±1 step (±30s) clock-skew tolerance in constant time.
func Verify(secret, code string, now time.Time) bool {
	_, ok := VerifyStep(secret, code, now)
	return ok
}

// VerifyStep checks code against secret with ±1 step (±30s) clock-skew tolerance
// in constant time and returns the matched RFC 6238 timestep counter for replay prevention.
func VerifyStep(secret, code string, now time.Time) (int64, bool) {
	c := strings.TrimSpace(code)
	if len(c) != 6 {
		return 0, false
	}
	for _, skew := range []time.Duration{-periodSeconds * time.Second, 0, periodSeconds * time.Second} {
		ts := now.Add(skew)
		want, err := CodeAt(secret, ts)
		if err != nil {
			return 0, false
		}
		if hmac.Equal([]byte(want), []byte(c)) {
			return ts.Unix() / periodSeconds, true
		}
	}
	return 0, false
}

// GenerateRecoveryCodes returns n random single-use recovery codes and their SHA-256 hex hashes.
func GenerateRecoveryCodes(n int) (plain []string, hashes []string, err error) {
	if n <= 0 {
		n = 8
	}
	for i := 0; i < n; i++ {
		b := make([]byte, 5)
		if _, err := rand.Read(b); err != nil {
			return nil, nil, err
		}
		code := strings.ToUpper(hex.EncodeToString(b))
		code = code[:5] + "-" + code[5:]
		sum := sha256.Sum256([]byte(code))
		plain = append(plain, code)
		hashes = append(hashes, hex.EncodeToString(sum[:]))
	}
	return plain, hashes, nil
}

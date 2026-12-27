// Package backup provides AES-256-GCM authenticated backup encryption,
// zero-dependency S3 Signature V4 off-site replication (Cloudflare R2, Backblaze B2,
// Oracle Object Storage, MinIO, AWS S3), and safe backup listing/streaming.
package backup

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	encMagic       = []byte("GHBK1") // 5-byte format magic
	validBackupRe  = regexp.MustCompile(`^geohost-\d{8}T\d{6}Z\.db\.gz$`)
)

// BackupInfo summarizes one verified SQLite backup archive on disk.
type BackupInfo struct {
	Name        string `json:"name"`
	SizeBytes   int64  `json:"size_bytes"`
	ModifiedAt  string `json:"modified_at"`
	AgeHours    float64 `json:"age_hours"`
	HasChecksum bool   `json:"has_checksum"`
	SHA256      string `json:"sha256,omitempty"`
}

// S3Config configures any S3-compatible off-site object store (R2, B2, OCI, MinIO, AWS).
type S3Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
}

func (c S3Config) Configured() bool {
	return strings.TrimSpace(c.Endpoint) != "" &&
		strings.TrimSpace(c.Bucket) != "" &&
		strings.TrimSpace(c.AccessKey) != "" &&
		strings.TrimSpace(c.SecretKey) != ""
}

// LoadS3ConfigFromEnv reads optional off-site replication credentials from environment.
func LoadS3ConfigFromEnv() S3Config {
	region := strings.TrimSpace(os.Getenv("GEOHOST_S3_REGION"))
	if region == "" {
		region = "auto"
	}
	return S3Config{
		Endpoint:  strings.TrimRight(strings.TrimSpace(os.Getenv("GEOHOST_S3_ENDPOINT")), "/"),
		Bucket:    strings.TrimSpace(os.Getenv("GEOHOST_S3_BUCKET")),
		Region:    region,
		AccessKey: strings.TrimSpace(os.Getenv("GEOHOST_S3_ACCESS_KEY")),
		SecretKey: strings.TrimSpace(os.Getenv("GEOHOST_S3_SECRET_KEY")),
	}
}

// DeriveBackupKey produces a domain-separated 32-byte AES-256 key from master secret.
func DeriveBackupKey(secret string) []byte {
	sum := sha256.Sum256([]byte("geohost-backup-v1:" + secret))
	return sum[:]
}

// EncryptBytes encrypts plaintext using AES-256-GCM with the GHBK1 header + random 12-byte nonce.
func EncryptBytes(plaintext, key []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("backup key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nil, nonce, plaintext, encMagic)
	out := make([]byte, 0, len(encMagic)+len(nonce)+len(sealed))
	out = append(out, encMagic...)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out, nil
}

// DecryptBytes verifies header & GCM authentication tag before returning plaintext.
func DecryptBytes(blob, key []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("backup key must be 32 bytes")
	}
	if len(blob) < len(encMagic)+12+16 || !bytes.Equal(blob[:len(encMagic)], encMagic) {
		return nil, errors.New("invalid encrypted backup format")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	nonce := blob[len(encMagic) : len(encMagic)+ns]
	ct := blob[len(encMagic)+ns:]
	return gcm.Open(nil, nonce, ct, encMagic)
}

// IsValidBackupName guards against path traversal in download/replicate calls.
func IsValidBackupName(name string) bool {
	return validBackupRe.MatchString(name) && filepath.Base(name) == name
}

// ListBackups enumerates verified geohost-*.db.gz archives newest-first.
func ListBackups(backupDir string) ([]BackupInfo, error) {
	matches, err := filepath.Glob(filepath.Join(backupDir, "geohost-*.db.gz"))
	if err != nil {
		return nil, err
	}
	out := make([]BackupInfo, 0, len(matches))
	for _, full := range matches {
		name := filepath.Base(full)
		if !IsValidBackupName(name) {
			continue
		}
		fi, err := os.Stat(full)
		if err != nil {
			continue
		}
		bi := BackupInfo{
			Name:       name,
			SizeBytes:  fi.Size(),
			ModifiedAt: fi.ModTime().UTC().Format(time.RFC3339),
			AgeHours:   time.Since(fi.ModTime()).Hours(),
		}
		if rawSha, err := os.ReadFile(full + ".sha256"); err == nil {
			fields := strings.Fields(string(rawSha))
			if len(fields) > 0 {
				bi.HasChecksum = true
				bi.SHA256 = fields[0]
			}
		}
		out = append(out, bi)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// UploadS3 uploads data using AWS Signature Version 4 (path-style URL) with zero external SDKs.
func UploadS3(ctx context.Context, cfg S3Config, objectKey string, data []byte, now time.Time) error {
	if !cfg.Configured() {
		return errors.New("S3 off-site backup config incomplete")
	}
	objectKey = strings.TrimLeft(objectKey, "/")
	fullURL := fmt.Sprintf("%s/%s/%s", cfg.Endpoint, cfg.Bucket, objectKey)
	u, err := url.Parse(fullURL)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, fullURL, bytes.NewReader(data))
	if err != nil {
		return err
	}
	payloadSum := sha256.Sum256(data)
	payloadHash := hex.EncodeToString(payloadSum[:])
	amzDate := now.UTC().Format("20060102T150405Z")
	dateStamp := now.UTC().Format("20060102")

	req.Header.Set("Host", u.Host)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("x-amz-date", amzDate)

	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n", u.Host, payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{
		http.MethodPut,
		u.EscapedPath(),
		u.RawQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	crSum := sha256.Sum256([]byte(canonicalRequest))
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, cfg.Region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(crSum[:]),
	}, "\n")

	signingKey := deriveSigV4Key(cfg.SecretKey, dateStamp, cfg.Region, "s3")
	sig := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))
	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		cfg.AccessKey, scope, signedHeaders, sig)
	req.Header.Set("Authorization", authHeader)

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("S3 PUT failed: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func deriveSigV4Key(secret, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	return hmacSHA256(kService, "aws4_request")
}

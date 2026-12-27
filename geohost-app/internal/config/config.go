// Package config loads application configuration from environment
// variables. No secrets are hardcoded in application logic — missing
// master/analytics keys are generated cryptographically and persisted
// with mode 0600 inside DataDir.
package config

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	gecrypto "geohost/internal/crypto"
)

type Config struct {
	// Core paths & networking
	DBPath     string
	DataDir    string
	ListenAddr string
	BaseDomain     string // e.g. "geohost.site" (control plane)
	AppsBaseDomain string // e.g. "geohost-apps.site" (optional separate registrable domain for tenant isolation)
	PublicURL      string // e.g. "https://geohost.site"

	// Upload & archive limits
	MaxUploadBytes    int64
	MaxExtractedBytes int64
	MaxExtractFiles   int

	// Security keys (never hardcoded)
	AnalyticsSecret string
	EncryptionKey   []byte

	// Auth & OAuth
	GoogleClientID     string
	GitHubClientID     string
	GitHubClientSecret string
	GitHubRedirectURL  string
	GitHubWebhookSecret string
	CookieSecure       bool

	// Build & Dynamic Container Runtime
	EnableDocker     bool
	DockerNetwork    string
	DockerRuntime    string // "" (auto), "runc", "runsc" (gVisor)
	MaxConcurrentBuilds int
	BuildTimeout     time.Duration
	ContainerMemMB   int64
	ContainerCPUs    string
	ContainerPIDs    int64
	PortRangeStart   int
	PortRangeEnd     int

	// Quotas
	MaxProjectsPerUser int
	MaxEnvVarsPerProj  int
	MaxDomainsPerProj  int
}

// Load reads configuration from environment variables and validates required paths.
func Load() (*Config, error) {
	dataDir := getEnv("GEOHOST_DATA_DIR", "")
	if dataDir == "" {
		return nil, fmt.Errorf("GEOHOST_DATA_DIR must be set")
	}
	if info, err := os.Stat(dataDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("GEOHOST_DATA_DIR %q is not a valid directory: %w", dataDir, err)
	}

	dbPath := getEnv("GEOHOST_DB_PATH", "")
	if dbPath == "" {
		return nil, fmt.Errorf("GEOHOST_DB_PATH must be set")
	}

	baseDomain := strings.ToLower(strings.TrimSpace(getEnv("GEOHOST_BASE_DOMAIN", "geohost.site")))
	publicURL := strings.TrimRight(getEnv("GEOHOST_PUBLIC_URL", "https://"+baseDomain), "/")

	listenAddr := getEnv("GEOHOST_LISTEN_ADDR", "127.0.0.1:8080")

	// Encryption key for secrets at rest (AES-256-GCM)
	encKey, createdEnc, err := gecrypto.LoadOrCreateKey(
		os.Getenv("GEOHOST_ENCRYPTION_KEY"),
		filepath.Join(dataDir, ".geohost.key"),
	)
	if err != nil {
		return nil, fmt.Errorf("loading encryption key: %w", err)
	}
	if createdEnc {
		log.Printf("config: generated new master encryption key at %s (mode 0600); back this file up or set GEOHOST_ENCRYPTION_KEY",
			filepath.Join(dataDir, ".geohost.key"))
	}

	// Analytics HMAC secret (never hardcoded)
	analyticsSecret := os.Getenv("GEOHOST_ANALYTICS_SECRET")
	if analyticsSecret == "" {
		secretBytes, createdSalt, err := gecrypto.LoadOrCreateKey("", filepath.Join(dataDir, ".analytics.key"))
		if err != nil {
			return nil, fmt.Errorf("loading analytics secret: %w", err)
		}
		analyticsSecret = fmt.Sprintf("%x", secretBytes)
		if createdSalt {
			log.Printf("config: generated new analytics HMAC key at %s (mode 0600)",
				filepath.Join(dataDir, ".analytics.key"))
		}
	}

	githubRedirect := getEnv("GITHUB_REDIRECT_URL", publicURL+"/auth/github/callback")
	cookieSecure := getEnvBool("GEOHOST_COOKIE_SECURE", strings.HasPrefix(publicURL, "https://"))

	return &Config{
		DBPath:              dbPath,
		DataDir:             dataDir,
		ListenAddr:          listenAddr,
		BaseDomain:          baseDomain,
		AppsBaseDomain:      getEnv("APPS_BASE_DOMAIN", baseDomain),
		PublicURL:           publicURL,
		MaxUploadBytes:      getEnvInt64("GEOHOST_MAX_UPLOAD_BYTES", 50*1024*1024),
		MaxExtractedBytes:   getEnvInt64("GEOHOST_MAX_EXTRACTED_BYTES", 200*1024*1024),
		MaxExtractFiles:     int(getEnvInt64("GEOHOST_MAX_EXTRACT_FILES", 5000)),
		AnalyticsSecret:     analyticsSecret,
		EncryptionKey:       encKey,
		GoogleClientID:      getEnv("GOOGLE_CLIENT_ID", ""),
		GitHubClientID:      getEnv("GITHUB_CLIENT_ID", ""),
		GitHubClientSecret:  getEnv("GITHUB_CLIENT_SECRET", ""),
		GitHubRedirectURL:   githubRedirect,
		GitHubWebhookSecret: getEnv("GITHUB_WEBHOOK_SECRET", ""),
		CookieSecure:        cookieSecure,
		EnableDocker:        getEnvBool("GEOHOST_ENABLE_DOCKER", true),
		DockerNetwork:       getEnv("GEOHOST_DOCKER_NETWORK", "geohost-apps"),
		DockerRuntime:       getEnv("GEOHOST_DOCKER_RUNTIME", ""),
		MaxConcurrentBuilds: int(getEnvInt64("GEOHOST_MAX_CONCURRENT_BUILDS", 2)),
		BuildTimeout:        time.Duration(getEnvInt64("GEOHOST_BUILD_TIMEOUT_SEC", 300)) * time.Second,
		ContainerMemMB:      getEnvInt64("GEOHOST_CONTAINER_MEM_MB", 256),
		ContainerCPUs:       getEnv("GEOHOST_CONTAINER_CPUS", "0.5"),
		ContainerPIDs:       getEnvInt64("GEOHOST_CONTAINER_PIDS", 128),
		PortRangeStart:      int(getEnvInt64("GEOHOST_PORT_RANGE_START", 12000)),
		PortRangeEnd:        int(getEnvInt64("GEOHOST_PORT_RANGE_END", 19999)),
		MaxProjectsPerUser:  int(getEnvInt64("GEOHOST_MAX_PROJECTS_PER_USER", 25)),
		MaxEnvVarsPerProj:   int(getEnvInt64("GEOHOST_MAX_ENV_VARS_PER_PROJECT", 100)),
		MaxDomainsPerProj:   int(getEnvInt64("GEOHOST_MAX_DOMAINS_PER_PROJECT", 10)),
	}, nil
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

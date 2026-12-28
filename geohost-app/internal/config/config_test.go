package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigLoadAndHelpers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GEOHOST_DATA_DIR", dir)
	t.Setenv("GEOHOST_DB_PATH", filepath.Join(dir, "test.db"))
	t.Setenv("GEOHOST_BASE_DOMAIN", "example.test")
	t.Setenv("GEOHOST_PUBLIC_URL", "https://example.test")
	t.Setenv("GEOHOST_ENCRYPTION_KEY", "")
	t.Setenv("GEOHOST_ANALYTICS_SECRET", "")
	t.Setenv("GEOHOST_ENABLE_DOCKER", "true")
	t.Setenv("GEOHOST_CONTAINER_MEM_MB", "512")
	t.Setenv("GEOHOST_CONTAINER_CPUS", "0.5")
	t.Setenv("GEOHOST_BUILD_TIMEOUT_SEC", "120")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() failed: %v", err)
	}
	if cfg.BaseDomain != "example.test" || !cfg.EnableDocker || cfg.ContainerMemMB != 512 || !cfg.CookieSecure {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if _, err := os.Stat(filepath.Join(dir, ".geohost.key")); err != nil {
		t.Fatalf("expected auto-generated encryption key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".analytics.key")); err != nil {
		t.Fatalf("expected auto-generated analytics key: %v", err)
	}

	// Reloading reuses persisted keys
	if cfg2, err := Load(); err != nil || string(cfg2.EncryptionKey) != string(cfg.EncryptionKey) {
		t.Fatalf("expected stable reloaded key, err=%v", err)
	}

	// Fallback behavior on invalid numeric/bool values
	t.Setenv("GEOHOST_CONTAINER_MEM_MB", "notanumber")
	t.Setenv("GEOHOST_ENABLE_DOCKER", "maybe")
	if got := getEnvInt64("GEOHOST_CONTAINER_MEM_MB", 99); got != 99 {
		t.Fatalf("expected fallback int64 99, got %d", got)
	}
	if got := getEnvInt64("GEOHOST_MISSING_KEY", 42); got != 42 {
		t.Fatalf("expected fallback int64 42, got %d", got)
	}
	if got := getEnvBool("GEOHOST_ENABLE_DOCKER", true); !got {
		t.Fatal("expected fallback bool true")
	}
	t.Setenv("GEOHOST_ENABLE_DOCKER", "0")
	if getEnvBool("GEOHOST_ENABLE_DOCKER", true) {
		t.Fatal("expected false for '0'")
	}
	t.Setenv("GEOHOST_ENABLE_DOCKER", "yes")
	if !getEnvBool("GEOHOST_ENABLE_DOCKER", false) {
		t.Fatal("expected true for 'yes'")
	}
}

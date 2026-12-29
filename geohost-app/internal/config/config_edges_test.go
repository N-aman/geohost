package config

import "testing"

func TestConfigBoolAndKeyEdges(t *testing.T) {
	t.Setenv("GEOHOST_COOKIE_SECURE", "off")
	if getEnvBool("GEOHOST_COOKIE_SECURE", true) {
		t.Fatal("expected false for off")
	}
	t.Setenv("GEOHOST_COOKIE_SECURE", "on")
	if !getEnvBool("GEOHOST_COOKIE_SECURE", false) {
		t.Fatal("expected true for on")
	}
	t.Setenv("GEOHOST_COOKIE_SECURE", "0")
	if getEnvBool("GEOHOST_COOKIE_SECURE", true) {
		t.Fatal("expected false for 0")
	}
	t.Setenv("GEOHOST_COOKIE_SECURE", "1")
	if !getEnvBool("GEOHOST_COOKIE_SECURE", false) {
		t.Fatal("expected true for 1")
	}
	t.Setenv("GEOHOST_MAX_UPLOAD_BYTES", "-5")
	if got := getEnvInt64("GEOHOST_MAX_UPLOAD_BYTES", 77); got != 77 {
		t.Fatalf("expected fallback 77 for negative int64, got %d", got)
	}
}

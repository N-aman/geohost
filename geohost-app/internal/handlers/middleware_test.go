package handlers

import (
	"net/http"
	"testing"
)

func TestVerifySameOrigin(t *testing.T) {
	reqSame, _ := http.NewRequest(http.MethodPost, "https://geohost.site/api/v1/deploy/inline", nil)
	reqSame.Host = "geohost.site"
	reqSame.Header.Set("Origin", "https://geohost.site")
	if !VerifySameOrigin(reqSame) {
		t.Fatal("expected same-origin request to pass")
	}

	reqEvil, _ := http.NewRequest(http.MethodPost, "https://geohost.site/api/v1/deploy/inline", nil)
	reqEvil.Host = "geohost.site"
	reqEvil.Header.Set("Origin", "https://evil-attacker.example")
	if VerifySameOrigin(reqEvil) {
		t.Fatal("expected cross-origin request to be blocked")
	}

	reqNoHdr, _ := http.NewRequest(http.MethodPost, "https://geohost.site/api/v1/deploy/inline", nil)
	reqNoHdr.Host = "geohost.site"
	if !VerifySameOrigin(reqNoHdr) {
		t.Fatal("expected request without Origin/Referer to pass (protected by SameSite=Lax)")
	}
}

func TestHasScope(t *testing.T) {
	if !hasScope("deploy,read", "deploy") {
		t.Fatal("expected deploy scope to match")
	}
	if hasScope("read", "deploy") {
		t.Fatal("expected read-only token to fail deploy check")
	}
	if !hasScope("*", "admin") {
		t.Fatal("expected wildcard scope to match")
	}
}

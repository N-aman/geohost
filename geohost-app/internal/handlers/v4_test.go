package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVerifyCustomDomainAskHandlerSecurity(t *testing.T) {
	h := VerifyCustomDomainAskHandler(nil, "geohost.site")

	// 1. Non-loopback caller is rejected
	req := httptest.NewRequest(http.MethodGet, "/internal/verify-custom-domain?domain=example.com", nil)
	req.RemoteAddr = "203.0.113.10:44444"
	rr := httptest.NewRecorder()
	h(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for remote caller, got %d", rr.Code)
	}

	// 2. Base domain & wildcard subdomains are rejected on public custom-domain TLS
	for _, d := range []string{"geohost.site", "app.geohost.site", "admin.geohost.site"} {
		req = httptest.NewRequest(http.MethodGet, "/internal/verify-custom-domain?domain="+d, nil)
		req.RemoteAddr = "127.0.0.1:54321"
		rr = httptest.NewRecorder()
		h(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %q, got %d", d, rr.Code)
		}
	}

	// 3. Invalid domain / raw IP rejected
	for _, d := range []string{"", "140.245.15.139", "not_a_domain"} {
		req = httptest.NewRequest(http.MethodGet, "/internal/verify-custom-domain?domain="+d, nil)
		req.RemoteAddr = "127.0.0.1:54321"
		rr = httptest.NewRecorder()
		h(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid domain %q, got %d", d, rr.Code)
		}
	}
}

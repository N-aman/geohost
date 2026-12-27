package edgeproxy

import (
	"net/http"
	"testing"

	"geohost/internal/deploy"
)

func TestRoutingStoreRedirectsAndHeaders(t *testing.T) {
	cfg, err := deploy.ParseGeoHostTOML(`
[[redirects]]
from = "/docs"
to = "https://docs.geohost.site"
status = 301

[[redirects]]
from = "/old/*"
to = "/v2/:splat"
status = 302

[[headers]]
path = "/api/*"
X-App = "geohost"
Cache-Control = "no-store"
`)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	rs := NewRoutingStore()
	rs.Set(7, cfg)

	if dest, code, ok := rs.MatchRedirect(7, "/docs"); !ok || dest != "https://docs.geohost.site" || code != 301 {
		t.Fatalf("unexpected /docs redirect: ok=%v dest=%q code=%d", ok, dest, code)
	}
	if dest, code, ok := rs.MatchRedirect(7, "/old/pricing/pro"); !ok || dest != "/v2/pricing/pro" || code != 302 {
		t.Fatalf("unexpected splat redirect: ok=%v dest=%q code=%d", ok, dest, code)
	}
	if _, _, ok := rs.MatchRedirect(7, "/home"); ok {
		t.Fatalf("expected /home not redirected")
	}

	hdr := http.Header{}
	rs.ApplyCustomHeaders(7, "/api/health", hdr)
	if hdr.Get("X-App") != "geohost" || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected applied headers: %+v", hdr)
	}
}

package deploy

import (
	"strings"
	"testing"
)

func TestParseGeoHostTOMLValid(t *testing.T) {
	sample := `
# GeoHost config
[build]
install = "npm ci"
command = "npm run build"
output_dir = "dist"

[runtime]
start = "node server.js"
port = 3000

[[redirects]]
from = "/docs"
to = "https://docs.geohost.site"
status = 301

[[redirects]]
from = "/old/*"
to = "/new/:splat"
status = 302

[[headers]]
path = "/api/*"
"X-App-Env" = "prod"
Cache-Control = "no-store"

[[crons]]
schedule = "0 * * * *"
path = "/api/cron"
method = "POST"
`
	cfg, err := ParseGeoHostTOML(sample)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if cfg.Build.Command != "npm run build" || cfg.Build.OutputDir != "dist" {
		t.Fatalf("unexpected build cfg: %+v", cfg.Build)
	}
	if cfg.Runtime.Port != 3000 || cfg.Runtime.Start != "node server.js" {
		t.Fatalf("unexpected runtime cfg: %+v", cfg.Runtime)
	}
	if len(cfg.Redirects) != 2 || cfg.Redirects[0].Status != 301 || cfg.Redirects[1].To != "/new/:splat" {
		t.Fatalf("unexpected redirects: %+v", cfg.Redirects)
	}
	if len(cfg.Headers) != 1 || cfg.Headers[0].Headers["X-App-Env"] != "prod" {
		t.Fatalf("unexpected headers: %+v", cfg.Headers)
	}
	if len(cfg.Crons) != 1 || cfg.Crons[0].Method != "POST" {
		t.Fatalf("unexpected crons: %+v", cfg.Crons)
	}
}

func TestParseGeoHostTOMLSecurityRejections(t *testing.T) {
	cases := []struct {
		name string
		toml string
	}{
		{"js redirect", "[[redirects]]\nfrom = \"/x\"\nto = \"javascript:alert(1)\"\n"},
		{"protocol relative redirect", "[[redirects]]\nfrom = \"/x\"\nto = \"//evil.com\"\n"},
		{"reserved header", "[[headers]]\npath = \"/*\"\nX-GeoHost-Track = \"canary\"\n"},
		{"hsts override", "[[headers]]\npath = \"/*\"\nStrict-Transport-Security = \"max-age=0\"\n"},
		{"traversal output_dir", "[build]\noutput_dir = \"../secret\"\n"},
		{"bad port", "[runtime]\nport = 99999\n"},
		{"bad redirect status", "[[redirects]]\nfrom = \"/a\"\nto = \"/b\"\nstatus = 200\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseGeoHostTOML(tc.toml); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
	// Oversize protection
	if _, err := ParseGeoHostTOML(strings.Repeat("#", MaxConfigBytes+1)); err == nil {
		t.Fatalf("expected oversize config rejected")
	}
}

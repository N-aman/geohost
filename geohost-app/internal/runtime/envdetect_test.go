package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectEnvVars(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, ".env.example"), []byte(`
# Copy this file to .env.local

# FRED macro API key
FRED_API_KEY=

# Upstash Redis REST
UPSTASH_REDIS_REST_URL=https://example.upstash.io
NODE_ENV=development
`), 0o644)

	_ = os.MkdirAll(filepath.Join(dir, "app", "api", "quote"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "app", "api", "quote", "route.ts"), []byte(`
export async function GET() {
  const key = process.env.ALPACA_API_KEY;
  const secret = process.env["ALPACA_SECRET_KEY"];
  const port = process.env.PORT;
  const fred = process.env.FRED_API_KEY;
  return { key, secret, port, fred };
}
`), 0o644)

	_ = os.MkdirAll(filepath.Join(dir, "node_modules", "ignored-pkg"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "node_modules", "ignored-pkg", "index.js"), []byte(`const x = process.env.SHOULD_BE_IGNORED;`), 0o644)

	_ = os.WriteFile(filepath.Join(dir, "main.py"), []byte(`
import os
db = os.getenv("DATABASE_URL")
tok = os.environ["STRIPE_KEY"]
`), 0o644)

	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte(`
package main
import "os"
func main() { _ = os.Getenv("S3_BUCKET"); _ = os.Getenv("NODE_ENV") }
`), 0o644)

	vars := DetectEnvVars(dir)
	byKey := map[string]DetectedEnvVar{}
	for _, v := range vars {
		byKey[v.Key] = v
	}

	for _, want := range []string{"FRED_API_KEY", "UPSTASH_REDIS_REST_URL", "ALPACA_API_KEY", "ALPACA_SECRET_KEY", "DATABASE_URL", "STRIPE_KEY", "S3_BUCKET"} {
		if _, ok := byKey[want]; !ok {
			t.Fatalf("expected detected env var %q, got %+v", want, vars)
		}
	}
	if byKey["FRED_API_KEY"].Source != "env.example" || byKey["FRED_API_KEY"].Description != "FRED macro API key" {
		t.Fatalf("unexpected FRED metadata: %+v", byKey["FRED_API_KEY"])
	}
	if byKey["UPSTASH_REDIS_REST_URL"].Example != "https://example.upstash.io" {
		t.Fatalf("unexpected example value: %+v", byKey["UPSTASH_REDIS_REST_URL"])
	}
	if byKey["ALPACA_API_KEY"].Source != "code" {
		t.Fatalf("expected code source for ALPACA_API_KEY, got %+v", byKey["ALPACA_API_KEY"])
	}
	for _, forbidden := range []string{"NODE_ENV", "PORT", "SHOULD_BE_IGNORED"} {
		if _, ok := byKey[forbidden]; ok {
			t.Fatalf("did not expect %q in detected vars: %+v", forbidden, vars)
		}
	}
}

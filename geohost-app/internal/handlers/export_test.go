package handlers

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

func TestBuildPortableExportZip(t *testing.T) {
	p := &db.ProjectDetail{
		ID:            1,
		Subdomain:     "demo-app",
		ProjectType:   "dynamic",
		ContainerPort: 3000,
		StartCommand:  "npm run start",
	}
	svcs := []db.ProjectService{{ServiceType: "postgres"}, {ServiceType: "redis"}}
	data, err := BuildPortableExportZip(p, []string{"ALPACA_API_KEY"}, []runtime.DetectedEnvVar{{Key: "FRED_API_KEY"}}, svcs)
	if err != nil {
		t.Fatalf("BuildPortableExportZip failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		files[f.Name] = string(b)
	}
	for _, want := range []string{"docker-compose.yml", ".env.example", "Dockerfile", "geohost-manifest.json", "README.md"} {
		if _, ok := files[want]; !ok {
			t.Fatalf("missing %q in export zip", want)
		}
	}
	if !strings.Contains(files["docker-compose.yml"], "postgres:16-alpine") || !strings.Contains(files["docker-compose.yml"], "redis:7-alpine") {
		t.Fatalf("expected sidecars in docker-compose.yml:\n%s", files["docker-compose.yml"])
	}
	if !strings.Contains(files[".env.example"], "ALPACA_API_KEY=\n") || !strings.Contains(files[".env.example"], "FRED_API_KEY=\n") {
		t.Fatalf("expected empty secret placeholders only in .env.example:\n%s", files[".env.example"])
	}
}

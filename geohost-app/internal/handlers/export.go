package handlers

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"geohost/internal/db"
	"geohost/internal/runtime"
)

// BuildPortableExportZip generates a zero-lock-in docker-compose.yml + Dockerfile
// + .env.example + manifest bundle without ever exposing encrypted secret values.
func BuildPortableExportZip(p *db.ProjectDetail, envKeys []string, detected []runtime.DetectedEnvVar, services []db.ProjectService) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	writeFile := func(name, content string) error {
		f, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = f.Write([]byte(content))
		return err
	}

	port := p.ContainerPort
	if port <= 0 {
		port = 3000
	}

	hasPG := false
	hasRedis := false
	for _, s := range services {
		if s.ServiceType == "postgres" {
			hasPG = true
		}
		if s.ServiceType == "redis" {
			hasRedis = true
		}
	}

	// 1. docker-compose.yml
	var compose strings.Builder
	compose.WriteString("services:\n")
	compose.WriteString("  app:\n")
	compose.WriteString("    build: .\n")
	compose.WriteString(fmt.Sprintf("    container_name: %s\n", p.Subdomain))
	compose.WriteString("    restart: unless-stopped\n")
	compose.WriteString("    env_file:\n      - .env\n")
	compose.WriteString(fmt.Sprintf("    ports:\n      - \"127.0.0.1:%d:%d\"\n", port, port))
	if hasPG || hasRedis {
		compose.WriteString("    depends_on:\n")
		if hasPG {
			compose.WriteString("      postgres:\n        condition: service_healthy\n")
		}
		if hasRedis {
			compose.WriteString("      redis:\n        condition: service_healthy\n")
		}
	}
	if hasPG {
		compose.WriteString(`
  postgres:
    image: postgres:16-alpine
    restart: unless-stopped
    environment:
      POSTGRES_DB: app
      POSTGRES_USER: geohost
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:-changeme}
    volumes:
      - pgdata:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U geohost -d app"]
      interval: 5s
      timeout: 3s
      retries: 10
`)
	}
	if hasRedis {
		compose.WriteString(`
  redis:
    image: redis:7-alpine
    restart: unless-stopped
    command: ["redis-server", "--appendonly", "yes", "--requirepass", "${REDIS_PASSWORD:-changeme}"]
    volumes:
      - redisdata:/data
    healthcheck:
      test: ["CMD", "redis-cli", "ping"]
      interval: 5s
      timeout: 3s
      retries: 10
`)
	}
	if hasPG || hasRedis {
		compose.WriteString("\nvolumes:\n")
		if hasPG {
			compose.WriteString("  pgdata:\n")
		}
		if hasRedis {
			compose.WriteString("  redisdata:\n")
		}
	}
	if err := writeFile("docker-compose.yml", compose.String()); err != nil {
		return nil, err
	}

	// 2. .env.example (KEY names ONLY — zero encrypted secret values!)
	seen := map[string]bool{}
	allKeys := make([]string, 0, len(envKeys)+len(detected))
	for _, k := range envKeys {
		if !seen[k] {
			seen[k] = true
			allKeys = append(allKeys, k)
		}
	}
	for _, dv := range detected {
		if !seen[dv.Key] {
			seen[dv.Key] = true
			allKeys = append(allKeys, dv.Key)
		}
	}
	sort.Strings(allKeys)
	var envEx strings.Builder
	envEx.WriteString("# Copy to .env and fill in your secret values.\n")
	envEx.WriteString("# GeoHost NEVER exports decrypted secrets in portability bundles.\n")
	envEx.WriteString(fmt.Sprintf("PORT=%d\n", port))
	for _, k := range allKeys {
		if k == "PORT" {
			continue
		}
		envEx.WriteString(k + "=\n")
	}
	if err := writeFile(".env.example", envEx.String()); err != nil {
		return nil, err
	}

	// 3. Dockerfile hint (generated for detected Node/Next/Python/Go if no custom Dockerfile)
	df, dfErr := runtime.GenerateDockerfile(runtime.DetectedProject{
		Type:          p.ProjectType,
		Framework:     "nextjs",
		BuildCommand:  p.BuildCommand,
		StartCommand:  p.StartCommand,
		ContainerPort: port,
	}, port, p.StartCommand)
	if dfErr != nil {
		df = "# Place your repository Dockerfile here.\n"
	}
	if p.ProjectType == "static" {
		df = "FROM nginx:1.27-alpine\nCOPY . /usr/share/nginx/html\nEXPOSE 80\n"
	}
	if err := writeFile("Dockerfile", df); err != nil {
		return nil, err
	}

	// 4. geohost-manifest.json
	manifest, _ := json.MarshalIndent(map[string]any{
		"subdomain":       p.Subdomain,
		"project_type":    p.ProjectType,
		"source_type":     p.SourceType,
		"repo_url":        p.RepoURL,
		"repo_branch":     p.RepoBranch,
		"build_command":   p.BuildCommand,
		"install_command": p.InstallCommand,
		"start_command":   p.StartCommand,
		"output_dir":      p.OutputDir,
		"container_port":  port,
		"env_keys":        allKeys,
		"services":        []string{},
	}, "", "  ")
	if err := writeFile("geohost-manifest.json", string(manifest)+"\n"); err != nil {
		return nil, err
	}

	// 5. README.md
	readme := fmt.Sprintf("# %s — Portable Stack Bundle\n\nExported from **GeoHost** with zero vendor lock-in.\n\n## Run Anywhere in 10 Seconds\n\n```bash\ncp .env.example .env\n# Fill in your secret values in .env\ndocker compose up --build -d\n```\n\nYour app will be live on `http://127.0.0.1:%d`.\n", p.Subdomain, port)
	if err := writeFile("README.md", readme); err != nil {
		return nil, err
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func handleProjectExport(deps APIv1Deps, w http.ResponseWriter, r *http.Request, p *db.ProjectDetail) {
	if r.Method != http.MethodGet {
		WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	meta, _ := deps.DB.ListEnvVarMeta(p.ID)
	keys := make([]string, 0, len(meta))
	for _, m := range meta {
		keys = append(keys, m.Key)
	}
	var detected []runtime.DetectedEnvVar
	if raw, err := deps.DB.GetDetectedEnvVars(p.ID); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &detected)
	}
	svcs, _ := deps.DB.ListProjectServices(p.ID)

	zipBytes, err := BuildPortableExportZip(p, keys, detected, svcs)
	if err != nil {
		WriteJSONError(w, http.StatusInternalServerError, "failed building export bundle")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-geohost-export.zip"`, p.Subdomain))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(zipBytes)
}

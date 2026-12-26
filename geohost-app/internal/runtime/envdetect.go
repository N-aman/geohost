package runtime

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// DetectedEnvVar represents an environment variable referenced by a repository's
// .env example template or source code, including detected fallback aliases and optionality.
type DetectedEnvVar struct {
	Key         string   `json:"key"`
	Description string   `json:"description,omitempty"`
	Source      string   `json:"source"` // "env.example" | "code"
	Example     string   `json:"example,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
	Optional    bool     `json:"optional,omitempty"`
}

var (
	envKeyRegex   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,127}$`)
	jsEnvDotRe    = regexp.MustCompile(`\bprocess\.env\.([A-Z][A-Z0-9_]{1,127})\b`)
	jsEnvBrackRe  = regexp.MustCompile(`\bprocess\.env\[["']([A-Z][A-Z0-9_]{1,127})["']\]`)
	jsEnvAliasRe  = regexp.MustCompile(`process\.env\.([A-Z][A-Z0-9_]{1,127})\s*\|\|\s*process\.env\.([A-Z][A-Z0-9_]{1,127})`)
	jsEnvTernRe   = regexp.MustCompile(`process\.env\.([A-Z][A-Z0-9_]{1,127})\s*\?`)
	jsEnvDefRe    = regexp.MustCompile(`process\.env\.([A-Z][A-Z0-9_]{1,127})\s*(?:\|\||\?\?)\s*["'\x60][^"'\x60]*["'\x60]`)
	pyEnvRe       = regexp.MustCompile(`\bos\.(?:getenv|environ\.get)\(["']([A-Z][A-Z0-9_]{1,127})["']`)
	pyEnvBrackRe  = regexp.MustCompile(`\bos\.environ\[["']([A-Z][A-Z0-9_]{1,127})["']\]`)
	goEnvRe       = regexp.MustCompile(`\bos\.(?:Getenv|LookupEnv)\(["']([A-Z][A-Z0-9_]{1,127})["']`)
)

var ignoredEnvKeys = map[string]bool{
	"NODE_ENV": true, "PORT": true, "HOSTNAME": true, "HOST": true,
	"PATH": true, "HOME": true, "PWD": true, "USER": true, "SHELL": true,
	"TERM": true, "TZ": true, "LANG": true, "LC_ALL": true, "TMPDIR": true,
	"CI": true, "DEBUG": true, "LOG_LEVEL": true, "VERBOSE": true,
	"NEXT_RUNTIME": true, "NEXT_TELEMETRY_DISABLED": true, "NEXT_PHASE": true,
	"VERCEL": true, "VERCEL_ENV": true, "VERCEL_URL": true, "VERCEL_REGION": true,
	"VERCEL_GIT_COMMIT_SHA": true, "NETLIFY": true, "RAILWAY_ENVIRONMENT": true,
	"RENDER": true, "FLY_APP_NAME": true, "DYNO": true,
	"VITEST": true, "JEST_WORKER_ID": true, "PLAYWRIGHT": true,
	"GOPATH": true, "GOROOT": true, "GOOS": true, "GOARCH": true,
}

var skipScanDirs = map[string]bool{
	".git": true, "node_modules": true, ".next": true, "dist": true,
	"build": true, "out": true, "vendor": true, "__pycache__": true,
	".venv": true, "venv": true, "tests": true, "test": true,
	"__tests__": true, "fixtures": true, "coverage": true,
}

var scanExts = map[string]bool{
	".js": true, ".jsx": true, ".ts": true, ".tsx": true,
	".mjs": true, ".cjs": true, ".py": true, ".go": true,
}

// DetectEnvVars scans sourceDir for environment variables declared in .env example
// files or referenced directly in application source code, grouping fallback aliases
// (e.g. ALPACA_API_KEY || APCA_API_KEY_ID) and flagging optional keys.
func DetectEnvVars(sourceDir string) []DetectedEnvVar {
	found := make(map[string]DetectedEnvVar)
	aliasParent := make(map[string]string) // fallback alias -> primary key

	// 1. Parse .env template files first (richer metadata + comments)
	for _, name := range []string{".env.example", ".env.local.example", ".env.sample", ".env.template"} {
		path := filepath.Join(sourceDir, name)
		parseEnvExampleFile(path, found)
	}

	// 2. Lightweight source scan for process.env / os.getenv / os.Getenv
	filesScanned := 0
	const maxFiles = 350
	const maxFileSize = 256 * 1024

	_ = filepath.WalkDir(sourceDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != sourceDir && skipScanDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		if filesScanned >= maxFiles || len(found) >= 60 {
			return filepath.SkipAll
		}
		lowerName := strings.ToLower(d.Name())
		if strings.Contains(lowerName, ".test.") || strings.Contains(lowerName, ".spec.") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(lowerName))
		if !scanExts[ext] {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 || info.Size() > maxFileSize {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		filesScanned++
		text := string(data)
		lowerText := strings.ToLower(text)

		var regexes []*regexp.Regexp
		switch ext {
		case ".py":
			regexes = []*regexp.Regexp{pyEnvRe, pyEnvBrackRe}
		case ".go":
			regexes = []*regexp.Regexp{goEnvRe}
		default:
			regexes = []*regexp.Regexp{jsEnvDotRe, jsEnvBrackRe}
			// Detect alias chains: process.env.PRIMARY || process.env.FALLBACK
			for _, m := range jsEnvAliasRe.FindAllStringSubmatch(text, -1) {
				if len(m) >= 3 && !shouldIgnoreEnvKey(m[1]) && !shouldIgnoreEnvKey(m[2]) && m[1] != m[2] {
					if _, exists := aliasParent[m[2]]; !exists {
						aliasParent[m[2]] = m[1]
					}
				}
			}
		}

		optionalInFile := make(map[string]bool)
		if ext != ".py" && ext != ".go" {
			for _, m := range jsEnvTernRe.FindAllStringSubmatch(text, -1) {
				if len(m) >= 2 {
					optionalInFile[m[1]] = true
				}
			}
			for _, m := range jsEnvDefRe.FindAllStringSubmatch(text, -1) {
				if len(m) >= 2 {
					optionalInFile[m[1]] = true
				}
			}
		}

		for _, re := range regexes {
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				if len(m) < 2 {
					continue
				}
				k := m[1]
				if shouldIgnoreEnvKey(k) {
					continue
				}
				ev, exists := found[k]
				if !exists {
					ev = DetectedEnvVar{
						Key:    k,
						Source: "code",
					}
				}
				if optionalInFile[k] {
					ev.Optional = true
				}
				// Check if file comment explicitly labels this key optional
				kl := strings.ToLower(k)
				if idx := strings.Index(lowerText, kl); idx >= 0 {
					end := idx + len(kl) + 80
					if end > len(lowerText) {
						end = len(lowerText)
					}
					if strings.Contains(lowerText[idx:end], "optional") {
						ev.Optional = true
					}
				}
				found[k] = ev
			}
		}
		return nil
	})

	// Fold fallback aliases into primary entry (e.g. APCA_API_KEY_ID -> ALPACA_API_KEY.Aliases)
	for alias, primary := range aliasParent {
		pEv, pOK := found[primary]
		if !pOK {
			continue
		}
		if _, isAliasAlsoPrimary := aliasParent[primary]; isAliasAlsoPrimary {
			continue
		}
		already := false
		for _, a := range pEv.Aliases {
			if a == alias {
				already = true
				break
			}
		}
		if !already {
			pEv.Aliases = append(pEv.Aliases, alias)
			sort.Strings(pEv.Aliases)
			found[primary] = pEv
		}
		delete(found, alias)
	}

	out := make([]DetectedEnvVar, 0, len(found))
	for _, v := range found {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Optional != out[j].Optional {
			return !out[i].Optional // required before optional
		}
		if out[i].Source != out[j].Source {
			return out[i].Source == "env.example"
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

// IsEnvVarSatisfied returns true if key or any of its fallback aliases is configured.
func IsEnvVarSatisfied(ev DetectedEnvVar, configured map[string]bool) bool {
	if configured[ev.Key] {
		return true
	}
	for _, a := range ev.Aliases {
		if configured[a] {
			return true
		}
	}
	return false
}

func parseEnvExampleFile(path string, found map[string]DetectedEnvVar) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	var pendingComment string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			pendingComment = ""
			continue
		}
		if strings.HasPrefix(line, "#") {
			comment := strings.TrimSpace(strings.TrimLeft(line, "#"))
			if comment != "" && !strings.HasPrefix(strings.ToLower(comment), "copy this file") {
				pendingComment = comment
			}
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.Index(line, "=")
		if idx <= 0 {
			pendingComment = ""
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.Trim(strings.TrimSpace(line[idx+1:]), `"'`)
		if !envKeyRegex.MatchString(key) || shouldIgnoreEnvKey(key) {
			pendingComment = ""
			continue
		}
		if _, exists := found[key]; !exists {
			ev := DetectedEnvVar{
				Key:         key,
				Description: pendingComment,
				Source:      "env.example",
				Optional:    strings.Contains(strings.ToLower(pendingComment), "optional"),
			}
			if val != "" && len(val) <= 80 {
				ev.Example = val
			}
			found[key] = ev
		}
		pendingComment = ""
	}
}

func shouldIgnoreEnvKey(k string) bool {
	if ignoredEnvKeys[k] {
		return true
	}
	if strings.HasPrefix(k, "NEXT_PRIVATE_") || strings.HasPrefix(k, "__NEXT_") || strings.HasPrefix(k, "NPM_") || strings.HasPrefix(k, "VERCEL_") || strings.HasPrefix(k, "PLAYWRIGHT_") {
		return true
	}
	return false
}

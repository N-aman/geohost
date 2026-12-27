package deploy

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	MaxConfigBytes       = 64 * 1024
	MaxRedirectRules     = 64
	MaxHeaderRules       = 32
	MaxHeadersPerRule    = 16
	MaxCronRulesInConfig = 16
)

// GeoHostConfig represents a validated, parsed geohost.toml config-as-code file.
type GeoHostConfig struct {
	Build     BuildConfig    `json:"build"`
	Runtime   RuntimeConfig  `json:"runtime"`
	Redirects []RedirectRule `json:"redirects"`
	Headers   []HeaderRule   `json:"headers"`
	Crons     []CronRule     `json:"crons"`
}

type BuildConfig struct {
	Install   string `json:"install,omitempty"`
	Command   string `json:"command,omitempty"`
	OutputDir string `json:"output_dir,omitempty"`
}

type RuntimeConfig struct {
	Start string `json:"start,omitempty"`
	Port  int    `json:"port,omitempty"`
}

type RedirectRule struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status int    `json:"status"` // 301, 302, 307, 308
}

type HeaderRule struct {
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers"`
}

type CronRule struct {
	Schedule string `json:"schedule"`
	Path     string `json:"path"`
	Method   string `json:"method"`
}

var blockedCustomHeaders = map[string]bool{
	"host":                      true,
	"content-length":            true,
	"transfer-encoding":         true,
	"connection":                true,
	"set-cookie":                true,
	"strict-transport-security": true,
	"x-request-id":              true,
	"upgrade":                   true,
}

// ParseGeoHostTOML parses a strict, safe subset of TOML for geohost.toml with
// zero third-party dependencies.
func ParseGeoHostTOML(raw string) (*GeoHostConfig, error) {
	if len(raw) > MaxConfigBytes {
		return nil, fmt.Errorf("geohost.toml exceeds %d bytes", MaxConfigBytes)
	}
	cfg := &GeoHostConfig{
		Redirects: []RedirectRule{},
		Headers:   []HeaderRule{},
		Crons:     []CronRule{},
	}

	section := ""
	lines := strings.Split(raw, "\n")
	for i, orig := range lines {
		lineNum := i + 1
		line := stripTOMLComment(orig)
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Array-of-tables headers [[...]]
		if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
			name := strings.ToLower(strings.TrimSpace(line[2 : len(line)-2]))
			section = "[[" + name + "]]"
			switch name {
			case "redirects":
				if len(cfg.Redirects) >= MaxRedirectRules {
					return nil, fmt.Errorf("line %d: too many [[redirects]] rules (max %d)", lineNum, MaxRedirectRules)
				}
				cfg.Redirects = append(cfg.Redirects, RedirectRule{Status: 302})
			case "headers":
				if len(cfg.Headers) >= MaxHeaderRules {
					return nil, fmt.Errorf("line %d: too many [[headers]] rules (max %d)", lineNum, MaxHeaderRules)
				}
				cfg.Headers = append(cfg.Headers, HeaderRule{Headers: map[string]string{}})
			case "crons":
				if len(cfg.Crons) >= MaxCronRulesInConfig {
					return nil, fmt.Errorf("line %d: too many [[crons]] rules (max %d)", lineNum, MaxCronRulesInConfig)
				}
				cfg.Crons = append(cfg.Crons, CronRule{Method: "GET"})
			default:
				return nil, fmt.Errorf("line %d: unknown section [[%s]]", lineNum, name)
			}
			continue
		}

		// Standard table headers [...]
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name := strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			switch name {
			case "build", "runtime":
				section = name
			default:
				return nil, fmt.Errorf("line %d: unknown section [%s]", lineNum, name)
			}
			continue
		}

		// key = value
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("line %d: expected key = value", lineNum)
		}
		key := strings.TrimSpace(line[:eq])
		key = unquoteTOMLKey(key)
		valRaw := strings.TrimSpace(line[eq+1:])
		if key == "" {
			return nil, fmt.Errorf("line %d: empty key", lineNum)
		}
		if strings.ContainsAny(key, "\r\n\x00") {
			return nil, fmt.Errorf("line %d: invalid characters in key", lineNum)
		}

		switch section {
		case "build":
			v, err := parseTOMLString(valRaw)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum, err)
			}
			switch strings.ToLower(key) {
			case "install":
				cfg.Build.Install = v
			case "command":
				cfg.Build.Command = v
			case "output_dir":
				if strings.Contains(v, "..") || strings.HasPrefix(v, "/") {
					return nil, fmt.Errorf("line %d: output_dir must be a safe relative path", lineNum)
				}
				cfg.Build.OutputDir = v
			}

		case "runtime":
			switch strings.ToLower(key) {
			case "start":
				v, err := parseTOMLString(valRaw)
				if err != nil {
					return nil, fmt.Errorf("line %d: %w", lineNum, err)
				}
				cfg.Runtime.Start = v
			case "port":
				n, err := strconv.Atoi(strings.TrimSpace(valRaw))
				if err != nil || n < 1 || n > 65535 {
					return nil, fmt.Errorf("line %d: port must be between 1 and 65535", lineNum)
				}
				cfg.Runtime.Port = n
			}

		case "[[redirects]]":
			r := &cfg.Redirects[len(cfg.Redirects)-1]
			switch strings.ToLower(key) {
			case "from":
				v, err := parseTOMLString(valRaw)
				if err != nil {
					return nil, fmt.Errorf("line %d: %w", lineNum, err)
				}
				if !strings.HasPrefix(v, "/") {
					return nil, fmt.Errorf("line %d: redirect 'from' must start with '/'", lineNum)
				}
				r.From = v
			case "to":
				v, err := parseTOMLString(valRaw)
				if err != nil {
					return nil, fmt.Errorf("line %d: %w", lineNum, err)
				}
				if !isSafeRedirectTarget(v) {
					return nil, fmt.Errorf("line %d: unsafe redirect target %q", lineNum, v)
				}
				r.To = v
			case "status":
				n, err := strconv.Atoi(strings.TrimSpace(valRaw))
				if err != nil || (n != 301 && n != 302 && n != 307 && n != 308) {
					return nil, fmt.Errorf("line %d: redirect status must be 301, 302, 307, or 308", lineNum)
				}
				r.Status = n
			}

		case "[[headers]]":
			h := &cfg.Headers[len(cfg.Headers)-1]
			v, err := parseTOMLString(valRaw)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum, err)
			}
			if strings.ToLower(key) == "path" {
				if !strings.HasPrefix(v, "/") {
					return nil, fmt.Errorf("line %d: header rule 'path' must start with '/'", lineNum)
				}
				h.Path = v
			} else {
				lk := strings.ToLower(key)
				if blockedCustomHeaders[lk] || strings.HasPrefix(lk, "x-geohost-") {
					return nil, fmt.Errorf("line %d: header %q is reserved and cannot be overridden", lineNum, key)
				}
				if strings.ContainsAny(v, "\r\n\x00") || len(v) > 1024 {
					return nil, fmt.Errorf("line %d: invalid header value for %q", lineNum, key)
				}
				if len(h.Headers) >= MaxHeadersPerRule {
					return nil, fmt.Errorf("line %d: too many headers in rule (max %d)", lineNum, MaxHeadersPerRule)
				}
				h.Headers[key] = v
			}

		case "[[crons]]":
			c := &cfg.Crons[len(cfg.Crons)-1]
			v, err := parseTOMLString(valRaw)
			if err != nil {
				return nil, fmt.Errorf("line %d: %w", lineNum, err)
			}
			switch strings.ToLower(key) {
			case "schedule":
				c.Schedule = v
			case "path":
				if !strings.HasPrefix(v, "/") {
					return nil, fmt.Errorf("line %d: cron path must start with '/'", lineNum)
				}
				c.Path = v
			case "method":
				m := strings.ToUpper(v)
				if m != "GET" && m != "POST" {
					return nil, fmt.Errorf("line %d: cron method must be GET or POST", lineNum)
				}
				c.Method = m
			}

		default:
			return nil, fmt.Errorf("line %d: key %q must be inside a section", lineNum, key)
		}
	}

	// Validate completeness of array entries
	for i, r := range cfg.Redirects {
		if r.From == "" || r.To == "" {
			return nil, fmt.Errorf("redirect rule #%d requires both 'from' and 'to'", i+1)
		}
	}
	for i, h := range cfg.Headers {
		if h.Path == "" {
			return nil, fmt.Errorf("header rule #%d requires 'path'", i+1)
		}
	}
	for i, c := range cfg.Crons {
		if c.Schedule == "" || c.Path == "" {
			return nil, fmt.Errorf("cron rule #%d requires both 'schedule' and 'path'", i+1)
		}
	}
	return cfg, nil
}

func isSafeRedirectTarget(target string) bool {
	t := strings.TrimSpace(target)
	if t == "" || strings.ContainsAny(t, "\r\n\x00") {
		return false
	}
	if strings.HasPrefix(t, "/") && !strings.HasPrefix(t, "//") {
		return true
	}
	u, err := url.Parse(t)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "https" || scheme == "http") && u.Host != ""
}

func stripTOMLComment(line string) string {
	inSingle, inDouble := false, false
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && c == '\\' {
			escaped = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '#' && !inSingle && !inDouble {
			return line[:i]
		}
	}
	return line
}

func unquoteTOMLKey(k string) string {
	if len(k) >= 2 && ((k[0] == '"' && k[len(k)-1] == '"') || (k[0] == '\'' && k[len(k)-1] == '\'')) {
		return k[1 : len(k)-1]
	}
	return k
}

func parseTOMLString(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		s, err := strconv.Unquote(raw)
		if err != nil {
			return "", fmt.Errorf("invalid double-quoted string: %w", err)
		}
		return s, nil
	}
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		return raw[1 : len(raw)-1], nil
	}
	return "", fmt.Errorf("expected quoted string, got %q", raw)
}

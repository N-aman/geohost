// Package importer translates vercel.json, netlify.toml, and railway.toml into
// portable geohost.toml config-as-code with an honest compatibility report.
package importer

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Result holds the generated geohost.toml and compatibility notes.
type Result struct {
	Source        string   `json:"source"` // vercel | netlify | railway
	GeohostTOML   string   `json:"geohost_toml"`
	Score         int      `json:"score"` // 0..100 compatibility estimate
	Translated    []string `json:"translated"`
	Warnings      []string `json:"warnings"`
	DetectedBuild string   `json:"detected_build,omitempty"`
}

// ImportAuto detects the config format by filename and translates its content.
func ImportAuto(filename, content string) (Result, error) {
	low := strings.ToLower(strings.TrimSpace(filename))
	switch {
	case strings.HasSuffix(low, "vercel.json"):
		return FromVercelJSON(content)
	case strings.HasSuffix(low, "netlify.toml"):
		return FromNetlifyTOML(content)
	case strings.HasSuffix(low, "railway.toml"):
		return FromRailwayTOML(content)
	default:
		return Result{}, fmt.Errorf("unsupported config file %q (expected vercel.json, netlify.toml, or railway.toml)", filename)
	}
}

// FromVercelJSON translates common vercel.json fields into geohost.toml.
func FromVercelJSON(raw string) (Result, error) {
	var v struct {
		BuildCommand    string `json:"buildCommand"`
		InstallCommand  string `json:"installCommand"`
		OutputDirectory string `json:"outputDirectory"`
		Redirects       []struct {
			Source      string `json:"source"`
			Destination string `json:"destination"`
			Permanent   bool   `json:"permanent"`
		} `json:"redirects"`
		Headers []struct {
			Source  string `json:"source"`
			Headers []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"headers"`
		} `json:"headers"`
		Crons []struct {
			Path     string `json:"path"`
			Schedule string `json:"schedule"`
		} `json:"crons"`
		Rewrites []struct {
			Source      string `json:"source"`
			Destination string `json:"destination"`
		} `json:"rewrites"`
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return Result{}, fmt.Errorf("invalid vercel.json: %w", err)
	}
	res := Result{Source: "vercel", Score: 100}
	var b strings.Builder
	if v.BuildCommand != "" || v.InstallCommand != "" || v.OutputDirectory != "" {
		b.WriteString("[build]\n")
		if v.InstallCommand != "" {
			fmt.Fprintf(&b, "install = %q\n", v.InstallCommand)
			res.Translated = append(res.Translated, "installCommand")
		}
		if v.BuildCommand != "" {
			fmt.Fprintf(&b, "command = %q\n", v.BuildCommand)
			res.DetectedBuild = v.BuildCommand
			res.Translated = append(res.Translated, "buildCommand")
		}
		if v.OutputDirectory != "" {
			fmt.Fprintf(&b, "output_dir = %q\n", v.OutputDirectory)
			res.Translated = append(res.Translated, "outputDirectory")
		}
		b.WriteString("\n")
	}
	for _, rd := range v.Redirects {
		status := 302
		if rd.Permanent {
			status = 301
		}
		fmt.Fprintf(&b, "[[redirects]]\nfrom = %q\nto = %q\nstatus = %d\n\n", rd.Source, rd.Destination, status)
	}
	if len(v.Redirects) > 0 {
		res.Translated = append(res.Translated, fmt.Sprintf("%d redirect(s)", len(v.Redirects)))
	}
	for _, h := range v.Headers {
		fmt.Fprintf(&b, "[[headers]]\npath = %q\n", h.Source)
		for _, kv := range h.Headers {
			fmt.Fprintf(&b, "%q = %q\n", kv.Key, kv.Value)
		}
		b.WriteString("\n")
	}
	if len(v.Headers) > 0 {
		res.Translated = append(res.Translated, fmt.Sprintf("%d header block(s)", len(v.Headers)))
	}
	for _, c := range v.Crons {
		fmt.Fprintf(&b, "[[crons]]\nschedule = %q\npath = %q\nmethod = \"GET\"\n\n", c.Schedule, c.Path)
	}
	if len(v.Crons) > 0 {
		res.Translated = append(res.Translated, fmt.Sprintf("%d cron(s)", len(v.Crons)))
	}
	if len(v.Rewrites) > 0 {
		res.Score -= 10
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d rewrite(s) require manual review in [[redirects]] or app router", len(v.Rewrites)))
	}
	if res.Score < 50 {
		res.Score = 50
	}
	res.GeohostTOML = strings.TrimSpace(b.String()) + "\n"
	return res, nil
}

var (
	reCmd     = regexp.MustCompile(`(?m)^\s*command\s*=\s*"([^"]+)"`)
	rePublish = regexp.MustCompile(`(?m)^\s*publish\s*=\s*"([^"]+)"`)
	reStart   = regexp.MustCompile(`(?m)^\s*startCommand\s*=\s*"([^"]+)"`)
	reBuildR  = regexp.MustCompile(`(?m)^\s*buildCommand\s*=\s*"([^"]+)"`)
)

// FromNetlifyTOML extracts build command & publish directory into geohost.toml.
func FromNetlifyTOML(raw string) (Result, error) {
	res := Result{Source: "netlify", Score: 95}
	var b strings.Builder
	b.WriteString("[build]\n")
	if m := reCmd.FindStringSubmatch(raw); len(m) == 2 {
		fmt.Fprintf(&b, "command = %q\n", m[1])
		res.DetectedBuild = m[1]
		res.Translated = append(res.Translated, "build.command")
	}
	if m := rePublish.FindStringSubmatch(raw); len(m) == 2 {
		fmt.Fprintf(&b, "output_dir = %q\n", m[1])
		res.Translated = append(res.Translated, "build.publish")
	}
	if strings.Contains(raw, "[[plugins]]") {
		res.Score -= 15
		res.Warnings = append(res.Warnings, "Netlify plugins are proprietary; check equivalent geohost.toml config")
	}
	res.GeohostTOML = strings.TrimSpace(b.String()) + "\n"
	return res, nil
}

// FromRailwayTOML extracts buildCommand & startCommand into geohost.toml.
func FromRailwayTOML(raw string) (Result, error) {
	res := Result{Source: "railway", Score: 95}
	var b strings.Builder
	if m := reBuildR.FindStringSubmatch(raw); len(m) == 2 {
		fmt.Fprintf(&b, "[build]\ncommand = %q\n\n", m[1])
		res.DetectedBuild = m[1]
		res.Translated = append(res.Translated, "buildCommand")
	}
	if m := reStart.FindStringSubmatch(raw); len(m) == 2 {
		fmt.Fprintf(&b, "[runtime]\nstart = %q\nport = 3000\n", m[1])
		res.Translated = append(res.Translated, "startCommand")
	}
	if strings.TrimSpace(b.String()) == "" {
		res.Warnings = append(res.Warnings, "No buildCommand/startCommand found; GeoHost auto-detection will be used")
	}
	res.GeohostTOML = strings.TrimSpace(b.String()) + "\n"
	return res, nil
}

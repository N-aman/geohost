package scanner

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	rxDockerDangerous = []*struct {
		rx       *regexp.Regexp
		severity string
		msg      string
		penalty  int
		hard     bool
	}{
		{regexp.MustCompile(`(?i)--privileged`), "critical", "Dockerfile references --privileged execution", 100, true},
		{regexp.MustCompile(`(?i)/var/run/docker\.sock`), "critical", "Dockerfile references Docker socket mount", 100, true},
		{regexp.MustCompile(`(?i)169\.254\.169\.254`), "critical", "Potential cloud metadata SSRF reference detected", 100, true},
		{regexp.MustCompile(`(?i)(xmrig|cpuminer|minerd|stratum\+tcp://)`), "critical", "Cryptominer binary/stratum reference detected", 100, true},
		{regexp.MustCompile(`(?i)(nc\s+-e\s+/bin/|bash\s+-i\s+>&\s*/dev/tcp/|/dev/tcp/[0-9])`), "critical", "Reverse shell signature detected", 100, true},
		{regexp.MustCompile(`(?i)(curl|wget)[^|\n]+\|\s*(sh|bash)`), "warning", "Pipe-to-shell remote script execution detected", 25, false},
		{regexp.MustCompile(`(?i)chmod\s+777`), "warning", "World-writable chmod 777 detected", 10, false},
	}
)

// ScanDockerfileDirectory inspects a dynamic application source directory
// (Dockerfile, shell scripts, and JS/HTML/CSS assets) for malicious patterns
// before building or running a container.
func (s *SafetyScanner) ScanDockerfileDirectory(dirPath string) (*ScanReport, error) {
	report := &ScanReport{
		Score:    100,
		Findings: []Finding{},
	}

	// 1. ClamAV scan if available
	if s.clamav != nil {
		clean, detail, err := s.clamav.ScanPath(dirPath)
		if err != nil {
			report.Findings = append(report.Findings, Finding{
				Severity: "info",
				Message:  "ClamAV scanner unavailable: " + err.Error(),
			})
		} else if !clean {
			report.HardBlocked = true
			report.BlockReason = "Malware identified by ClamAV: " + detail
			report.Score = 0
			report.Decision = DecisionAutoReject
			report.Findings = append(report.Findings, Finding{
				Severity: "critical",
				Message:  report.BlockReason,
			})
			return report, nil
		}
	}

	err := filepath.Walk(dirPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			base := info.Name()
			if base == "node_modules" || base == ".git" || base == "__pycache__" || base == ".venv" {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Size() > 2*1024*1024 {
			return nil // skip huge assets from text regex scan
		}
		report.ExtractedFiles++

		baseLower := strings.ToLower(info.Name())
		ext := strings.ToLower(filepath.Ext(baseLower))
		rel, _ := filepath.Rel(dirPath, path)

		if baseLower == "dockerfile" || ext == ".sh" || ext == ".py" || ext == ".go" || ext == ".js" || ext == ".ts" || ext == ".mjs" || ext == ".cjs" || ext == ".yml" || ext == ".yaml" || ext == ".json" {
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil
			}
			content := string(data)
			for _, rule := range rxDockerDangerous {
				if rule.rx.MatchString(content) {
					if rule.hard {
						report.HardBlocked = true
						report.BlockReason = rule.msg + " (" + rel + ")"
						report.Score = 0
					} else {
						report.Score -= rule.penalty
					}
					report.Findings = append(report.Findings, Finding{
						Severity: rule.severity,
						Message:  rule.msg,
						File:     rel,
					})
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if report.Score < 0 {
		report.Score = 0
	}
	if report.HardBlocked || report.Score < 50 {
		report.Decision = DecisionAutoReject
		if report.BlockReason == "" {
			report.BlockReason = "Dynamic app failed security policy check"
		}
	} else if report.Score >= 85 {
		report.Decision = DecisionAutoApprove
	} else {
		report.Decision = DecisionManualReview
	}

	return report, nil
}

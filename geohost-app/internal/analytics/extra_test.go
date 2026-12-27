package analytics

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"geohost/internal/db"
)

func TestCollectorTrackFlushAndClose(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "analytics.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	pid, err := database.CreatePendingProject("an-test", nil, 100, "")
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	c := NewCollector(database, 0, "")
	// Ignored inputs
	c.Track(EventInput{ProjectID: 0, Path: "/"})
	c.Track(EventInput{ProjectID: pid, Path: "/_next/static/chunk.js"})

	// Track >100 valid events to exercise both immediate batch flush and Close drain
	for i := 0; i < 105; i++ {
		c.Track(EventInput{
			ProjectID:      pid,
			IP:             "203.0.113.10",
			Path:           "/docs?utm_source=hn&utm_medium=social",
			Referrer:       "https://news.ycombinator.com/item?id=1",
			UserAgent:      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36",
			AcceptLanguage: "en-US,en;q=0.9",
		})
	}
	c.Close()

	// Empty flush is a safe no-op
	c.flush(nil)

	summary, err := database.GetAnalyticsSummary(pid, 7, false)
	if err != nil {
		t.Fatalf("GetAnalyticsSummary: %v", err)
	}
	if summary.TotalPageviews != 105 {
		t.Fatalf("expected 105 flushed pageviews, got %d", summary.TotalPageviews)
	}

	// Deterministic HMAC hash that rotates daily
	day1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	h1 := c.hashVisitor("1.2.3.4", "UA", 1, day1)
	h2 := c.hashVisitor("1.2.3.4", "UA", 1, day1)
	h3 := c.hashVisitor("1.2.3.4", "UA", 1, day2)
	if h1 != h2 || len(h1) != 16 || h1 == h3 {
		t.Fatalf("unexpected visitor hashes: h1=%s h2=%s h3=%s", h1, h2, h3)
	}
}

func TestClassifierAllBranchesAndCleaners(t *testing.T) {
	// Devices
	if classifyDevice("iPad OS 18") != "tablet" {
		t.Fatal("expected tablet")
	}
	if classifyDevice("Android Mobile") != "mobile" {
		t.Fatal("expected mobile")
	}
	if classifyDevice("Windows NT 10.0") != "desktop" {
		t.Fatal("expected desktop")
	}

	// Browsers
	browserCases := map[string]string{
		"Mozilla/5.0 Edg/131.0":    "Edge",
		"Mozilla/5.0 OPR/114.0":    "Opera",
		"Mozilla/5.0 Firefox/133":  "Firefox",
		"Mozilla/5.0 Chrome/131":   "Chrome",
		"Mozilla/5.0 Safari/605":   "Safari",
		"python-requests/2.32":     "CLI / API",
		"UnknownCustomClient/1.0":  "Other",
	}
	for ua, want := range browserCases {
		if got := classifyBrowser(ua); got != want {
			t.Errorf("classifyBrowser(%q) = %q, want %q", ua, got, want)
		}
	}

	// OS
	osCases := map[string]string{
		"Mozilla/5.0 (iPad)":              "iOS",
		"Mozilla/5.0 (Linux; Android 15)": "Android",
		"Mozilla/5.0 (Windows NT 10.0)":   "Windows",
		"Mozilla/5.0 (Macintosh)":         "macOS",
		"Mozilla/5.0 (X11; CrOS x86_64)":  "ChromeOS",
		"Mozilla/5.0 (X11; Linux x86_64)": "Linux",
		"CustomOS/1.0":                    "Other",
	}
	for ua, want := range osCases {
		if got := classifyOS(ua); got != want {
			t.Errorf("classifyOS(%q) = %q, want %q", ua, got, want)
		}
	}

	// cleanPath & cleanReferrer
	if cleanPath("") != "/" {
		t.Fatal("expected empty path -> /")
	}
	if got := cleanPath("/" + strings.Repeat("a", 150) + "?x=1"); len(got) != 100 {
		t.Fatalf("expected truncated path len 100, got %d", len(got))
	}
	if cleanReferrer("") != "Direct" {
		t.Fatal("expected empty referrer -> Direct")
	}
	if got := cleanReferrer("https://" + strings.Repeat("x", 80) + "/path"); len(got) != 60 {
		t.Fatalf("expected truncated referrer len 60, got %d", len(got))
	}

	// Heuristic bot score >= 65
	auto := ClassifyTraffic("CustomClient/1.0", "")
	if auto.TrafficClass != "scraper_cli" || auto.BotScore != 65 {
		t.Fatalf("expected suspected automated client score 65, got %+v", auto)
	}

	// ExtractUTM edge cases
	if u := ExtractUTM("/noquery"); u.Source != "" {
		t.Fatalf("expected empty UTM, got %+v", u)
	}
	if u := ExtractUTM("/trailing?"); u.Source != "" {
		t.Fatalf("expected empty UTM for trailing ?, got %+v", u)
	}
	if u := ExtractUTM("/bad?%zz=1"); u.Source != "" {
		t.Fatalf("expected empty UTM for invalid query, got %+v", u)
	}
	if u := ExtractUTM("/long?utm_source=" + strings.Repeat("s", 80)); len(u.Source) != 64 {
		t.Fatalf("expected clamped UTM source len 64, got %d", len(u.Source))
	}

	// ClassifyChannel edge cases
	if ch := ClassifyChannel("", "email"); ch != "Email" {
		t.Fatalf("expected Email, got %s", ch)
	}
	if ch := ClassifyChannel("", "social"); ch != "Social" {
		t.Fatalf("expected Social, got %s", ch)
	}
	if ch := ClassifyChannel("", ""); ch != "Direct" {
		t.Fatalf("expected Direct, got %s", ch)
	}
	if ch := ClassifyChannel("google.com", ""); ch != "Organic Search" {
		t.Fatalf("expected Organic Search, got %s", ch)
	}
	if ch := ClassifyChannel("someblog.dev", ""); ch != "Referral" {
		t.Fatalf("expected Referral, got %s", ch)
	}

	// ExtractPrimaryLocale edge cases
	if ExtractPrimaryLocale("") != "Unknown" {
		t.Fatal("expected Unknown for empty locale")
	}
	if ExtractPrimaryLocale("this-is-a-super-long-locale-tag") != "Unknown" {
		t.Fatal("expected Unknown for overly long locale")
	}
	if !IsTrackablePageviewPath("") {
		t.Fatal("expected empty path trackable")
	}
}

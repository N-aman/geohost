package analytics

import "testing"

func TestClassifyBrowserOSAndDevice(t *testing.T) {
	uaWinChrome := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36"
	if got := classifyBrowser(uaWinChrome); got != "Chrome" {
		t.Fatalf("expected Chrome, got %s", got)
	}
	if got := classifyOS(uaWinChrome); got != "Windows" {
		t.Fatalf("expected Windows, got %s", got)
	}
	if got := classifyDevice(uaWinChrome); got != "desktop" {
		t.Fatalf("expected desktop, got %s", got)
	}

	uaIPhone := "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1"
	if got := classifyBrowser(uaIPhone); got != "Safari" {
		t.Fatalf("expected Safari, got %s", got)
	}
	if got := classifyOS(uaIPhone); got != "iOS" {
		t.Fatalf("expected iOS, got %s", got)
	}
	if got := classifyDevice(uaIPhone); got != "mobile" {
		t.Fatalf("expected mobile, got %s", got)
	}

	if got := classifyBrowser("curl/8.7.1"); got != "CLI / API" {
		t.Fatalf("expected CLI / API, got %s", got)
	}
}

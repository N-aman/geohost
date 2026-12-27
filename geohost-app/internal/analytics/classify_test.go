package analytics

import "testing"

func TestClassifyTrafficAndMarketChannels(t *testing.T) {
	// Real human browser
	h := ClassifyTraffic("Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0.0.0 Safari/537.36", "en-US,en;q=0.9")
	if h.TrafficClass != "human" || h.BotScore >= 65 {
		t.Fatalf("expected human, got %+v", h)
	}
	// AI training bot
	gpt := ClassifyTraffic("Mozilla/5.0 AppleWebKit/537.36 (compatible; GPTBot/1.2; +https://openai.com/gptbot)", "")
	if gpt.TrafficClass != "ai_training" || gpt.BotName != "GPTBot (OpenAI)" {
		t.Fatalf("expected GPTBot ai_training, got %+v", gpt)
	}
	// AI search citation bot
	px := ClassifyTraffic("PerplexityBot/1.0 (+https://perplexity.ai/perplexitybot)", "")
	if px.TrafficClass != "ai_search" {
		t.Fatalf("expected PerplexityBot ai_search, got %+v", px)
	}
	// Search engine
	gb := ClassifyTraffic("Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "")
	if gb.TrafficClass != "search_engine" {
		t.Fatalf("expected Googlebot search_engine, got %+v", gb)
	}
	// Scraper / headless
	hd := ClassifyTraffic("Mozilla/5.0 X11; Linux x86_64 HeadlessChrome/130.0.0.0 Safari/537.36", "")
	if hd.TrafficClass != "scraper_cli" {
		t.Fatalf("expected HeadlessChrome scraper_cli, got %+v", hd)
	}
	// Empty UA
	empty := ClassifyTraffic("", "")
	if empty.TrafficClass != "scraper_cli" {
		t.Fatalf("expected empty UA flagged as scraper_cli, got %+v", empty)
	}

	// UTM + Channel attribution
	utm := ExtractUTM("/pricing?utm_source=linkedin&utm_medium=cpc&utm_campaign=launch_q4")
	if utm.Source != "linkedin" || utm.Medium != "cpc" || utm.Campaign != "launch_q4" {
		t.Fatalf("unexpected UTM: %+v", utm)
	}
	if ch := ClassifyChannel("linkedin.com", utm.Medium); ch != "Paid" {
		t.Fatalf("expected Paid channel, got %s", ch)
	}
	if ch := ClassifyChannel("chatgpt.com", ""); ch != "AI Assistant" {
		t.Fatalf("expected AI Assistant channel, got %s", ch)
	}
	if ch := ClassifyChannel("news.ycombinator.com", ""); ch != "Social / Community" {
		t.Fatalf("expected Social / Community, got %s", ch)
	}
	if loc := ExtractPrimaryLocale("hi-IN,hi;q=0.9,en-US;q=0.8"); loc != "hi-IN" {
		t.Fatalf("expected hi-IN, got %s", loc)
	}
	for _, skip := range []string{"/api/quote", "/api/logs?n=20", "/_next/static/css/abc.css", "/favicon.ico", "/assets/index.js", "/robots.txt", "/data.json"} {
		if IsTrackablePageviewPath(skip) {
			t.Fatalf("expected %q to be excluded from pageviews", skip)
		}
	}
	for _, keep := range []string{"/", "/pricing", "/docs/getting-started", "/?utm_source=twitter"} {
		if !IsTrackablePageviewPath(keep) {
			t.Fatalf("expected %q to be tracked as a pageview", keep)
		}
	}
}

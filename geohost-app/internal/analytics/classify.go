package analytics

import (
	"net/url"
	"strings"
)

// TrafficClassification separates real human browsers from AI training crawlers,
// AI search citation bots, search engines, social preview fetchers, uptime probes,
// and headless/CLI scrapers.
type TrafficClassification struct {
	TrafficClass string // "human" | "ai_training" | "ai_search" | "search_engine" | "social_preview" | "monitoring" | "scraper_cli"
	BotName      string // e.g. "GPTBot (OpenAI)" or "" for humans
	BotScore     int    // 0 (confident human) .. 100 (confirmed bot)
}

type botRule struct {
	needle string
	class  string
	name   string
}

var botRules = []botRule{
	// AI Search / Real-time Retrieval (cites your site in answers!)
	{"oai-searchbot", "ai_search", "OAI-SearchBot (OpenAI)"},
	{"chatgpt-user", "ai_search", "ChatGPT-User (OpenAI)"},
	{"claude-searchbot", "ai_search", "Claude-SearchBot (Anthropic)"},
	{"claude-user", "ai_search", "Claude-User (Anthropic)"},
	{"perplexitybot", "ai_search", "PerplexityBot (Perplexity)"},
	{"perplexity-user", "ai_search", "Perplexity-User (Perplexity)"},
	{"youbot", "ai_search", "YouBot (You.com)"},

	// AI Model Training Crawlers
	{"gptbot", "ai_training", "GPTBot (OpenAI)"},
	{"claudebot", "ai_training", "ClaudeBot (Anthropic)"},
	{"anthropic-ai", "ai_training", "Anthropic-AI"},
	{"bytespider", "ai_training", "Bytespider (ByteDance)"},
	{"ccbot", "ai_training", "CCBot (Common Crawl)"},
	{"meta-externalagent", "ai_training", "Meta-ExternalAgent (Meta)"},
	{"meta-webindexer", "ai_training", "Meta-WebIndexer (Meta)"},
	{"google-extended", "ai_training", "Google-Extended (Gemini)"},
	{"applebot-extended", "ai_training", "Applebot-Extended (Apple)"},
	{"amazonbot", "ai_training", "Amazonbot (Amazon)"},
	{"cohere-ai", "ai_training", "Cohere-AI"},
	{"diffbot", "ai_training", "Diffbot"},
	{"omgili", "ai_training", "Omgili"},

	// Classic Search Engines
	{"googlebot", "search_engine", "Googlebot"},
	{"bingbot", "search_engine", "Bingbot"},
	{"duckduckbot", "search_engine", "DuckDuckBot"},
	{"baiduspider", "search_engine", "Baiduspider"},
	{"yandexbot", "search_engine", "YandexBot"},
	{"slurp", "search_engine", "Yahoo Slurp"},
	{"applebot", "search_engine", "Applebot"},

	// Social Link Preview Fetchers
	{"twitterbot", "social_preview", "Twitterbot / X"},
	{"facebookexternalhit", "social_preview", "Facebook Preview"},
	{"linkedinbot", "social_preview", "LinkedInBot"},
	{"slackbot", "social_preview", "Slackbot"},
	{"discordbot", "social_preview", "Discordbot"},
	{"whatsapp", "social_preview", "WhatsApp Preview"},
	{"telegrambot", "social_preview", "TelegramBot"},

	// Uptime & Monitoring Probes
	{"uptimerobot", "monitoring", "UptimeRobot"},
	{"pingdom", "monitoring", "Pingdom"},
	{"statuscake", "monitoring", "StatusCake"},
	{"betterstack", "monitoring", "BetterStack"},
	{"better uptime", "monitoring", "Better Uptime"},
	{"datadog", "monitoring", "Datadog Synthetic"},
	{"kube-probe", "monitoring", "kube-probe"},
	{"healthcheck", "monitoring", "HealthCheck"},

	// Headless Browsers & CLI Scrapers
	{"headlesschrome", "scraper_cli", "HeadlessChrome"},
	{"playwright", "scraper_cli", "Playwright"},
	{"puppeteer", "scraper_cli", "Puppeteer"},
	{"selenium", "scraper_cli", "Selenium"},
	{"scrapy", "scraper_cli", "Scrapy"},
	{"python-requests", "scraper_cli", "python-requests"},
	{"python-httpx", "scraper_cli", "python-httpx"},
	{"go-http-client", "scraper_cli", "Go-http-client"},
	{"curl/", "scraper_cli", "curl"},
	{"wget/", "scraper_cli", "wget"},
	{"axios/", "scraper_cli", "axios"},
	{"node-fetch", "scraper_cli", "node-fetch"},
	{"libwww-perl", "scraper_cli", "libwww-perl"},
	{"ahrefsbot", "scraper_cli", "AhrefsBot (SEO)"},
	{"semrushbot", "scraper_cli", "SemrushBot (SEO)"},
	{"mj12bot", "scraper_cli", "MJ12bot (SEO)"},
	{"dotbot", "scraper_cli", "DotBot (SEO)"},
	{"crawler", "scraper_cli", "Generic Crawler"},
	{"spider", "scraper_cli", "Generic Spider"},
	{"bot/", "scraper_cli", "Generic Bot"},
}

// ClassifyTraffic scores and classifies a request from its User-Agent and Accept-Language.
func ClassifyTraffic(ua, acceptLang string) TrafficClassification {
	uaTrim := strings.TrimSpace(ua)
	if uaTrim == "" {
		return TrafficClassification{TrafficClass: "scraper_cli", BotName: "Empty User-Agent", BotScore: 95}
	}
	low := strings.ToLower(uaTrim)
	for _, rule := range botRules {
		if strings.Contains(low, rule.needle) {
			return TrafficClassification{
				TrafficClass: rule.class,
				BotName:      rule.name,
				BotScore:     100,
			}
		}
	}
	// Heuristic: looks like browser but missing Accept-Language header raises suspicion slightly
	score := 0
	if !strings.Contains(low, "mozilla/") {
		score += 45
	}
	if strings.TrimSpace(acceptLang) == "" {
		score += 20
	}
	if score >= 65 {
		return TrafficClassification{TrafficClass: "scraper_cli", BotName: "Suspected Automated Client", BotScore: score}
	}
	return TrafficClassification{TrafficClass: "human", BotName: "", BotScore: score}
}

// UTMParams stores parsed first-party campaign attribution values (zero cookies).
type UTMParams struct {
	Source   string
	Medium   string
	Campaign string
}

// ExtractUTM extracts utm_source, utm_medium, and utm_campaign from a URL path+query.
func ExtractUTM(rawPath string) UTMParams {
	idx := strings.Index(rawPath, "?")
	if idx < 0 || idx == len(rawPath)-1 {
		return UTMParams{}
	}
	vals, err := url.ParseQuery(rawPath[idx+1:])
	if err != nil {
		return UTMParams{}
	}
	clamp := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		if len(s) > 64 {
			return s[:64]
		}
		return s
	}
	return UTMParams{
		Source:   clamp(vals.Get("utm_source")),
		Medium:   clamp(vals.Get("utm_medium")),
		Campaign: clamp(vals.Get("utm_campaign")),
	}
}

// ClassifyChannel groups referrer domains + UTM medium into market-research channels.
func ClassifyChannel(refHost, utmMedium string) string {
	med := strings.ToLower(strings.TrimSpace(utmMedium))
	if med != "" {
		switch {
		case strings.Contains(med, "cpc") || strings.Contains(med, "ppc") || strings.Contains(med, "paid") || strings.Contains(med, "ads"):
			return "Paid"
		case strings.Contains(med, "email") || strings.Contains(med, "newsletter"):
			return "Email"
		case strings.Contains(med, "social"):
			return "Social"
		}
	}
	h := strings.ToLower(strings.TrimSpace(refHost))
	if h == "" || h == "direct" {
		return "Direct"
	}
	switch {
	case containsAny(h, "chatgpt.com", "chat.openai.com", "perplexity.ai", "claude.ai", "gemini.google.com", "copilot.microsoft.com", "you.com"):
		return "AI Assistant"
	case containsAny(h, "google.", "bing.", "duckduckgo.", "yahoo.", "yandex.", "ecosia.", "brave.com"):
		return "Organic Search"
	case containsAny(h, "twitter.com", "x.com", "t.co", "reddit.com", "linkedin.com", "instagram.com", "facebook.com", "youtube.com", "tiktok.com", "threads.net", "news.ycombinator.com", "github.com"):
		return "Social / Community"
	default:
		return "Referral"
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// IsTrackablePageviewPath filters out background API polling, framework asset bundles,
// and static files so pageview analytics only count genuine document/page visits.
func IsTrackablePageviewPath(rawPath string) bool {
	p := strings.ToLower(strings.TrimSpace(rawPath))
	if p == "" {
		return true
	}
	if idx := strings.Index(p, "?"); idx >= 0 {
		p = p[:idx]
	}
	// Exclude API endpoints, Next/Nuxt/Vite internal asset paths, and Cloudflare RUM
	for _, prefix := range []string{"/api/", "/_next/", "/__next", "/_nuxt/", "/cdn-cgi/", "/assets/", "/static/", "/.well-known/"} {
		if strings.HasPrefix(p, prefix) || p == strings.TrimSuffix(prefix, "/") {
			return false
		}
	}
	// Exclude common metadata / probe files
	switch p {
	case "/favicon.ico", "/robots.txt", "/sitemap.xml", "/manifest.json", "/site.webmanifest", "/sw.js", "/healthz", "/health":
		return false
	}
	// Exclude static asset extensions
	for _, ext := range []string{
		".js", ".mjs", ".cjs", ".css", ".map",
		".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp", ".avif", ".bmp",
		".woff", ".woff2", ".ttf", ".otf", ".eot",
		".json", ".xml", ".txt", ".wasm", ".pdf",
		".mp4", ".webm", ".mp3", ".ogg", ".zip", ".gz",
	} {
		if strings.HasSuffix(p, ext) {
			return false
		}
	}
	return true
}

// ExtractPrimaryLocale parses the top language tag from Accept-Language (e.g. "en-US,en;q=0.9" -> "en-US").
func ExtractPrimaryLocale(acceptLang string) string {
	if strings.TrimSpace(acceptLang) == "" {
		return "Unknown"
	}
	first := strings.Split(acceptLang, ",")[0]
	first = strings.TrimSpace(strings.Split(first, ";")[0])
	if first == "" || len(first) > 16 {
		return "Unknown"
	}
	return first
}

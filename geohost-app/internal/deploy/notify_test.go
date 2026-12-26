package deploy

import (
	"strings"
	"testing"
)

func TestNotifyWebhookSecurityAndFormat(t *testing.T) {
	for _, bad := range []string{"http://hooks.slack.com/x", "https://127.0.0.1/hook", "https://169.254.169.254/latest", "https://10.0.0.1/hook"} {
		if err := ValidateNotifyWebhookURL(bad); err == nil {
			t.Fatalf("expected SSRF/insecure URL %q to be rejected", bad)
		}
	}
	discord := string(BuildNotifyPayload("https://discord.com/api/webhooks/123/abc", "deploy.live", "demo", "https://demo.geohost.site", "OK"))
	if !strings.Contains(discord, `"content"`) {
		t.Fatalf("expected Discord content field: %s", discord)
	}
	slack := string(BuildNotifyPayload("https://hooks.slack.com/services/T/B/X", "deploy.failed", "demo", "", "exit 1"))
	if !strings.Contains(slack, `"text"`) {
		t.Fatalf("expected Slack text field: %s", slack)
	}
	generic := string(BuildNotifyPayload("https://example.com/hook", "deploy.live", "demo", "https://demo.geohost.site", "OK"))
	if !strings.Contains(generic, `"event":"deploy.live"`) {
		t.Fatalf("expected generic event field: %s", generic)
	}
}

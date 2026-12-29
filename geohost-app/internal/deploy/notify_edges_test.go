package deploy

import (
	"context"
	"testing"
)

func TestSendNotifyWebhookValidation(t *testing.T) {
	if err := SendNotifyWebhook(context.Background(), "http://127.0.0.1:1/bad", "deploy.live", "app", "https://app.geohost.site", "ok"); err == nil {
		t.Fatal("expected SSRF/scheme validation error")
	}
	if err := SendNotifyWebhook(context.Background(), "not-a-url", "deploy.live", "app", "https://app.geohost.site", "ok"); err == nil {
		t.Fatal("expected invalid url error")
	}
}

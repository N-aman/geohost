package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"geohost/internal/gitclone"
)

// ValidateNotifyWebhookURL enforces HTTPS and SSRF defenses (no loopback, RFC1918, or IMDS).
func ValidateNotifyWebhookURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if _, err := gitclone.ValidateGitURL(raw); err != nil {
		return fmt.Errorf("invalid webhook URL: %w", err)
	}
	return nil
}

// BuildNotifyPayload formats clean messages for Discord, Slack, or generic JSON receivers.
func BuildNotifyPayload(webhookURL, event, subdomain, siteURL, details string) []byte {
	msg := fmt.Sprintf("[GeoHost] `%s` · **%s**", event, subdomain)
	if siteURL != "" {
		msg += " · " + siteURL
	}
	if details != "" {
		msg += "\n" + details
	}
	low := strings.ToLower(webhookURL)
	var body any
	switch {
	case strings.Contains(low, "discord.com/api/webhooks") || strings.Contains(low, "discordapp.com/api/webhooks"):
		body = map[string]string{"content": msg}
	case strings.Contains(low, "hooks.slack.com"):
		body = map[string]string{"text": msg}
	default:
		body = map[string]any{
			"event":     event,
			"subdomain": subdomain,
			"url":       siteURL,
			"details":   details,
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		}
	}
	b, _ := json.Marshal(body)
	return b
}

// SendProjectNotification sends an asynchronous SSRF-safe webhook alert for a project.
func (m *Manager) SendProjectNotification(projectID int64, event, subdomain, siteURL, details string) {
	go func() {
		enc, err := m.DB.GetProjectNotifyWebhook(projectID)
		if err != nil || enc == "" {
			return
		}
		rawURL, err := m.Box.Decrypt(enc)
		if err != nil || rawURL == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = SendNotifyWebhook(ctx, rawURL, event, subdomain, siteURL, details)
	}()
}

// SendNotifyWebhook executes the outbound webhook POST with strict HTTPS + timeout.
func SendNotifyWebhook(ctx context.Context, webhookURL, event, subdomain, siteURL, details string) error {
	if err := ValidateNotifyWebhookURL(webhookURL); err != nil {
		return err
	}
	payload := BuildNotifyPayload(webhookURL, event, subdomain, siteURL, details)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "GeoHost-Notify/1.0")
	// SECURITY: Validate every resolved IP at actual TCP connect time to defeat DNS-rebinding SSRF.
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(dctx, host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("webhook DNS lookup failed")
			}
			for _, ipAddr := range ips {
				if gitclone.IsBlockedIP(ipAddr.IP) {
					return nil, fmt.Errorf("blocked webhook destination IP %s", ipAddr.IP.String())
				}
			}
			return dialer.DialContext(dctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	client := &http.Client{
		Timeout:   8 * time.Second,
		Transport: tr,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

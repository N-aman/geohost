package notify

import (
	"fmt"
	"net/smtp"
	"os"
	"strings"
)

// SMTPConfig holds optional outbound SMTP credentials loaded from environment variables.
type SMTPConfig struct {
	Host string
	Port string
	From string
	User string
	Pass string
}

// LoadSMTPConfigFromEnv reads GEOHOST_SMTP_* variables.
func LoadSMTPConfigFromEnv() SMTPConfig {
	port := strings.TrimSpace(os.Getenv("GEOHOST_SMTP_PORT"))
	if port == "" {
		port = "587"
	}
	return SMTPConfig{
		Host: strings.TrimSpace(os.Getenv("GEOHOST_SMTP_HOST")),
		Port: port,
		From: strings.TrimSpace(os.Getenv("GEOHOST_SMTP_FROM")),
		User: strings.TrimSpace(os.Getenv("GEOHOST_SMTP_USER")),
		Pass: os.Getenv("GEOHOST_SMTP_PASS"),
	}
}

// Configured reports whether minimum SMTP fields are present.
func (c SMTPConfig) Configured() bool {
	return c.Host != "" && c.From != ""
}

// SendText delivers a plain-text email using stdlib net/smtp.
func (c SMTPConfig) SendText(to, subject, body string) error {
	if !c.Configured() {
		return fmt.Errorf("SMTP not configured")
	}
	to = strings.TrimSpace(to)
	if to == "" || strings.ContainsAny(to, "\r\n") || strings.ContainsAny(subject, "\r\n") {
		return fmt.Errorf("invalid email header")
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		c.From, to, subject, body)
	var auth smtp.Auth
	if c.User != "" && c.Pass != "" {
		auth = smtp.PlainAuth("", c.User, c.Pass, c.Host)
	}
	return smtp.SendMail(c.Host+":"+c.Port, auth, c.From, []string{to}, []byte(msg))
}

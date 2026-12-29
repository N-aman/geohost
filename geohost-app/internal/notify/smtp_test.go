package notify

import "testing"

func TestSMTPConfigAndGuards(t *testing.T) {
	t.Setenv("GEOHOST_SMTP_HOST", "")
	t.Setenv("GEOHOST_SMTP_FROM", "")
	t.Setenv("GEOHOST_SMTP_PORT", "")
	cfg := LoadSMTPConfigFromEnv()
	if cfg.Configured() || cfg.Port != "587" {
		t.Fatalf("unexpected default smtp config: %+v", cfg)
	}
	if err := cfg.SendText("a@b.com", "hi", "body"); err == nil {
		t.Fatal("expected error when unconfigured")
	}

	t.Setenv("GEOHOST_SMTP_HOST", "127.0.0.1")
	t.Setenv("GEOHOST_SMTP_FROM", "noreply@geohost.site")
	t.Setenv("GEOHOST_SMTP_PORT", "2525")
	cfg2 := LoadSMTPConfigFromEnv()
	if !cfg2.Configured() || cfg2.Port != "2525" {
		t.Fatalf("expected configured smtp on 2525: %+v", cfg2)
	}
	if err := cfg2.SendText("evil\r\n@b.com", "hi", "body"); err == nil {
		t.Fatal("expected header injection rejection")
	}
	if err := cfg2.SendText("a@b.com", "bad\nsubject", "body"); err == nil {
		t.Fatal("expected subject injection rejection")
	}
	// Dial unreachable loopback port with auth configured exercises PlainAuth + SendMail path
	t.Setenv("GEOHOST_SMTP_USER", "u")
	t.Setenv("GEOHOST_SMTP_PASS", "p")
	cfg3 := LoadSMTPConfigFromEnv()
	if err := cfg3.SendText("a@b.com", "hello", "body"); err == nil {
		t.Fatal("expected connection error on closed port")
	}
}

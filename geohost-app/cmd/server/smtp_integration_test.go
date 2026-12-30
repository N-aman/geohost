package main

import (
	"bufio"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

func startMockSMTP(t *testing.T) (host string, port string, msgs <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("smtp listen: %v", err)
	}
	ch := make(chan string, 8)
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte("220 mock.smtp ESMTP ready\r\n"))
				sc := bufio.NewScanner(c)
				inData := false
				var buf strings.Builder
				for sc.Scan() {
					line := sc.Text()
					if inData {
						if line == "." {
							inData = false
							ch <- buf.String()
							buf.Reset()
							_, _ = c.Write([]byte("250 OK\r\n"))
							continue
						}
						buf.WriteString(line)
						buf.WriteByte('\n')
						continue
					}
					up := strings.ToUpper(line)
					switch {
					case strings.HasPrefix(up, "EHLO"), strings.HasPrefix(up, "HELO"):
						_, _ = c.Write([]byte("250-mock.smtp\r\n250 OK\r\n"))
					case strings.HasPrefix(up, "MAIL FROM"), strings.HasPrefix(up, "RCPT TO"):
						_, _ = c.Write([]byte("250 OK\r\n"))
					case strings.HasPrefix(up, "DATA"):
						inData = true
						_, _ = c.Write([]byte("354 End data with <CR><LF>.<CR><LF>\r\n"))
					case strings.HasPrefix(up, "QUIT"):
						_, _ = c.Write([]byte("221 Bye\r\n"))
						return
					default:
						_, _ = c.Write([]byte("250 OK\r\n"))
					}
				}
			}(conn)
		}
	}()

	h, p, _ := net.SplitHostPort(ln.Addr().String())
	return h, p, ch
}

func extractTokenFromMail(t *testing.T, body string) string {
	t.Helper()
	re := regexp.MustCompile(`(?m)^([a-f0-9A-F]{32,}|[A-Za-z0-9_-]{24,})$`)
	m := re.FindString(body)
	if m == "" {
		t.Fatalf("could not find one-time token in email:\n%s", body)
	}
	return m
}

func TestPasswordResetAndEmailVerifyOverRealSMTP(t *testing.T) {
	env := newTestEnv(t)
	host, port, msgs := startMockSMTP(t)
	t.Setenv("GEOHOST_SMTP_HOST", host)
	t.Setenv("GEOHOST_SMTP_PORT", port)
	t.Setenv("GEOHOST_SMTP_FROM", "noreply@geohost.test")

	resp, body := env.doJSON(http.MethodPost, "/register", map[string]string{
		"email":        "smtp@example.test",
		"password":     "oldpassword123",
		"display_name": "SMTP User",
	}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register: %d %s", resp.StatusCode, body)
	}

	// 1. Email verification end-to-end through real TCP SMTP.
	resp, body = env.doJSON(http.MethodPost, "/api/v1/account/verify-email", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("verify-email request: %d %s", resp.StatusCode, body)
	}
	var verifyMail string
	select {
	case verifyMail = <-msgs:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for verification email")
	}
	verifyTok := extractTokenFromMail(t, verifyMail)
	resp, body = env.doJSON(http.MethodPost, "/auth/verify-email", map[string]string{"token": verifyTok}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("verify-email confirm: %d %s", resp.StatusCode, body)
	}
	resp, body = env.doJSON(http.MethodGet, "/api/v1/account/2fa", nil, nil)
	if resp.StatusCode != http.StatusOK || !contains(body, `"email_verified":true`) {
		t.Fatalf("expected email_verified=true, got %d %s", resp.StatusCode, body)
	}

	// 2. Password reset end-to-end: request -> email -> confirm -> old password fails -> new works -> token reuse fails.
	resp, body = env.doJSON(http.MethodPost, "/auth/password-reset/request", map[string]string{"email": "smtp@example.test"}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("password reset request: %d %s", resp.StatusCode, body)
	}
	var resetMail string
	select {
	case resetMail = <-msgs:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for password reset email")
	}
	resetTok := extractTokenFromMail(t, resetMail)

	resp, body = env.doJSON(http.MethodPost, "/auth/password-reset/confirm", map[string]string{
		"token":        resetTok,
		"new_password": "newpassword999",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("password reset confirm: %d %s", resp.StatusCode, body)
	}

	// Prior session must be revoked after password reset.
	resp, _ = env.doJSON(http.MethodGet, "/api/v1/account/2fa", nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected prior session revoked (401), got %d", resp.StatusCode)
	}

	// Reset token cannot be reused.
	resp, _ = env.doJSON(http.MethodPost, "/auth/password-reset/confirm", map[string]string{
		"token":        resetTok,
		"new_password": "anotherpassword999",
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected reset token reuse rejected (401), got %d", resp.StatusCode)
	}

	// Old password rejected; new password accepted.
	resp, _ = env.doJSON(http.MethodPost, "/login", map[string]string{
		"email":    "smtp@example.test",
		"password": "oldpassword123",
	}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected old password rejected (401), got %d", resp.StatusCode)
	}
	resp, body = env.doJSON(http.MethodPost, "/login", map[string]string{
		"email":    "smtp@example.test",
		"password": "newpassword999",
	}, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected new password accepted (200), got %d %s", resp.StatusCode, body)
	}
}

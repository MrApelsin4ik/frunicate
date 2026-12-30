// Package mail sends outbound email through an admin-configured SMTP relay
// -- there's no built-in mail server here, just a thin client for whatever
// the admin points it at (a real provider, or a local relay for
// self-hosting). Nothing in this package touches the database; the caller
// is responsible for loading/saving Config.
package mail

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
)

// Config holds an admin-entered SMTP relay's connection details. Password
// is the only field ever left out of a response to the frontend (see the
// admin handler) -- everything else is safe to echo back for editing.
type Config struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	FromName string `json:"fromName"`
	// UseTLS selects implicit TLS (typically port 465). Port 587/25 use
	// STARTTLS instead, negotiated automatically once connected -- that's
	// the common case and doesn't need a flag.
	UseTLS bool `json:"useTls"`
}

func (c Config) Configured() bool {
	return c.Host != "" && c.Port != 0 && c.From != ""
}

// Send delivers a plain-text email through cfg's relay. Auth is skipped
// entirely if Username is empty (some local/internal relays don't require
// it); otherwise it's PLAIN auth, which is fine over the TLS/STARTTLS
// connection this always negotiates.
func Send(cfg Config, to, subject, body string) error {
	if !cfg.Configured() {
		return fmt.Errorf("SMTP is not configured")
	}
	addr := net.JoinHostPort(cfg.Host, fmt.Sprintf("%d", cfg.Port))

	from := cfg.From
	if cfg.FromName != "" {
		from = fmt.Sprintf("%s <%s>", cfg.FromName, cfg.From)
	}
	msg := "From: " + from + "\r\n" +
		"To: " + to + "\r\n" +
		"Subject: " + subject + "\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" + body

	var auth smtp.Auth
	if cfg.Username != "" {
		auth = smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
	}

	if cfg.UseTLS {
		return sendImplicitTLS(cfg, addr, auth, to, []byte(msg))
	}
	return smtp.SendMail(addr, auth, cfg.From, []string{to}, []byte(msg))
}

// sendImplicitTLS handles the port-465-style relay: the TLS handshake
// happens before any SMTP command, so smtp.SendMail's plain-then-STARTTLS
// flow doesn't apply -- dial straight into tls.Dial instead.
func sendImplicitTLS(cfg Config, addr string, auth smtp.Auth, to string, msg []byte) error {
	conn, err := tls.Dial("tcp", addr, &tls.Config{ServerName: cfg.Host})
	if err != nil {
		return fmt.Errorf("tls dial: %w", err)
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return fmt.Errorf("smtp client: %w", err)
	}
	defer client.Close()

	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(cfg.From); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("smtp rcpt to: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close: %w", err)
	}
	return client.Quit()
}

// LooksLikeEmail is a deliberately loose check -- just enough to catch
// obvious mistakes before spending an SMTP round trip, not full RFC 5322
// validation (the verification-code step is the real check: if mail
// doesn't arrive, linking never completes).
func LooksLikeEmail(s string) bool {
	at := strings.IndexByte(s, '@')
	return at > 0 && at < len(s)-1 && !strings.ContainsAny(s, " \t\r\n")
}

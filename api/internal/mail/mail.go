// Package mail sends the signup emails (verification and password-reset codes).
// Without SMTP_URL it only logs them (LogSender); in RUNTIME_ENV=dev the last code
// sent to each address is kept for the dev-only /api/dev/last-code route (e2e).
package mail

import (
	"context"
	"fmt"
	"net"
	"net/smtp"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"go.uber.org/zap"
)

// Sender sends one plain-text email.
type Sender interface {
	Send(ctx context.Context, to, subject, body string) error
}

// Config is what New needs (from config.Config).
type Config struct {
	SMTPURL string // smtp://user:pass@host:port ; empty = log only
	From    string
	Env     string // dev keeps the last code per address
}

// New returns an SMTP sender when SMTPURL is set, else a LogSender.
func New(cfg Config, log *zap.Logger) Sender {
	if cfg.SMTPURL != "" {
		return &SMTPSender{URL: cfg.SMTPURL, From: cfg.From}
	}
	return &LogSender{Log: log, KeepCodes: cfg.Env == "dev"}
}

var codeRe = regexp.MustCompile(`\b[0-9]{6}\b`)

var (
	codesMu sync.Mutex
	codes   = map[string]string{}
)

// LastCode is the last 6-digit code LogSender sent to email (dev only; "" if none).
func LastCode(email string) string {
	codesMu.Lock()
	defer codesMu.Unlock()
	return codes[strings.ToLower(strings.TrimSpace(email))]
}

// LogSender logs emails instead of sending them.
type LogSender struct {
	Log       *zap.Logger
	KeepCodes bool
}

func (s *LogSender) Send(_ context.Context, to, subject, body string) error {
	if s.Log != nil {
		s.Log.Info("mail (not sent: SMTP_URL unset)", zap.String("to", to), zap.String("subject", subject))
	}
	if s.KeepCodes {
		if code := codeRe.FindString(body); code != "" {
			codesMu.Lock()
			codes[strings.ToLower(strings.TrimSpace(to))] = code
			codesMu.Unlock()
		}
	}
	return nil
}

// SMTPSender sends through an SMTP server (STARTTLS when offered, PLAIN auth when
// the URL carries a user).
type SMTPSender struct {
	URL  string
	From string
}

func (s *SMTPSender) Send(_ context.Context, to, subject, body string) error {
	u, err := url.Parse(s.URL)
	if err != nil {
		return fmt.Errorf("SMTP_URL: %w", err)
	}
	host := u.Hostname()
	addr := u.Host
	if u.Port() == "" {
		addr = net.JoinHostPort(host, "587")
	}
	var auth smtp.Auth
	if u.User != nil {
		pw, _ := u.User.Password()
		auth = smtp.PlainAuth("", u.User.Username(), pw, host)
	}
	msg := "From: " + s.From + "\r\nTo: " + to + "\r\nSubject: " + subject +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" + body
	return smtp.SendMail(addr, auth, s.From, []string{to}, []byte(msg))
}

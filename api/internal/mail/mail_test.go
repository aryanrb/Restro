package mail_test

import (
	"context"
	"testing"

	"go.uber.org/zap"

	"github.com/oneaccord/restro/api/internal/mail"
)

func TestLogSenderKeepsLastCodeOnlyInDev(t *testing.T) {
	ctx := context.Background()
	dev := mail.New(mail.Config{Env: "dev"}, zap.NewNop())
	if err := dev.Send(ctx, " Owner@Example.COM ", "Your code", "Your Restro code is 123456."); err != nil {
		t.Fatal(err)
	}
	if got := mail.LastCode("owner@example.com"); got != "123456" {
		t.Fatalf("LastCode = %q", got)
	}
	prod := mail.New(mail.Config{Env: "prod"}, zap.NewNop())
	_ = prod.Send(ctx, "other@example.com", "Your code", "Your Restro code is 654321.")
	if got := mail.LastCode("other@example.com"); got != "" {
		t.Fatalf("prod kept a code: %q", got)
	}
	if _, ok := mail.New(mail.Config{SMTPURL: "smtp://u:p@localhost:2525"}, zap.NewNop()).(*mail.SMTPSender); !ok {
		t.Fatal("SMTP_URL set must give an SMTP sender")
	}
}

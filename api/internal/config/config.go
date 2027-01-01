// Package config loads runtime configuration from the environment.
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// Config holds all runtime configuration. Restaurant-specific values live in the
// settings table, never here — this is deployment/infra config only.
type Config struct {
	Port        string
	DatabaseURL string
	Env         string // dev | prod
	// CORSOrigins is the browser origins allowed to call the API. Must be an
	// explicit list (not "*") because auth rides on session cookies, and the
	// CORS spec forbids a wildcard origin with credentials.
	CORSOrigins []string
	// CookieCrossSite sends session/device cookies as SameSite=None; Secure so a
	// web app on another site (e.g. Vercel) can log in. Set COOKIE_SAMESITE=none
	// (requires HTTPS). Default is Lax, for same-origin hosting and local dev.
	CookieCrossSite bool
	// Web Push (VAPID). All of VAPID_PUBLIC_KEY / VAPID_PRIVATE_KEY must be set to
	// enable push; VAPID_SUBJECT is a mailto: or https: contact for push services.
	VAPIDPublicKey  string
	VAPIDPrivateKey string
	VAPIDSubject    string
	// DBAppRole is the non-owner role the app runs as (SET ROLE after connecting),
	// so row-level security applies. Created by migration 023. DB_APP_ROLE.
	DBAppRole string

	// Signup and free trial.
	SignupEnabled        bool   // SIGNUP_ENABLED (default true): public Signup/GoogleSignup
	MailFrom             string // MAIL_FROM: sender of verification/reset emails
	SMTPURL              string // SMTP_URL: smtp://user:pass@host:port; empty = log emails only
	GoogleClientID       string // GOOGLE_CLIENT_ID: empty = Google sign-in off (failed_precondition)
	SeedOperatorEmail    string // SEED_OPERATOR_EMAIL / SEED_OPERATOR_PASSWORD: first Restro operator
	SeedOperatorPassword string
}

// Load reads config from the environment. A local .env is loaded if present, but
// real environment variables always win.
func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		Port:            getenv("PORT", "8080"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		Env:             getenv("RUNTIME_ENV", "prod"), // dev-only routes are opt-in
		CORSOrigins:     splitList(getenv("CORS_ORIGINS", "http://localhost:5173")),
		CookieCrossSite: strings.EqualFold(os.Getenv("COOKIE_SAMESITE"), "none"),
		VAPIDPublicKey:  strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY")),
		VAPIDPrivateKey: strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY")),
		VAPIDSubject:    strings.TrimSpace(os.Getenv("VAPID_SUBJECT")),
		DBAppRole:       getenv("DB_APP_ROLE", "restro_app"),

		SignupEnabled:        !strings.EqualFold(strings.TrimSpace(os.Getenv("SIGNUP_ENABLED")), "false"),
		MailFrom:             getenv("MAIL_FROM", "Restro <no-reply@restro.com.np>"),
		SMTPURL:              strings.TrimSpace(os.Getenv("SMTP_URL")),
		GoogleClientID:       strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")),
		SeedOperatorEmail:    strings.TrimSpace(os.Getenv("SEED_OPERATOR_EMAIL")),
		SeedOperatorPassword: os.Getenv("SEED_OPERATOR_PASSWORD"),
	}
	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	// Row-level security scopes live on the connection (SET ROLE restro_app,
	// app.restaurant_id); a transaction-mode pooler would hand them to other
	// requests. Use the direct (non-pooler) connection string.
	if strings.Contains(strings.ToLower(cfg.DatabaseURL), "-pooler.") {
		return nil, fmt.Errorf("DATABASE_URL points at a connection pooler; use the direct connection string (row-level security needs session state)")
	}
	return cfg, nil
}

// splitList parses a comma-separated env value into trimmed, non-empty entries.
func splitList(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

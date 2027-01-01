package config

import (
	"strings"
	"testing"
)

// An unset RUNTIME_ENV means production: dev-only routes (the last-code route)
// and non-Secure cookies must be opted into, never the default.
func TestEnvDefaultsToProd(t *testing.T) {
	t.Setenv("RUNTIME_ENV", "")
	t.Setenv("DATABASE_URL", "postgres://u:p@db.example.com:5432/restro")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Env != "prod" {
		t.Fatalf("Env = %q, want prod", cfg.Env)
	}
}

// Row-level security scopes live on the connection (SET ROLE, app.restaurant_id),
// so a transaction-mode pooler would mix them between requests: refuse to start.
func TestPooledDatabaseURLRefused(t *testing.T) {
	t.Setenv("RUNTIME_ENV", "prod")
	t.Setenv("DATABASE_URL", "postgres://u:p@ep-cool-name-123456-pooler.ap-southeast-1.aws.neon.tech/restro?sslmode=require")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "pooler") {
		t.Fatalf("err = %v, want a pooler error", err)
	}
}

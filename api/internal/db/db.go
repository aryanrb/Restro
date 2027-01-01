// Package db owns the pgx connection pool and the Tern migration runner.
package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/tern/v2/migrate"

	"github.com/oneaccord/restro/api/db/migrations"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// DefaultAppRole is the non-owner role the app runs as (created by migration 023).
const DefaultAppRole = "restro_app"

// New opens and verifies a pool that runs as DefaultAppRole.
func New(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return NewWithRole(ctx, url, DefaultAppRole)
}

// NewWithRole opens a pool whose connections SET ROLE appRole right after
// connecting (so row-level security applies even with the owner's credentials)
// and stamp the request's restaurant scope on every acquire (tenant.PrepareConn).
// Connectivity is checked with a plain connection, because appRole only exists
// once migrations have run (RunMigrations uses its own owner connection).
func NewWithRole(ctx context.Context, url, appRole string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	setRole := "SET ROLE " + pgx.Identifier{appRole}.Sanitize()
	cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		if _, err := conn.Exec(ctx, setRole); err != nil {
			return fmt.Errorf("set role %s: %w", appRole, err)
		}
		return nil
	}
	cfg.PrepareConn = tenant.PrepareConn
	conn, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
	if err != nil {
		return nil, err
	}
	_ = conn.Close(ctx)
	return pgxpool.NewWithConfig(ctx, cfg)
}

// RunMigrations applies all pending Tern migrations embedded under db/migrations.
// Safe to run on every boot — Tern skips already-applied versions. It runs on a
// dedicated connection as the connecting (owner) role, outside the pool's
// SET ROLE and tenant hooks.
func RunMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pgx.ConnectConfig(ctx, pool.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	defer conn.Close(ctx)

	m, err := migrate.NewMigrator(ctx, conn, "schema_version")
	if err != nil {
		return err
	}
	if err := m.LoadMigrations(migrations.FS); err != nil {
		return err
	}
	return m.Migrate(ctx)
}

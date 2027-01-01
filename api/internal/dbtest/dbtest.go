// Package dbtest holds helpers for DB-backed tests only (never imported by
// production code): the folded-in restaurant's scope, and an owner connection for
// fixture chores the app role may not do (TRUNCATE, trigger bypass).
package dbtest

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oneaccord/restro/api/internal/tenant"
)

// DefaultRestaurant is the restaurant migration 021 folds the pre-existing
// deployment into (fixed id). Single-restaurant fixtures act for it.
var DefaultRestaurant = uuid.MustParse("00000000-0000-0000-0000-000000000001")

// Ctx is a background context acting for DefaultRestaurant.
func Ctx() context.Context {
	return tenant.WithRestaurant(context.Background(), DefaultRestaurant)
}

var (
	adminOnce sync.Once
	admin     *pgxpool.Pool
)

// Admin is a pool on TEST_DATABASE_URL as the connecting (owner/superuser) role,
// without the app's SET ROLE or tenant hooks: row-level security does not apply.
// For fixture TRUNCATEs and trigger bypasses only. Panics without the env var
// (callers have already skipped).
func Admin() *pgxpool.Pool {
	adminOnce.Do(func() {
		p, err := pgxpool.New(context.Background(), os.Getenv("TEST_DATABASE_URL"))
		if err != nil {
			panic(err)
		}
		admin = p
	})
	return admin
}

// MustExec runs sql on Admin (as the owner: no RLS), failing t on error.
func MustExec(t testing.TB, sql string, args ...any) {
	t.Helper()
	if _, err := Admin().Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("admin exec %q: %v", sql, err)
	}
}

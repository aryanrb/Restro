// Package tenant decides which restaurant a database connection acts for.
//
// Every request context carries either one restaurant (WithRestaurant), or the
// explicit unscoped flag (Unscoped), or neither. PrepareConn, installed as the
// pool's PrepareConn hook, stamps that onto each connection as it is acquired:
// app.restaurant_id (read by the column defaults and the row-level-security
// policies) and app.bypass. A context with neither sees no tenant rows and can
// insert none — a missing scope fails closed.
//
// Unscoped is only for: auth lookups (sessions, login identities, devices),
// public guest/loyalty lookups by a global code, background jobs fanning out
// over restaurants, and the Restro console. Everything else runs scoped.
package tenant

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type ctxKey int

const (
	restaurantKey ctxKey = iota
	unscopedKey
)

// WithRestaurant returns ctx acting for restaurant id (and no longer unscoped).
func WithRestaurant(ctx context.Context, id uuid.UUID) context.Context {
	ctx = context.WithValue(ctx, unscopedKey, false)
	return context.WithValue(ctx, restaurantKey, id)
}

// RestaurantID is the restaurant ctx acts for; ok is false when there is none.
func RestaurantID(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(restaurantKey).(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}

// Unscoped returns ctx that reads and writes across all restaurants. It keeps
// any restaurant already in ctx (so new rows still default to it).
func Unscoped(ctx context.Context) context.Context {
	return context.WithValue(ctx, unscopedKey, true)
}

// IsUnscoped reports whether ctx was marked Unscoped.
func IsUnscoped(ctx context.Context) bool {
	v, _ := ctx.Value(unscopedKey).(bool)
	return v
}

// PrepareConn stamps ctx's scope onto conn. Install as pgxpool.Config.PrepareConn.
// It always runs (a pooled connection keeps the previous request's settings
// otherwise). On error the connection is dropped and the query fails.
func PrepareConn(ctx context.Context, conn *pgx.Conn) (bool, error) {
	rid := ""
	if id, ok := RestaurantID(ctx); ok {
		rid = id.String()
	}
	bypass := ""
	if IsUnscoped(ctx) {
		bypass = "on"
	}
	if _, err := conn.Exec(ctx, "SELECT set_config('app.restaurant_id', $1, false), set_config('app.bypass', $2, false)", rid, bypass); err != nil {
		return false, err
	}
	return true, nil
}

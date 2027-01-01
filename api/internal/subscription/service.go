// Package subscription is the SubscriptionService: a restaurant's trial/grace/paused state and its payment reports; the pause interceptor blocks new orders and bills while PAUSED.
//
// Skeleton (Task 4 of the multi-tenancy plan): every RPC answers unimplemented
// until its task fills it in.
package subscription

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oneaccord/restro/api/internal/db/sqlc"
)

// Service owns the SubscriptionService rules, DB access and errors.
type Service struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}

func New(pool *pgxpool.Pool, q *sqlc.Queries) *Service {
	return &Service{pool: pool, q: q}
}

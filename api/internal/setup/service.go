// Package setup is the SetupService: the owner's setup checklist, computed from the restaurant's data.
//
// Skeleton (Task 4 of the multi-tenancy plan): every RPC answers unimplemented
// until its task fills it in.
package setup

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oneaccord/restro/api/internal/db/sqlc"
)

// Service owns the SetupService rules, DB access and errors.
type Service struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}

func New(pool *pgxpool.Pool, q *sqlc.Queries) *Service {
	return &Service{pool: pool, q: q}
}

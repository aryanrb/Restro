// Package console is the ConsoleService: the Restro operators' console over all restaurants (role OPERATOR only, unscoped).
//
// Skeleton (Task 4 of the multi-tenancy plan): every RPC answers unimplemented
// until its task fills it in.
package console

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/mail"
)

// Service owns the ConsoleService rules, DB access and errors.
type Service struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
	auth *auth.Service
	mail mail.Sender
}

func New(pool *pgxpool.Pool, q *sqlc.Queries, authSvc *auth.Service, mailer mail.Sender) *Service {
	return &Service{pool: pool, q: q, auth: authSvc, mail: mailer}
}

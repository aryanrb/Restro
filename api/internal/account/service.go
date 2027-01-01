// Package account is the AccountService: self-serve signup, email verification, password reset and Google sign-in.
//
// Skeleton (Task 4 of the multi-tenancy plan): every RPC answers unimplemented
// until its task fills it in.
package account

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/config"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/googleauth"
	"github.com/oneaccord/restro/api/internal/mail"
)

// Service owns the AccountService rules, DB access and errors.
type Service struct {
	pool   *pgxpool.Pool
	q      *sqlc.Queries
	auth   *auth.Service
	mail   mail.Sender
	google googleauth.Verifier // nil = Google sign-in off
	cfg    *config.Config
}

func New(pool *pgxpool.Pool, q *sqlc.Queries, authSvc *auth.Service, mailer mail.Sender, google googleauth.Verifier, cfg *config.Config) *Service {
	return &Service{pool: pool, q: q, auth: authSvc, mail: mailer, google: google, cfg: cfg}
}

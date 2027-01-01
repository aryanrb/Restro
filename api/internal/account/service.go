// Package account is the AccountService: self-serve signup, email verification, password reset and Google sign-in.
package account

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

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
	log    *zap.Logger
}

func New(pool *pgxpool.Pool, q *sqlc.Queries, authSvc *auth.Service, mailer mail.Sender, google googleauth.Verifier, cfg *config.Config, log *zap.Logger) *Service {
	return &Service{pool: pool, q: q, auth: authSvc, mail: mailer, google: google, cfg: cfg, log: log}
}

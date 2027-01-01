// Package tenancy creates restaurants with all their per-restaurant rows and
// lists restaurants for background jobs. Which restaurant a DB connection acts
// for is the tenant package's job; this package only provisions.
package tenancy

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oneaccord/restro/api/internal/db/sqlc"
)

// NewRestaurant is what a new restaurant starts with.
type NewRestaurant struct {
	OrganisationName string
	Name             string
	TrialEndsAt      time.Time
	EmailVerified    bool
	VerifyBy         *time.Time // unverified signups pause after this; nil when verified
	Mobile           string
}

// CreateRestaurant inserts the organisation, the restaurant and that restaurant's
// singleton rows (settings in ESTIMATE mode named after it, alert/analytics/
// reservation/loyalty settings), its purchase counters and its copy of the
// built-in calendar. q must be bound to the caller's transaction: the transaction
// is switched to act for the new restaurant (set_config(..., true)) so every row
// is stamped with it, and stays so until it ends.
func CreateRestaurant(ctx context.Context, q *sqlc.Queries, in NewRestaurant) (sqlc.Restaurant, error) {
	org, err := q.CreateOrganisation(ctx, in.OrganisationName)
	if err != nil {
		return sqlc.Restaurant{}, fmt.Errorf("create organisation: %w", err)
	}
	var verifyBy pgtype.Timestamptz
	if in.VerifyBy != nil {
		verifyBy = pgtype.Timestamptz{Time: *in.VerifyBy, Valid: true}
	}
	r, err := q.CreateRestaurant(ctx, sqlc.CreateRestaurantParams{
		OrganisationID: org.ID, Name: in.Name, TrialEndsAt: in.TrialEndsAt,
		EmailVerified: in.EmailVerified, VerifyBy: verifyBy, Mobile: in.Mobile,
	})
	if err != nil {
		return sqlc.Restaurant{}, fmt.Errorf("create restaurant: %w", err)
	}
	if err := q.SetRestaurantScope(ctx, r.ID.String()); err != nil {
		return sqlc.Restaurant{}, fmt.Errorf("scope to new restaurant: %w", err)
	}
	if err := q.SeedRestaurantRows(ctx, in.Name); err != nil {
		return sqlc.Restaurant{}, fmt.Errorf("seed restaurant rows: %w", err)
	}
	return r, nil
}

// ListRestaurantIDs returns every restaurant, oldest first. Background jobs call
// it unscoped, then run once per restaurant.
func ListRestaurantIDs(ctx context.Context, q *sqlc.Queries) ([]uuid.UUID, error) {
	return q.ListRestaurantIDs(ctx)
}

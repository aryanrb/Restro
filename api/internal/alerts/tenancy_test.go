package alerts_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbtest"
	"github.com/oneaccord/restro/api/internal/tenancy"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// The background summary job runs once per restaurant, each in its own scope:
// every due restaurant gets its own summary push row.
func TestSummaryTimerRunsPerRestaurant(t *testing.T) {
	f := newFixture(t)
	f.configure(func(c *restaurantv1.AlertConfig) {
		c.OpeningHours = everyDay(hoursAround(-13*time.Hour), hoursAround(-time.Hour))
	})
	ctx := tenant.Unscoped(context.Background())
	tx, err := f.pool.Begin(ctx)
	f.must(err)
	b, err := tenancy.CreateRestaurant(ctx, sqlc.New(tx), tenancy.NewRestaurant{
		OrganisationName: "Summary B", Name: "Summary B " + uuid.NewString()[:6],
		TrialEndsAt: time.Now().AddDate(0, 0, 30), EmailVerified: true,
	})
	f.must(err)
	f.must(tx.Commit(ctx))
	// B has the same opening hours as A.
	dbtest.MustExec(t, `UPDATE alert_config SET opening_hours = (SELECT opening_hours FROM alert_config WHERE restaurant_id = $1) WHERE restaurant_id = $2`,
		dbtest.DefaultRestaurant, b.ID)
	dbtest.MustExec(t, `DELETE FROM alert_pushes`)

	f.al.SendDueSummariesAll(context.Background(), time.Now())

	for _, rid := range []uuid.UUID{dbtest.DefaultRestaurant, b.ID} {
		var n int
		f.must(dbtest.Admin().QueryRow(context.Background(),
			`SELECT count(*) FROM alert_pushes WHERE kind = 'SUMMARY' AND restaurant_id = $1`, rid).Scan(&n))
		if n == 0 {
			t.Fatalf("restaurant %v got no summary push", rid)
		}
	}
	// A's own view holds only A's pushes.
	for _, p := range f.pushes() {
		if p.RestaurantID != dbtest.DefaultRestaurant {
			t.Fatalf("A sees a push of %v", p.RestaurantID)
		}
	}
}

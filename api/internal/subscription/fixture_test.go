package subscription_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbtest"
	"github.com/oneaccord/restro/api/internal/tenancy"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// openPool connects to TEST_DATABASE_URL (skipping without it) and migrates.
func openPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run the subscription DB tests")
	}
	ctx := dbtest.Ctx()
	pool, err := db.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.RunMigrations(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

// shop is a fresh restaurant (30-day trial) with an owner, a waiter and a cook,
// each with a logged-in session. Fresh restaurants and unique emails mean no
// shared table needs truncating.
type shop struct {
	id                     uuid.UUID
	owner, waiter, kitchen string // session tokens
	ownerCtx, waiterCtx    context.Context
	menuItem               uuid.UUID
}

func newShop(t *testing.T, pool *pgxpool.Pool) *shop {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	un := tenant.Unscoped(context.Background())
	tx, err := pool.Begin(un)
	must(err)
	r, err := tenancy.CreateRestaurant(un, sqlc.New(tx), tenancy.NewRestaurant{
		OrganisationName: "Sub org", Name: "Sub " + uuid.NewString()[:6],
		TrialEndsAt: time.Now().AddDate(0, 0, 30), EmailVerified: true,
	})
	must(err)
	must(tx.Commit(un))

	s := &shop{id: r.ID}
	ctx := tenant.WithRestaurant(context.Background(), r.ID)
	q := sqlc.New(pool)
	authSvc := auth.NewService(pool, zap.NewNop())
	login := func(role string) string {
		email := role + "-" + uuid.NewString()[:8] + "@sub.example"
		ph, err := auth.HashSecret("secret123")
		must(err)
		_, err = q.CreateUser(ctx, sqlc.CreateUserParams{
			Name: role, Role: role, Email: pgtype.Text{String: email, Valid: true},
			PasswordHash: pgtype.Text{String: ph, Valid: true}, Language: "en", Active: true,
			RestaurantID: pgtype.UUID{Bytes: r.ID, Valid: true},
		})
		must(err)
		_, tok, err := authSvc.PasswordLogin(context.Background(), email, "secret123")
		must(err)
		return tok
	}
	s.owner, s.waiter, s.kitchen = login(auth.RoleOwner), login(auth.RoleWaiter), login(auth.RoleKitchen)
	actorCtx := func(tok string) context.Context {
		a := authSvc.ResolveActor(context.Background(), tok, "")
		return auth.WithActor(auth.Scope(context.Background(), a), a)
	}
	s.ownerCtx, s.waiterCtx = actorCtx(s.owner), actorCtx(s.waiter)

	var cat, station uuid.UUID
	must(pool.QueryRow(ctx, `INSERT INTO menu_categories (name_en) VALUES ('Snacks') RETURNING id`).Scan(&cat))
	must(pool.QueryRow(ctx, `INSERT INTO stations (name_en) VALUES ('Kitchen') RETURNING id`).Scan(&station))
	must(pool.QueryRow(ctx, `INSERT INTO menu_items (category_id, name_en, station_id, price_paisa) VALUES ($1, 'Momo', $2, 20000) RETURNING id`,
		cat, station).Scan(&s.menuItem))
	return s
}

// pause makes the restaurant PAUSED (manual pause, as an operator would).
func (s *shop) pause(t *testing.T) {
	t.Helper()
	dbtest.MustExec(t, `UPDATE restaurants SET paused = true WHERE id = $1`, s.id)
}

// reasonOf is the ErrorReason of a service error or of a Connect client error.
func reasonOf(err error) (restaurantv1.ErrorReason, string) {
	var ae *connecterr.Error
	if errors.As(err, &ae) {
		return ae.Reason, ae.Field
	}
	var ce *connect.Error
	if errors.As(err, &ce) {
		for _, d := range ce.Details() {
			if v, derr := d.Value(); derr == nil {
				if info, ok := v.(*restaurantv1.ErrorInfo); ok {
					return info.GetReason(), info.GetField()
				}
			}
		}
	}
	return restaurantv1.ErrorReason_ERROR_REASON_UNSPECIFIED, ""
}

func wantReason(t *testing.T, err error, reason restaurantv1.ErrorReason, field string) {
	t.Helper()
	got, f := reasonOf(err)
	if got != reason || f != field {
		t.Fatalf("got %v field %q (err %v), want %v field %q", got, f, err, reason, field)
	}
}

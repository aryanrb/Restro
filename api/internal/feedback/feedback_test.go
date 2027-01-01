package feedback_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbtest"
	"github.com/oneaccord/restro/api/internal/feedback"
	"github.com/oneaccord/restro/api/internal/tenancy"
	"github.com/oneaccord/restro/api/internal/tenant"
)

type fixture struct {
	t     *testing.T
	pool  *pgxpool.Pool
	svc   *feedback.Service
	owner context.Context // OWNER of the default restaurant
	auth  *auth.Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run feedback integration tests")
	}
	ctx := dbtest.Ctx()
	pool, err := db.New(ctx, url)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := db.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	dbtest.MustExec(t, `TRUNCATE ratings, payments, cbms_outbox, invoice_lines, order_item_modifiers, order_items,
		invoices, orders, processed_commands, audit_log, sessions, devices, users RESTART IDENTITY CASCADE`)
	authSvc := auth.NewService(pool, zap.NewNop())
	if _, err := authSvc.SeedOwner(ctx, "Ram", "owner", "owner123", "1111"); err != nil {
		t.Fatalf("seed owner: %v", err)
	}
	f := &fixture{t: t, pool: pool, svc: feedback.NewService(pool, zap.NewNop()), auth: authSvc}
	f.owner = f.login("owner", "owner123")
	return f
}

func (f *fixture) login(username, password string) context.Context {
	f.t.Helper()
	_, token, err := f.auth.PasswordLogin(dbtest.Ctx(), username, password)
	if err != nil {
		f.t.Fatalf("login: %v", err)
	}
	req := connect.NewRequest(&restaurantv1.ListRatingsResponse{})
	req.Header().Set("Authorization", "Bearer "+token)
	var out context.Context
	_, _ = f.auth.Interceptor()(func(c context.Context, _ connect.AnyRequest) (connect.AnyResponse, error) {
		out = c
		return nil, nil
	})(context.Background(), req)
	if !auth.ActorFrom(out).LoggedIn() {
		f.t.Fatal("actor not resolved")
	}
	return out
}

// issuedInvoice inserts an ISSUED bill in the restaurant ctx acts for and returns its feedback token.
func (f *fixture) issuedInvoice(ctx context.Context, place string) string {
	f.t.Helper()
	var token *string
	if err := f.pool.QueryRow(ctx, `INSERT INTO invoices (fiscal_year, number, mode, bs_date, bs_year, bs_month, bs_day,
		subtotal_paisa, discount_paisa, service_charge_paisa, taxable_paisa, vat_paisa, total_paisa, place, seller_name_en, display_number, issued_by_name)
		VALUES ('2083/84', (SELECT COALESCE(MAX(number), 0) + 1 FROM invoices), 'ESTIMATE', '2083.08.10', 2083, 8, 10, 1, 0, 0, 1, 0, 1, $1, 'Himalayan', 'E-1', 'Sita')
		RETURNING feedback_token`, place).Scan(&token); err != nil {
		f.t.Fatalf("insert invoice: %v", err)
	}
	if token == nil || len(*token) < 24 {
		f.t.Fatal("a new bill has no feedback token")
	}
	return *token
}

func rate(food, service, speed int32) *restaurantv1.SubmitRatingRequest {
	return &restaurantv1.SubmitRatingRequest{Food: food, Service: service, Speed: speed, Language: restaurantv1.Language_LANGUAGE_EN}
}

func wantReason(t *testing.T, err error, reason restaurantv1.ErrorReason) {
	t.Helper()
	var ae *connecterr.Error
	if !errors.As(err, &ae) || ae.Reason != reason {
		t.Fatalf("want %v, got %v", reason, err)
	}
}

var allTime = &restaurantv1.RatingsRangeRequest{FromUnix: 0, ToUnix: time.Now().Add(time.Hour).Unix()}

func TestRatingOncePerInvoice(t *testing.T) {
	f := newFixture(t)
	token := f.issuedInvoice(dbtest.Ctx(), "T4")
	public := context.Background() // no login, no restaurant: the token is the key

	link, err := f.svc.OpenRatingLink(public, token)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if link.Rated || link.Place != "T4" || link.RestaurantName.GetEn() != "Himalayan" {
		t.Fatalf("link = %+v", link)
	}

	req := rate(5, 4, 2)
	req.Token, req.Comment, req.Phone = token, "  slow momo  ", "+977 9841234567"
	if err := f.svc.SubmitRating(public, req); err != nil {
		t.Fatalf("submit: %v", err)
	}
	second := rate(1, 1, 1)
	second.Token = token
	wantReason(t, f.svc.SubmitRating(public, second), restaurantv1.ErrorReason_ERROR_REASON_ALREADY_HANDLED)

	if link, err = f.svc.OpenRatingLink(public, token); err != nil || !link.Rated {
		t.Fatalf("after rating: %+v %v", link, err)
	}
	_, err = f.svc.OpenRatingLink(public, "nope")
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_NOT_FOUND)

	list, err := f.svc.ListRatings(f.owner, allTime)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("list = %d ratings, want 1", len(list))
	}
	r := list[0]
	if r.Food != 5 || r.Service != 4 || r.Speed != 2 || r.Comment != "slow momo" || r.Phone != "9841234567" ||
		r.Table != "T4" || r.WaiterName != "Sita" || r.InvoiceNumber != "E-1" {
		t.Fatalf("rating = %+v", r)
	}
	sum, err := f.svc.GetRatingsSummary(f.owner, allTime)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if sum.Count != 1 || sum.GetAvg() != 3.7 || sum.GetSpeed() != 2 || len(sum.Low) != 1 {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestSubmitRatingValidates(t *testing.T) {
	f := newFixture(t)
	token := f.issuedInvoice(dbtest.Ctx(), "T1")
	for _, req := range []*restaurantv1.SubmitRatingRequest{rate(0, 3, 3), rate(3, 6, 3)} {
		req.Token = token
		wantReason(t, f.svc.SubmitRating(context.Background(), req), restaurantv1.ErrorReason_ERROR_REASON_INVALID)
	}
	req := rate(3, 3, 3)
	req.Token, req.Phone = token, "12345"
	wantReason(t, f.svc.SubmitRating(context.Background(), req), restaurantv1.ErrorReason_ERROR_REASON_INVALID)
}

func TestRatingsScopedToRestaurant(t *testing.T) {
	f := newFixture(t)
	a := f.issuedInvoice(dbtest.Ctx(), "A-table")

	// Restaurant B with its own bill and rating.
	uctx := tenant.Unscoped(dbtest.Ctx())
	tx, err := f.pool.Begin(uctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := tenancy.CreateRestaurant(uctx, sqlc.New(tx), tenancy.NewRestaurant{
		OrganisationName: "B", Name: "B Cafe " + uuid.NewString()[:8],
		TrialEndsAt: time.Now().AddDate(0, 0, 30), EmailVerified: true, Mobile: "9800000000",
	})
	if err != nil {
		t.Fatalf("create restaurant: %v", err)
	}
	if err := tx.Commit(uctx); err != nil {
		t.Fatal(err)
	}
	bctx := tenant.WithRestaurant(context.Background(), b.ID)
	bt := f.issuedInvoice(bctx, "B-table")

	for _, tok := range []string{a, bt} {
		req := rate(4, 4, 4)
		req.Token = tok
		if err := f.svc.SubmitRating(context.Background(), req); err != nil {
			t.Fatalf("submit %s: %v", tok, err)
		}
	}
	// The rating landed in the bill's own restaurant.
	var rid uuid.UUID
	if err := dbtest.Admin().QueryRow(context.Background(),
		`SELECT r.restaurant_id FROM ratings r JOIN invoices i ON i.id = r.invoice_id WHERE i.feedback_token = $1`, bt).Scan(&rid); err != nil || rid != b.ID {
		t.Fatalf("B rating restaurant = %v (%v), want %v", rid, err, b.ID)
	}

	list, err := f.svc.ListRatings(f.owner, allTime)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].Table != "A-table" {
		t.Fatalf("A sees %+v", list)
	}
	sum, err := f.svc.GetRatingsSummary(f.owner, allTime)
	if err != nil || sum.Count != 1 {
		t.Fatalf("A summary = %+v %v", sum, err)
	}
	// Row-level security: A's connection sees only A's rating.
	var n int
	if err := f.pool.QueryRow(dbtest.Ctx(), `SELECT count(*) FROM ratings`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("A-scoped count = %d (%v)", n, err)
	}
}

func TestRatingsReadIsOwnerOrManager(t *testing.T) {
	f := newFixture(t)
	hash, err := auth.HashSecret("secret123")
	if err != nil {
		t.Fatal(err)
	}
	dbtest.MustExec(t, `INSERT INTO users (restaurant_id, name, role, username, password_hash, language, active)
		VALUES ($1, 'Gita', 'WAITER', 'gita', $2, 'en', true)`, dbtest.DefaultRestaurant, hash)
	waiter := f.login("gita", "secret123")
	_, err = f.svc.ListRatings(waiter, allTime)
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_NOT_ALLOWED)
	_, err = f.svc.GetRatingsSummary(waiter, allTime)
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_NOT_ALLOWED)
}

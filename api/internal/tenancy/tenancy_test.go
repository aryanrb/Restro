package tenancy_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/oneaccord/restro/api/internal/dbtest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oneaccord/restro/api/internal/db"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/tenancy"
	"github.com/oneaccord/restro/api/internal/tenant"
)

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run tenancy integration tests")
	}
	ctx := dbtest.Ctx()
	pool, err := db.New(ctx, url)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	if err := db.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// scoped returns a dedicated connection acting for restaurant id.
func scoped(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) *pgxpool.Conn {
	t.Helper()
	ctx := dbtest.Ctx()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "SELECT set_config('app.restaurant_id', $1, false)", id.String()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(dbtest.Ctx(), "SELECT set_config('app.restaurant_id', '', false)")
		conn.Release()
	})
	return conn
}

// newRestaurant creates a restaurant B through tenancy.CreateRestaurant.
func newRestaurant(t *testing.T, pool *pgxpool.Pool, name string) sqlc.Restaurant {
	t.Helper()
	ctx := dbtest.Ctx()
	ctx = tenant.Unscoped(ctx)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	r, err := tenancy.CreateRestaurant(ctx, sqlc.New(tx), tenancy.NewRestaurant{
		OrganisationName: name, Name: name + " " + uuid.NewString()[:8],
		TrialEndsAt: time.Now().AddDate(0, 0, 30), EmailVerified: true, Mobile: "9800000000",
	})
	if err != nil {
		t.Fatalf("create restaurant: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return r
}

func firstRestaurant(t *testing.T, pool *pgxpool.Pool) sqlc.Restaurant {
	t.Helper()
	r, err := sqlc.New(pool).FirstRestaurant(tenant.Unscoped(dbtest.Ctx()))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCreateRestaurantSeedsItsRows(t *testing.T) {
	ctx := dbtest.Ctx()
	pool := newPool(t)
	a := firstRestaurant(t, pool)
	qa := sqlc.New(scoped(t, pool, a.ID))
	before, err := qa.GetSettings(ctx)
	if err != nil {
		t.Fatalf("A settings: %v", err)
	}

	b := newRestaurant(t, pool, "Seed Cafe")
	qb := sqlc.New(scoped(t, pool, b.ID))
	s, err := qb.GetSettings(ctx)
	if err != nil {
		t.Fatalf("B settings: %v", err)
	}
	if s.NameEn != b.Name || s.BillingMode != "ESTIMATE" {
		t.Fatalf("B settings = %q %q", s.NameEn, s.BillingMode)
	}
	if _, err := qb.GetAlertConfig(ctx); err != nil {
		t.Fatalf("B alert config: %v", err)
	}
	if _, err := qb.GetAnalyticsSettings(ctx); err != nil {
		t.Fatalf("B analytics settings: %v", err)
	}
	if _, err := qb.GetReservationSettings(ctx); err != nil {
		t.Fatalf("B reservation settings: %v", err)
	}
	if _, err := qb.GetLoyaltySettings(ctx); err != nil {
		t.Fatalf("B loyalty settings: %v", err)
	}
	if n, err := qb.AllocatePurchaseCounter(ctx, "PURCHASE"); err != nil || n != 1 {
		t.Fatalf("B first purchase number = %d, %v", n, err)
	}
	var builtIns int
	if err := scoped(t, pool, b.ID).QueryRow(ctx, "SELECT count(*) FROM calendar_events WHERE built_in AND restaurant_id = $1", b.ID).Scan(&builtIns); err != nil || builtIns == 0 {
		t.Fatalf("B built-in calendar events = %d, %v", builtIns, err)
	}
	after, err := qa.GetSettings(ctx)
	if err != nil || after.NameEn != before.NameEn || after.BillingMode != before.BillingMode {
		t.Fatalf("A settings changed: %+v -> %+v (%v)", before.NameEn, after.NameEn, err)
	}
}

// Two restaurants allocating invoice numbers concurrently in the same fiscal year
// each get their own gapless sequence from 1.
func TestInvoiceNumbersPerRestaurant(t *testing.T) {
	ctx := dbtest.Ctx()
	pool := newPool(t)
	a := firstRestaurant(t, pool)
	b := newRestaurant(t, pool, "Invoice Cafe")
	fy := fmt.Sprintf("T%07d", rand.IntN(10_000_000)) // a fiscal year no other run used

	var mu sync.Mutex
	got := map[uuid.UUID][]int32{}
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for _, r := range []uuid.UUID{a.ID, b.ID, a.ID, b.ID, a.ID, b.ID} {
		wg.Add(1)
		go func(rid uuid.UUID) {
			defer wg.Done()
			conn, err := pool.Acquire(ctx)
			if err != nil {
				errs <- err
				return
			}
			defer conn.Release()
			tx, err := conn.Begin(ctx)
			if err != nil {
				errs <- err
				return
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, "SELECT set_config('app.restaurant_id', $1, true)", rid.String()); err != nil {
				errs <- err
				return
			}
			n, err := sqlc.New(tx).AllocateInvoiceNumber(ctx, sqlc.AllocateInvoiceNumberParams{FiscalYear: fy, Mode: "TAX_INVOICE"})
			if err != nil {
				errs <- err
				return
			}
			time.Sleep(20 * time.Millisecond) // hold the counter row lock a little
			if err := tx.Commit(ctx); err != nil {
				errs <- err
				return
			}
			mu.Lock()
			got[rid] = append(got[rid], n)
			mu.Unlock()
		}(r)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	for _, rid := range []uuid.UUID{a.ID, b.ID} {
		nums := got[rid]
		slices.Sort(nums)
		if !slices.Equal(nums, []int32{1, 2, 3}) {
			t.Fatalf("restaurant %v numbers = %v, want [1 2 3]", rid, nums)
		}
	}
}

func isUniqueViolation(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func TestSamePhoneAndSupplierInTwoRestaurants(t *testing.T) {
	ctx := dbtest.Ctx()
	pool := newPool(t)
	a := newRestaurant(t, pool, "Phone A")
	b := newRestaurant(t, pool, "Phone B")
	phone := fmt.Sprintf("98%08d", rand.IntN(100_000_000))
	supplier := "Bhatbhateni " + uuid.NewString()[:6]

	for _, r := range []uuid.UUID{a.ID, b.ID} {
		c := scoped(t, pool, r)
		if _, err := c.Exec(ctx, "INSERT INTO customers (name, phone) VALUES ('Sita', $1)", phone); err != nil {
			t.Fatalf("customer in %v: %v", r, err)
		}
		if _, err := c.Exec(ctx, "INSERT INTO suppliers (name) VALUES ($1)", supplier); err != nil {
			t.Fatalf("supplier in %v: %v", r, err)
		}
	}
	c := scoped(t, pool, a.ID)
	if _, err := c.Exec(ctx, "INSERT INTO customers (name, phone) VALUES ('Gita', $1)", phone); !isUniqueViolation(err) {
		t.Fatalf("second phone in A: %v, want unique violation", err)
	}
	if _, err := c.Exec(ctx, "INSERT INTO suppliers (name) VALUES (upper($1))", supplier); !isUniqueViolation(err) {
		t.Fatalf("second supplier in A: %v, want unique violation", err)
	}
}

func TestInvoiceRestaurantImmutable(t *testing.T) {
	ctx := dbtest.Ctx()
	pool := newPool(t)
	a := newRestaurant(t, pool, "Immutable A")
	b := newRestaurant(t, pool, "Immutable B")
	c := scoped(t, pool, a.ID)
	var id uuid.UUID
	err := c.QueryRow(ctx, `INSERT INTO invoices (fiscal_year, number, mode, bs_date, bs_year, bs_month, bs_day,
		subtotal_paisa, discount_paisa, service_charge_paisa, taxable_paisa, vat_paisa, total_paisa)
		VALUES ('2082/83', 1, 'ESTIMATE', '2082-09-17', 2082, 9, 17, 100, 0, 0, 100, 0, 100) RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatalf("insert invoice: %v", err)
	}
	// As the owner (no RLS), so only the immutability trigger can stop it.
	if _, err := dbtest.Admin().Exec(ctx, "UPDATE invoices SET restaurant_id = $1 WHERE id = $2", b.ID, id); err == nil {
		t.Fatal("moving an invoice to another restaurant must fail")
	}
}

package tenant_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/oneaccord/restro/api/internal/db"
	"github.com/oneaccord/restro/api/internal/dbtest"
	"github.com/oneaccord/restro/api/internal/tenant"
)

func TestContextHelpers(t *testing.T) {
	ctx := context.Background()
	if _, ok := tenant.RestaurantID(ctx); ok || tenant.IsUnscoped(ctx) {
		t.Fatal("plain ctx must have no scope")
	}
	id := uuid.New()
	c := tenant.WithRestaurant(tenant.Unscoped(ctx), id)
	if got, ok := tenant.RestaurantID(c); !ok || got != id || tenant.IsUnscoped(c) {
		t.Fatalf("WithRestaurant: %v %v unscoped=%v", got, ok, tenant.IsUnscoped(c))
	}
	u := tenant.Unscoped(c)
	if got, _ := tenant.RestaurantID(u); !tenant.IsUnscoped(u) || got != id {
		t.Fatal("Unscoped keeps the restaurant and sets the flag")
	}
	if _, ok := tenant.RestaurantID(tenant.WithRestaurant(ctx, uuid.Nil)); ok {
		t.Fatal("uuid.Nil is no restaurant")
	}
}

// A context with no restaurant (a plumbing bug, a new code path) sees zero tenant
// rows and cannot insert any — never all rows.
func TestNoTenantSeesNothing(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL")
	}
	scoped := dbtest.Ctx()
	pool, err := db.New(scoped, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.RunMigrations(scoped, pool); err != nil {
		t.Fatal(err)
	}

	// Rows exist for the default restaurant.
	var cat, station uuid.UUID
	if err := pool.QueryRow(scoped, "INSERT INTO menu_categories (name_en) VALUES ('Scoped') RETURNING id").Scan(&cat); err != nil {
		t.Fatalf("scoped insert: %v", err)
	}
	if err := pool.QueryRow(scoped, "INSERT INTO stations (name_en) VALUES ('Kitchen') RETURNING id").Scan(&station); err != nil {
		t.Fatalf("scoped station: %v", err)
	}
	if _, err := pool.Exec(scoped, "INSERT INTO menu_items (category_id, name_en, station_id) VALUES ($1, 'Momo', $2)", cat, station); err != nil {
		t.Fatalf("scoped item: %v", err)
	}
	var n int
	if err := pool.QueryRow(scoped, "SELECT count(*) FROM menu_items").Scan(&n); err != nil || n == 0 {
		t.Fatalf("scoped ctx sees %d items (%v)", n, err)
	}

	plain := context.Background()
	for _, table := range []string{"orders", "menu_items", "menu_categories", "invoices", "settings", "users", "restaurants"} {
		if err := pool.QueryRow(plain, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n != 0 {
			t.Fatalf("no-tenant ctx sees %d rows of %s", n, table)
		}
	}
	if _, err := pool.Exec(plain, "INSERT INTO menu_items (category_id, name_en, station_id) VALUES ($1, 'Leak', $2)", cat, station); err == nil {
		t.Fatal("no-tenant ctx inserted a menu item")
	}
	// Unscoped sees across restaurants.
	if err := pool.QueryRow(tenant.Unscoped(plain), "SELECT count(*) FROM restaurants").Scan(&n); err != nil || n == 0 {
		t.Fatalf("unscoped sees %d restaurants (%v)", n, err)
	}
	// The app is not the table owner: it cannot switch RLS off.
	if _, err := pool.Exec(scoped, "ALTER TABLE menu_items DISABLE ROW LEVEL SECURITY"); err == nil {
		t.Fatal("app role could disable RLS")
	}
}

// The balance views must obey row-level security like their tables: a context
// with no restaurant sees no balances (a view normally runs with its owner's
// rights, which skip RLS).
func TestBalanceViewsObeyRLS(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL")
	}
	scoped := dbtest.Ctx()
	pool, err := db.New(scoped, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.RunMigrations(scoped, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(scoped, "INSERT INTO suppliers (name, opening_balance_paisa) VALUES ($1, 5000)", "Leaky Supplies "+uuid.NewString()); err != nil {
		t.Fatalf("supplier: %v", err)
	}
	if _, err := pool.Exec(scoped, "INSERT INTO customers (name) VALUES ($1)", "Leaky Customer "+uuid.NewString()); err != nil {
		t.Fatalf("customer: %v", err)
	}
	plain := context.Background()
	for _, view := range []string{"supplier_balances", "customer_balances"} {
		var n int
		if err := pool.QueryRow(plain, "SELECT count(*) FROM "+view).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", view, err)
		}
		if n != 0 {
			t.Fatalf("no-tenant ctx sees %d rows of %s", n, view)
		}
	}
}

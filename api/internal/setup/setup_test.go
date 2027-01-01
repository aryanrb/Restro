package setup_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbtest"
	"github.com/oneaccord/restro/api/internal/setup"
	"github.com/oneaccord/restro/api/internal/tenancy"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// Every test works on restaurants it creates itself, so nothing is truncated.

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run setup integration tests")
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

// fixture is one fresh restaurant (as a new signup has it) with an owner.
type fixture struct {
	t     *testing.T
	pool  *pgxpool.Pool
	svc   *setup.Service
	rid   uuid.UUID
	scope context.Context // scoped to the restaurant, no actor: for raw fixture inserts
	owner context.Context // scoped + actor OWNER
}

func newFixture(t *testing.T, pool *pgxpool.Pool) *fixture {
	t.Helper()
	ctx := tenant.Unscoped(context.Background())
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	r, err := tenancy.CreateRestaurant(ctx, sqlc.New(tx), tenancy.NewRestaurant{
		OrganisationName: "Setup Org", Name: "Setup " + uuid.NewString()[:8],
		TrialEndsAt: time.Now().AddDate(0, 0, 30), EmailVerified: true, Mobile: "9800000000",
	})
	if err != nil {
		t.Fatalf("create restaurant: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, pool: pool, svc: setup.New(pool, sqlc.New(pool)), rid: r.ID}
	f.scope = tenant.WithRestaurant(context.Background(), r.ID)
	f.owner = f.as("OWNER")
	return f
}

// as returns a context acting as a new user of the given role in this restaurant.
func (f *fixture) as(role string) context.Context {
	f.t.Helper()
	var id uuid.UUID
	if err := f.pool.QueryRow(f.scope,
		`INSERT INTO users (name, role, restaurant_id) VALUES ($1, $2, $3) RETURNING id`,
		role+" user", role, f.rid).Scan(&id); err != nil {
		f.t.Fatalf("insert %s: %v", role, err)
	}
	u, err := sqlc.New(f.pool).GetUserByID(f.scope, id)
	if err != nil {
		f.t.Fatalf("load user: %v", err)
	}
	return auth.WithActor(f.scope, &auth.Actor{User: &u, RestaurantID: f.rid})
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.scope, sql, args...); err != nil {
		f.t.Fatalf("exec %q: %v", sql, err)
	}
}

// addMenuItems adds n menu items (active as given) in a new category/station.
func (f *fixture) addMenuItems(n int, active bool) {
	f.t.Helper()
	var cat, st uuid.UUID
	if err := f.pool.QueryRow(f.scope, `INSERT INTO menu_categories (name_en) VALUES ('Food') RETURNING id`).Scan(&cat); err != nil {
		f.t.Fatal(err)
	}
	if err := f.pool.QueryRow(f.scope, `INSERT INTO stations (name_en) VALUES ('Kitchen') RETURNING id`).Scan(&st); err != nil {
		f.t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		f.exec(`INSERT INTO menu_items (category_id, station_id, name_en, price_paisa, active) VALUES ($1, $2, $3, 10000, $4)`,
			cat, st, "Item "+uuid.NewString()[:6], active)
	}
}

func (f *fixture) addTable() {
	f.t.Helper()
	var area uuid.UUID
	if err := f.pool.QueryRow(f.scope, `INSERT INTO areas (name_en) VALUES ('Hall') RETURNING id`).Scan(&area); err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO dining_tables (area_id, name) VALUES ($1, 'T1')`, area)
}

func (f *fixture) addStaff(role string, pin, active bool) {
	f.t.Helper()
	var pinHash any
	if pin {
		pinHash = "argon2id$fake"
	}
	f.exec(`INSERT INTO users (name, role, restaurant_id, pin_hash, active) VALUES ($1, $2, $3, $4, $5)`,
		role+" staff", role, f.rid, pinHash, active)
}

func (f *fixture) setBusiness(pan string) {
	f.exec(`UPDATE settings SET address = 'Thamel, Kathmandu', phone = '014000000', pan_number = $1 WHERE restaurant_id = $2`, pan, f.rid)
}

func (f *fixture) setQR() {
	f.exec(`UPDATE settings SET qr_fonepay_url = 'data:image/png;base64,AAAA' WHERE restaurant_id = $1`, f.rid)
}

var invoiceNo = int(time.Now().UnixNano() % 1_000_000)

func (f *fixture) addInvoice(status string) {
	f.t.Helper()
	invoiceNo++
	f.exec(`INSERT INTO invoices (fiscal_year, number, mode, bs_date, bs_year, bs_month, bs_day,
		subtotal_paisa, discount_paisa, service_charge_paisa, taxable_paisa, vat_paisa, total_paisa, status)
		VALUES ('2083/84', $1, 'ESTIMATE', '2083.09.17', 2083, 9, 17, 10000, 0, 0, 10000, 0, 10000, $2)`, invoiceNo, status)
}

func (f *fixture) checklist(ctx context.Context) *restaurantv1.Checklist {
	f.t.Helper()
	c, err := f.svc.GetChecklist(ctx)
	if err != nil {
		f.t.Fatalf("GetChecklist: %v", err)
	}
	return c
}

func doneSteps(c *restaurantv1.Checklist) map[restaurantv1.ChecklistStep]bool {
	m := map[restaurantv1.ChecklistStep]bool{}
	for _, s := range c.GetSteps() {
		if s.GetDone() {
			m[s.GetStep()] = true
		}
	}
	return m
}

func countDone(c *restaurantv1.Checklist) int { return len(doneSteps(c)) }

func wantReason(t *testing.T, err error, code connect.Code, reason restaurantv1.ErrorReason) {
	t.Helper()
	var ce *connecterr.Error
	if !errors.As(err, &ce) {
		t.Fatalf("want connecterr (%v/%v), got %v", code, reason, err)
	}
	if ce.Code != code || ce.Reason != reason {
		t.Fatalf("want %v/%v, got %v/%v (%s)", code, reason, ce.Code, ce.Reason, ce.Message)
	}
}

func TestChecklistFromData(t *testing.T) {
	f := newFixture(t, newPool(t))

	c := f.checklist(f.owner)
	if got := countDone(c); got != 0 {
		t.Fatalf("fresh restaurant: %d/7 done, want 0 (%v)", got, doneSteps(c))
	}
	want := []restaurantv1.ChecklistStep{
		restaurantv1.ChecklistStep_CHECKLIST_STEP_BUSINESS, restaurantv1.ChecklistStep_CHECKLIST_STEP_MENU,
		restaurantv1.ChecklistStep_CHECKLIST_STEP_TABLES, restaurantv1.ChecklistStep_CHECKLIST_STEP_STAFF,
		restaurantv1.ChecklistStep_CHECKLIST_STEP_PRINTER, restaurantv1.ChecklistStep_CHECKLIST_STEP_PAYMENT_QR,
		restaurantv1.ChecklistStep_CHECKLIST_STEP_FIRST_ORDER,
	}
	if len(c.GetSteps()) != len(want) {
		t.Fatalf("steps = %d, want 7", len(c.GetSteps()))
	}
	for i, s := range c.GetSteps() {
		if s.GetStep() != want[i] {
			t.Fatalf("step %d = %v, want %v", i, s.GetStep(), want[i])
		}
	}
	if c.GetDismissed() {
		t.Fatal("fresh checklist dismissed")
	}

	f.addMenuItems(5, true)
	f.addTable()
	f.addStaff("WAITER", true, true)
	f.setBusiness("123456789")
	f.setQR()
	c = f.checklist(f.owner)
	if got := countDone(c); got != 5 {
		t.Fatalf("after data: %d/7, want 5 (%v)", got, doneSteps(c))
	}
	if d := doneSteps(c); d[restaurantv1.ChecklistStep_CHECKLIST_STEP_PRINTER] || d[restaurantv1.ChecklistStep_CHECKLIST_STEP_FIRST_ORDER] {
		t.Fatalf("printer/first order ticked without data: %v", d)
	}

	if err := f.svc.MarkPrinterTested(f.owner); err != nil {
		t.Fatalf("MarkPrinterTested: %v", err)
	}
	if got := countDone(f.checklist(f.owner)); got != 6 {
		t.Fatalf("after printer: %d/7, want 6", got)
	}

	f.addInvoice("ISSUED")
	if got := countDone(f.checklist(f.owner)); got != 7 {
		t.Fatalf("after first bill: %d/7, want 7", got)
	}

	// The Mark* facts are audited in the restaurant's log.
	var n int
	if err := f.pool.QueryRow(f.scope, `SELECT count(*) FROM audit_log WHERE action = 'setup.printer_tested'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("audit rows for printer test = %d, want 1", n)
	}
}

func TestChecklistStepEdges(t *testing.T) {
	f := newFixture(t, newPool(t))

	f.addMenuItems(4, true)
	f.addMenuItems(3, false)                                                                                     // inactive items do not count
	f.addStaff("OWNER", true, true)                                                                              // owners do not count
	f.addStaff("WAITER", false, true)                                                                            // no PIN
	f.addStaff("CASHIER", true, false)                                                                           // inactive
	f.exec(`UPDATE settings SET address = '  ', phone = '01', pan_number = '1' WHERE restaurant_id = $1`, f.rid) // blank address
	f.addInvoice("CANCELLED")
	d := doneSteps(f.checklist(f.owner))
	for _, s := range []restaurantv1.ChecklistStep{
		restaurantv1.ChecklistStep_CHECKLIST_STEP_MENU, restaurantv1.ChecklistStep_CHECKLIST_STEP_STAFF,
		restaurantv1.ChecklistStep_CHECKLIST_STEP_BUSINESS, restaurantv1.ChecklistStep_CHECKLIST_STEP_FIRST_ORDER,
	} {
		if d[s] {
			t.Errorf("%v done, want not done", s)
		}
	}

	f.addMenuItems(1, true)
	f.addStaff("KITCHEN", true, true)
	d = doneSteps(f.checklist(f.owner))
	if !d[restaurantv1.ChecklistStep_CHECKLIST_STEP_MENU] || !d[restaurantv1.ChecklistStep_CHECKLIST_STEP_STAFF] {
		t.Fatalf("5 active items / kitchen with PIN not ticked: %v", d)
	}
}

func TestMarkNoPanAndCashOnly(t *testing.T) {
	f := newFixture(t, newPool(t))
	f.setBusiness("") // name, address, phone but no PAN

	d := doneSteps(f.checklist(f.owner))
	if d[restaurantv1.ChecklistStep_CHECKLIST_STEP_BUSINESS] || d[restaurantv1.ChecklistStep_CHECKLIST_STEP_PAYMENT_QR] {
		t.Fatalf("business/QR done before marks: %v", d)
	}

	if err := f.svc.MarkNoPan(f.owner); err != nil {
		t.Fatalf("MarkNoPan: %v", err)
	}
	if err := f.svc.MarkCashOnly(f.owner); err != nil {
		t.Fatalf("MarkCashOnly: %v", err)
	}
	d = doneSteps(f.checklist(f.owner))
	if !d[restaurantv1.ChecklistStep_CHECKLIST_STEP_BUSINESS] || !d[restaurantv1.ChecklistStep_CHECKLIST_STEP_PAYMENT_QR] {
		t.Fatalf("business/QR not done after marks: %v", d)
	}
	// Marking twice is harmless.
	if err := f.svc.MarkNoPan(f.owner); err != nil {
		t.Fatalf("MarkNoPan again: %v", err)
	}

	// No PAN does not excuse a missing address.
	f.exec(`UPDATE settings SET address = '' WHERE restaurant_id = $1`, f.rid)
	if doneSteps(f.checklist(f.owner))[restaurantv1.ChecklistStep_CHECKLIST_STEP_BUSINESS] {
		t.Fatal("business done without address")
	}
}

func TestChecklistRoles(t *testing.T) {
	f := newFixture(t, newPool(t))
	manager := f.as("MANAGER")
	waiter := f.as("WAITER")

	if _, err := f.svc.GetChecklist(manager); err != nil {
		t.Fatalf("manager GetChecklist: %v", err)
	}
	_, err := f.svc.GetChecklist(waiter)
	wantReason(t, err, connect.CodePermissionDenied, restaurantv1.ErrorReason_ERROR_REASON_NOT_ALLOWED)

	for name, fn := range map[string]func(context.Context) error{
		"MarkPrinterTested": f.svc.MarkPrinterTested, "MarkCashOnly": f.svc.MarkCashOnly,
		"MarkNoPan": f.svc.MarkNoPan, "Dismiss": f.svc.Dismiss,
	} {
		wantReason(t, fn(manager), connect.CodePermissionDenied, restaurantv1.ErrorReason_ERROR_REASON_NOT_ALLOWED)
		_ = name
	}

	_, err = f.svc.GetChecklist(f.scope) // logged out
	var ce *connecterr.Error
	if !errors.As(err, &ce) || ce.Code != connect.CodeUnauthenticated {
		t.Fatalf("logged out: want unauthenticated, got %v", err)
	}
}

func TestDismissNeedsFirstOrder(t *testing.T) {
	f := newFixture(t, newPool(t))

	err := f.svc.Dismiss(f.owner)
	var ce *connecterr.Error
	if !errors.As(err, &ce) || ce.Code != connect.CodeFailedPrecondition {
		t.Fatalf("dismiss before first order: want failed_precondition, got %v", err)
	}
	if f.checklist(f.owner).GetDismissed() {
		t.Fatal("dismissed although rejected")
	}

	f.addInvoice("ISSUED")
	if err := f.svc.Dismiss(f.owner); err != nil {
		t.Fatalf("Dismiss: %v", err)
	}
	if !f.checklist(f.owner).GetDismissed() {
		t.Fatal("not dismissed")
	}
}

func TestChecklistIsPerRestaurant(t *testing.T) {
	pool := newPool(t)
	a := newFixture(t, pool)
	b := newFixture(t, pool)

	a.addMenuItems(5, true)
	a.addTable()
	a.addStaff("WAITER", true, true)
	a.addInvoice("ISSUED")
	if err := a.svc.MarkPrinterTested(a.owner); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.MarkCashOnly(a.owner); err != nil {
		t.Fatal(err)
	}
	if got := countDone(a.checklist(a.owner)); got != 6 {
		t.Fatalf("A: %d/7, want 6 (all but business)", got)
	}
	if got := countDone(b.checklist(b.owner)); got != 0 {
		t.Fatalf("B: %d/7, want 0 (%v)", got, doneSteps(b.checklist(b.owner)))
	}
}

func TestHandlerGetChecklist(t *testing.T) {
	f := newFixture(t, newPool(t))
	f.addTable()
	h := setup.NewHandler(f.svc)

	resp, err := h.GetChecklist(f.owner, connect.NewRequest(&restaurantv1.GetChecklistRequest{}))
	if err != nil {
		t.Fatalf("GetChecklist: %v", err)
	}
	c := resp.Msg.GetChecklist()
	if len(c.GetSteps()) != 7 || !doneSteps(c)[restaurantv1.ChecklistStep_CHECKLIST_STEP_TABLES] {
		t.Fatalf("handler checklist = %v", c)
	}
	for name, call := range map[string]func() error{
		"MarkPrinterTested": func() error {
			_, e := h.MarkPrinterTested(f.owner, connect.NewRequest(&restaurantv1.MarkPrinterTestedRequest{}))
			return e
		},
		"MarkCashOnly": func() error {
			_, e := h.MarkCashOnly(f.owner, connect.NewRequest(&restaurantv1.MarkCashOnlyRequest{}))
			return e
		},
		"MarkNoPan": func() error {
			_, e := h.MarkNoPan(f.owner, connect.NewRequest(&restaurantv1.MarkNoPanRequest{}))
			return e
		},
	} {
		if err := call(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	_, err = h.Dismiss(f.owner, connect.NewRequest(&restaurantv1.DismissRequest{}))
	if err == nil {
		t.Fatal("Dismiss before first order succeeded via handler")
	}
	d := doneSteps(f.checklist(f.owner))
	if !d[restaurantv1.ChecklistStep_CHECKLIST_STEP_PRINTER] || !d[restaurantv1.ChecklistStep_CHECKLIST_STEP_PAYMENT_QR] {
		t.Fatalf("handler marks not recorded: %v", d)
	}
}

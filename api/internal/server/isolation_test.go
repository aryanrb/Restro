package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/config"
	"github.com/oneaccord/restro/api/internal/db"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbtest"
	"github.com/oneaccord/restro/api/internal/realtime"
	"github.com/oneaccord/restro/api/internal/server"
	"github.com/oneaccord/restro/api/internal/tenancy"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// twoRestaurants is a running server with restaurant A (the default one, with a
// menu, a table, an open order, a bill, a customer) and an empty restaurant B,
// each with a logged-in owner.
type twoRestaurants struct {
	t              *testing.T
	pool           *pgxpool.Pool
	hub            *realtime.Hub
	srv            *httptest.Server
	a, b           uuid.UUID
	tokenA, tokenB string
	emailB         string
	tableA         uuid.UUID
	codeA, codeB   string // guest table codes
	cardB          string // loyalty card token of B's member
}

func newTwoRestaurants(t *testing.T) *twoRestaurants {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run the isolation tests")
	}
	ctxA := dbtest.Ctx()
	pool, err := db.New(ctxA, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.RunMigrations(ctxA, pool); err != nil {
		t.Fatal(err)
	}
	dbtest.MustExec(t, `TRUNCATE users, sessions, devices, audit_log, processed_commands, orders, order_items,
		order_item_modifiers, invoices, invoice_lines, invoice_counters, payments, cbms_outbox, invoice_prints,
		customers, dining_tables, areas, menu_items, menu_categories, stations RESTART IDENTITY CASCADE`)
	f := &twoRestaurants{t: t, pool: pool, hub: realtime.NewHub(), a: dbtest.DefaultRestaurant}
	authSvc := auth.NewService(pool, zap.NewNop())

	// A: owner + data.
	if _, err := authSvc.SeedOwner(ctxA, "Ram", "owner", "owner123", "1111"); err != nil {
		t.Fatal(err)
	}
	if _, f.tokenA, err = authSvc.PasswordLogin(ctxA, "owner", "owner123"); err != nil {
		t.Fatal(err)
	}
	var owner, cat, station, area uuid.UUID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(pool.QueryRow(ctxA, `SELECT id FROM users WHERE username = 'owner'`).Scan(&owner))
	must(pool.QueryRow(ctxA, `INSERT INTO menu_categories (name_en) VALUES ('Snacks') RETURNING id`).Scan(&cat))
	must(pool.QueryRow(ctxA, `INSERT INTO stations (name_en) VALUES ('Kitchen') RETURNING id`).Scan(&station))
	_, err = pool.Exec(ctxA, `INSERT INTO menu_items (category_id, name_en, station_id, price_paisa) VALUES ($1, 'Momo', $2, 20000)`, cat, station)
	must(err)
	must(pool.QueryRow(ctxA, `INSERT INTO areas (name_en) VALUES ('Hall') RETURNING id`).Scan(&area))
	must(pool.QueryRow(ctxA, `INSERT INTO dining_tables (area_id, name) VALUES ($1, 'T1') RETURNING id, guest_code`, area).Scan(&f.tableA, &f.codeA))
	_, err = pool.Exec(ctxA, `INSERT INTO orders (client_id, type, waiter_user_id, table_id) VALUES (gen_random_uuid(), 'DINE_IN', $1, $2)`, owner, f.tableA)
	must(err)
	_, err = pool.Exec(ctxA, `INSERT INTO invoices (fiscal_year, number, mode, bs_date, bs_year, bs_month, bs_day,
		subtotal_paisa, discount_paisa, service_charge_paisa, taxable_paisa, vat_paisa, total_paisa)
		VALUES ('2083/84', 1, 'ESTIMATE', '2083.09.17', 2083, 9, 17, 20000, 0, 0, 20000, 0, 20000)`)
	must(err)
	_, err = pool.Exec(ctxA, `INSERT INTO customers (name, phone) VALUES ('Sita', '9800000001')`)
	must(err)

	// B: a fresh restaurant with an owner (email login), a table and a loyalty member.
	un := tenant.Unscoped(context.Background())
	tx, err := pool.Begin(un)
	must(err)
	b, err := tenancy.CreateRestaurant(un, sqlc.New(tx), tenancy.NewRestaurant{
		OrganisationName: "B org", Name: "Restaurant B " + uuid.NewString()[:6],
		TrialEndsAt: time.Now().AddDate(0, 0, 30), EmailVerified: true,
	})
	must(err)
	must(tx.Commit(un))
	f.b = b.ID
	ctxB := tenant.WithRestaurant(context.Background(), b.ID)
	f.emailB = "owner-" + uuid.NewString()[:8] + "@b.example"
	ph, err := auth.HashSecret("ownerB123")
	must(err)
	_, err = sqlc.New(pool).CreateUser(ctxB, sqlc.CreateUserParams{
		Name: "Bina", Role: auth.RoleOwner, Email: pgtype.Text{String: f.emailB, Valid: true},
		PasswordHash: pgtype.Text{String: ph, Valid: true}, Language: "en", Active: true,
		RestaurantID: pgtype.UUID{Bytes: b.ID, Valid: true},
	})
	must(err)
	if _, f.tokenB, err = authSvc.PasswordLogin(context.Background(), strings.ToUpper(f.emailB), "ownerB123"); err != nil {
		t.Fatal(err)
	}
	var areaB uuid.UUID
	must(pool.QueryRow(ctxB, `INSERT INTO areas (name_en) VALUES ('Garden') RETURNING id`).Scan(&areaB))
	must(pool.QueryRow(ctxB, `INSERT INTO dining_tables (area_id, name) VALUES ($1, 'G1') RETURNING guest_code`, areaB).Scan(&f.codeB))
	f.cardB = "card-" + uuid.NewString()
	_, err = pool.Exec(ctxB, `INSERT INTO customers (name, phone, loyalty_member, card_token) VALUES ('Bishnu Thapa', '9800000002', true, $1)`, f.cardB)
	must(err)

	f.srv = httptest.NewServer(server.New(server.Deps{Cfg: &config.Config{Env: "dev"}, Log: zap.NewNop(), Pool: pool, Hub: f.hub}))
	t.Cleanup(f.srv.Close)
	return f
}

// bearer authenticates every call of a client with token.
func bearer(token string) connect.ClientOption {
	return connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if token != "" {
				req.Header().Set("Authorization", "Bearer "+token)
			}
			return next(ctx, req)
		}
	}))
}

// counts is what one owner sees of the restaurant's data.
type counts struct{ items, orders, invoices, customers, liveTables, salesRows, sessionsOK int }

func (f *twoRestaurants) seen(token string) counts {
	f.t.Helper()
	ctx := context.Background()
	c := counts{}
	menu, err := restaurantv1connect.NewMenuServiceClient(http.DefaultClient, f.srv.URL+"/api", bearer(token)).GetMenu(ctx, connect.NewRequest(&restaurantv1.GetMenuRequest{}))
	if err != nil {
		f.t.Fatalf("GetMenu: %v", err)
	}
	c.items = len(menu.Msg.GetItems())
	open, err := restaurantv1connect.NewOrderServiceClient(http.DefaultClient, f.srv.URL+"/api", bearer(token)).ListOpenOrders(ctx, connect.NewRequest(&restaurantv1.ListOpenOrdersRequest{}))
	if err != nil {
		f.t.Fatalf("ListOpenOrders: %v", err)
	}
	c.orders = len(open.Msg.GetOrders())
	rng := &restaurantv1.InvoiceDayRange{FromUnix: time.Now().Add(-48 * time.Hour).Unix(), ToUnix: time.Now().Add(48 * time.Hour).Unix()}
	inv, err := restaurantv1connect.NewBillingServiceClient(http.DefaultClient, f.srv.URL+"/api", bearer(token)).ListInvoices(ctx,
		connect.NewRequest(&restaurantv1.ListInvoicesRequest{Filter: &restaurantv1.ListInvoicesRequest_AdRange{AdRange: rng}}))
	if err != nil {
		f.t.Fatalf("ListInvoices: %v", err)
	}
	c.invoices = len(inv.Msg.GetInvoices())
	cust, err := restaurantv1connect.NewCustomerServiceClient(http.DefaultClient, f.srv.URL+"/api", bearer(token)).ListCustomers(ctx, connect.NewRequest(&restaurantv1.ListCustomersRequest{}))
	if err != nil {
		f.t.Fatalf("ListCustomers: %v", err)
	}
	for _, x := range cust.Msg.GetCustomers() {
		if x.GetName() == "Sita" {
			c.customers++
		}
	}
	live, err := restaurantv1connect.NewLiveServiceClient(http.DefaultClient, f.srv.URL+"/api", bearer(token)).GetSnapshot(ctx, connect.NewRequest(&restaurantv1.GetLiveSnapshotRequest{}))
	if err != nil {
		f.t.Fatalf("GetSnapshot: %v", err)
	}
	for _, lt := range live.Msg.GetTables() {
		if lt.GetName() == "T1" {
			c.liveTables++
		}
	}
	sales, err := restaurantv1connect.NewReportServiceClient(http.DefaultClient, f.srv.URL+"/api", bearer(token)).SalesBook(ctx,
		connect.NewRequest(&restaurantv1.RangeRequest{FromUnix: rng.FromUnix, ToUnix: rng.ToUnix, IncludeEstimates: true}))
	if err != nil {
		f.t.Fatalf("SalesBook: %v", err)
	}
	c.salesRows = len(sales.Msg.GetRows())
	return c
}

func TestRestaurantBSeesNoneOfA(t *testing.T) {
	f := newTwoRestaurants(t)
	a := f.seen(f.tokenA)
	if a.items == 0 || a.orders == 0 || a.invoices == 0 || a.customers == 0 || a.liveTables == 0 || a.salesRows == 0 {
		t.Fatalf("A must see its own data: %+v", a)
	}
	if b := f.seen(f.tokenB); b != (counts{}) {
		t.Fatalf("B sees A's data: %+v", b)
	}
}

func TestLoginAndSessionWorkAcrossRestaurants(t *testing.T) {
	f := newTwoRestaurants(t)
	ctx := context.Background()
	cl := restaurantv1connect.NewAuthServiceClient(http.DefaultClient, f.srv.URL+"/api")
	for _, tc := range []struct {
		ident, pw string
		want      uuid.UUID
	}{{"owner", "owner123", f.a}, {" " + strings.ToUpper(f.emailB) + " ", "ownerB123", f.b}} {
		resp, err := cl.PasswordLogin(ctx, connect.NewRequest(&restaurantv1.PasswordLoginRequest{Username: tc.ident, Password: tc.pw}))
		if err != nil {
			t.Fatalf("login %q: %v", tc.ident, err)
		}
		cookie := resp.Header().Get("Set-Cookie")
		token := strings.TrimPrefix(strings.SplitN(cookie, ";", 2)[0], "rm_session=")
		sess, err := restaurantv1connect.NewAuthServiceClient(http.DefaultClient, f.srv.URL+"/api", bearer(token)).GetSession(ctx, connect.NewRequest(&restaurantv1.GetSessionRequest{}))
		if err != nil {
			t.Fatalf("session %q: %v", tc.ident, err)
		}
		if sess.Msg.GetUser() == nil || sess.Msg.GetRestaurantId() != tc.want.String() || sess.Msg.GetUser().GetRole() != restaurantv1.Role_ROLE_OWNER {
			t.Fatalf("session %q = %+v, want restaurant %v", tc.ident, sess.Msg, tc.want)
		}
	}
}

// dialWS opens a socket and returns a channel of the event types it receives.
func dialWS(t *testing.T, ctx context.Context, url string, hdr http.Header) <-chan realtime.Event {
	t.Helper()
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		t.Fatalf("dial %s: %v", url, err)
	}
	t.Cleanup(func() { conn.Close(websocket.StatusNormalClosure, "") })
	out := make(chan realtime.Event, 32)
	go func() {
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var ev realtime.Event
			if json.Unmarshal(data, &ev) == nil {
				out <- ev
			}
		}
	}()
	return out
}

func TestHubScopesEventsByRestaurant(t *testing.T) {
	f := newTwoRestaurants(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws := "ws" + strings.TrimPrefix(f.srv.URL, "http")
	evA := dialWS(t, ctx, ws+"/api/ws", http.Header{"Authorization": {"Bearer " + f.tokenA}})
	evB := dialWS(t, ctx, ws+"/api/ws", http.Header{"Authorization": {"Bearer " + f.tokenB}})
	guestA := dialWS(t, ctx, ws+"/api/guest/ws?t="+f.codeA, nil)

	inA := tenant.WithRestaurant(context.Background(), f.a)
	inB := tenant.WithRestaurant(context.Background(), f.b)
	// Sockets register after the upgrade: poke A until A's staff socket hears it.
	deadline := time.After(5 * time.Second)
	gotA := false
	for !gotA {
		f.hub.Broadcast(inA, realtime.Event{Type: "order.updated", ID: uuid.NewString()})
		select {
		case <-evA:
			gotA = true
		case <-time.After(50 * time.Millisecond):
		case <-deadline:
			t.Fatal("A's socket heard nothing")
		}
	}
	// A's table status reaches A's guest page; B's staff socket never hears A.
	f.hub.Broadcast(inA, realtime.Event{Type: "guest.status", ID: f.tableA.String()})
	select {
	case ev := <-guestA:
		if ev.Type != "guest.status" {
			t.Fatalf("guest got %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("A's guest page heard nothing")
	}
	select {
	case ev := <-evB:
		t.Fatalf("B's socket got A's event %+v", ev)
	case <-time.After(300 * time.Millisecond):
	}
	// The same event from B (a forged table id) reaches B, never A's guest page.
	f.hub.Broadcast(inB, realtime.Event{Type: "guest.status", ID: f.tableA.String()})
	select {
	case <-evB:
	case <-time.After(3 * time.Second):
		t.Fatal("B's socket did not hear B")
	}
	select {
	case ev := <-guestA:
		t.Fatalf("A's guest page got B's event %+v", ev)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestGuestAndLoyaltyPublicLookups(t *testing.T) {
	f := newTwoRestaurants(t)
	ctx := context.Background()
	guest := restaurantv1connect.NewGuestServiceClient(http.DefaultClient, f.srv.URL+"/api")
	menuA, err := guest.GetGuestMenu(ctx, connect.NewRequest(&restaurantv1.GetGuestMenuRequest{TableCode: f.codeA}))
	if err != nil {
		t.Fatalf("guest menu A: %v", err)
	}
	if menuA.Msg.GetTableName() != "T1" || len(menuA.Msg.GetMenu().GetItems()) == 0 {
		t.Fatalf("guest menu A = table %q, %d items", menuA.Msg.GetTableName(), len(menuA.Msg.GetMenu().GetItems()))
	}
	menuB, err := guest.GetGuestMenu(ctx, connect.NewRequest(&restaurantv1.GetGuestMenuRequest{TableCode: f.codeB}))
	if err != nil {
		t.Fatalf("guest menu B: %v", err)
	}
	if menuB.Msg.GetTableName() != "G1" || len(menuB.Msg.GetMenu().GetItems()) != 0 {
		t.Fatalf("guest menu B = table %q, %d items (A's menu leaked?)", menuB.Msg.GetTableName(), len(menuB.Msg.GetMenu().GetItems()))
	}
	// A logged-in A owner asking for B's card still gets B's card.
	card, err := restaurantv1connect.NewLoyaltyServiceClient(http.DefaultClient, f.srv.URL+"/api", bearer(f.tokenA)).GetCardStatus(ctx,
		connect.NewRequest(&restaurantv1.GetCardStatusRequest{Token: f.cardB}))
	if err != nil {
		t.Fatalf("card status B: %v", err)
	}
	if card.Msg.GetFirstName() != "Bishnu" {
		t.Fatalf("card first name = %q", card.Msg.GetFirstName())
	}
}

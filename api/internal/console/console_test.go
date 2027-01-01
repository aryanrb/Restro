package console_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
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
	"github.com/oneaccord/restro/api/internal/console"
	"github.com/oneaccord/restro/api/internal/db"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbtest"
	"github.com/oneaccord/restro/api/internal/tenancy"
	"github.com/oneaccord/restro/api/internal/tenant"
)

const day = 24 * time.Hour

// --- fakes for the injected Task 5 / Task 6 helpers and the mailer ---

type fakeSubs struct{}

func (fakeSubs) For(_ context.Context, _ *sqlc.Queries, r sqlc.Restaurant, _ time.Time) (*restaurantv1.Subscription, error) {
	return &restaurantv1.Subscription{State: restaurantv1.SubscriptionState_SUBSCRIPTION_STATE_TRIAL, Founding: r.Founding, PriceNpr: r.PriceNpr}, nil
}

type issued struct{ email, purpose string }

type fakeCodes struct {
	mu    sync.Mutex
	calls []issued
}

func (f *fakeCodes) IssueCode(_ context.Context, _ *sqlc.Queries, email, purpose string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, issued{email, purpose})
	return "123456", nil
}

type sent struct{ to, subject, body string }

type fakeMail struct {
	mu   sync.Mutex
	sent []sent
}

func (f *fakeMail) Send(_ context.Context, to, subject, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sent{to, subject, body})
	return nil
}

type fixture struct {
	pool     *pgxpool.Pool
	q        *sqlc.Queries
	authSvc  *auth.Service
	svc      *console.Service
	codes    *fakeCodes
	mail     *fakeMail
	operator *auth.Actor
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run console integration tests")
	}
	ctx := dbtest.Ctx()
	pool, err := db.New(ctx, url)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	if err := db.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	dbtest.MustExec(t, "TRUNCATE sessions, devices, audit_log, processed_commands, payment_reports, restaurant_notes, users RESTART IDENTITY CASCADE")
	t.Cleanup(pool.Close)
	q := sqlc.New(pool)
	authSvc := auth.NewService(pool, zap.NewNop())
	f := &fixture{pool: pool, q: q, authSvc: authSvc, codes: &fakeCodes{}, mail: &fakeMail{}}
	f.svc = console.New(pool, q, authSvc, f.mail, fakeSubs{}, f.codes)

	if created, err := console.SeedOperator(context.Background(), q, "Ops@Restro.com ", "operatorpass"); err != nil || !created {
		t.Fatalf("seed operator: %v %v", created, err)
	}
	op, err := q.GetUserByEmail(tenant.Unscoped(context.Background()), "ops@restro.com")
	if err != nil {
		t.Fatalf("get operator: %v", err)
	}
	f.operator = &auth.Actor{User: &op}
	return f
}

// opCtx is what the auth interceptor gives an operator: no restaurant, not unscoped.
func (f *fixture) opCtx() context.Context {
	return auth.WithActor(context.Background(), f.operator)
}

// newRestaurant creates a restaurant (with its settings rows) and, when
// ownerEmail is set, its owner. Restaurants are never truncated, so names get a
// unique suffix.
func (f *fixture) newRestaurant(t *testing.T, name, ownerEmail, mobile string) sqlc.Restaurant {
	t.Helper()
	ctx := tenant.Unscoped(context.Background())
	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	qtx := f.q.WithTx(tx)
	r, err := tenancy.CreateRestaurant(ctx, qtx, tenancy.NewRestaurant{
		OrganisationName: name + " org", Name: name + " " + uuid.NewString()[:8],
		TrialEndsAt: time.Now().Add(30 * day), EmailVerified: true, Mobile: mobile,
	})
	if err != nil {
		t.Fatalf("create restaurant: %v", err)
	}
	if ownerEmail != "" {
		ph, _ := auth.HashSecret("ownerpass1")
		if _, err := qtx.CreateUser(ctx, sqlc.CreateUserParams{
			Name: "Owner of " + name, Role: auth.RoleOwner,
			PasswordHash: pgtype.Text{String: ph, Valid: true}, Language: "en", Active: true,
			Email:        pgtype.Text{String: ownerEmail, Valid: true},
			RestaurantID: pgtype.UUID{Bytes: r.ID, Valid: true},
		}); err != nil {
			t.Fatalf("create owner: %v", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *fixture) restaurant(t *testing.T, id uuid.UUID) sqlc.Restaurant {
	t.Helper()
	r, err := f.q.GetRestaurant(tenant.Unscoped(context.Background()), id)
	if err != nil {
		t.Fatalf("get restaurant: %v", err)
	}
	return r
}

func (f *fixture) pendingReport(t *testing.T, restaurantID uuid.UUID) string {
	t.Helper()
	var id uuid.UUID
	if err := dbtest.Admin().QueryRow(context.Background(),
		"INSERT INTO payment_reports (restaurant_id, amount_npr, method, reference) VALUES ($1, 12000, 'QR', 'ref-1') RETURNING id",
		restaurantID).Scan(&id); err != nil {
		t.Fatalf("insert report: %v", err)
	}
	return id.String()
}

// auditRestaurants is the restaurant of every audit row with action.
func auditRestaurants(t *testing.T, action string) []uuid.UUID {
	t.Helper()
	rows, err := dbtest.Admin().Query(context.Background(), "SELECT restaurant_id FROM audit_log WHERE action = $1 ORDER BY id", action)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

func wantAudit(t *testing.T, action string, restaurantID uuid.UUID) {
	t.Helper()
	got := auditRestaurants(t, action)
	if len(got) != 1 || got[0] != restaurantID {
		t.Fatalf("audit %s restaurants = %v, want [%v]", action, got, restaurantID)
	}
}

func wantReason(t *testing.T, err error, reason restaurantv1.ErrorReason) *connecterr.Error {
	t.Helper()
	var ae *connecterr.Error
	if !errors.As(err, &ae) {
		t.Fatalf("want *connecterr.Error with %v, got %v", reason, err)
	}
	if ae.Reason != reason {
		t.Fatalf("reason = %v, want %v (%v)", ae.Reason, reason, err)
	}
	return ae
}

func wantInvalidField(t *testing.T, err error, field string) {
	t.Helper()
	ae := wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_INVALID)
	if ae.Field != field {
		t.Fatalf("invalid field = %q, want %q", ae.Field, field)
	}
}

// randomMobile is a valid, practically unique mobile (restaurants are never truncated).
func randomMobile() string {
	d := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, uuid.NewString()+uuid.NewString())
	return "98" + d[:8]
}

func near(t *testing.T, what string, got, want time.Time) {
	t.Helper()
	if d := got.Sub(want); d < -time.Minute || d > time.Minute {
		t.Fatalf("%s = %v, want ~%v", what, got, want)
	}
}

// --- tests ---

func TestConsoleRequiresOperator(t *testing.T) {
	f := newFixture(t)
	r := f.newRestaurant(t, "Guarded", "guard@x.com", "9800000001")
	owner, err := f.q.GetUserByEmail(tenant.Unscoped(context.Background()), "guard@x.com")
	if err != nil {
		t.Fatal(err)
	}
	ownerCtx := tenant.WithRestaurant(auth.WithActor(context.Background(), &auth.Actor{User: &owner, RestaurantID: r.ID, Restaurant: &r}), r.ID)
	rid := r.ID.String()
	calls := map[string]func(context.Context) error{
		"ListRestaurants":    func(c context.Context) error { _, err := f.svc.ListRestaurants(c, ""); return err },
		"ListPaymentReports": func(c context.Context) error { _, err := f.svc.ListPaymentReports(c); return err },
		"ConfirmPayment":     func(c context.Context) error { return f.svc.ConfirmPayment(c, uuid.NewString()) },
		"RejectPayment":      func(c context.Context) error { return f.svc.RejectPayment(c, uuid.NewString(), "x") },
		"ExtendTrial":        func(c context.Context) error { return f.svc.ExtendTrial(c, rid, 7) },
		"SetPaused":          func(c context.Context) error { return f.svc.SetPaused(c, rid, true) },
		"SetFounding":        func(c context.Context) error { return f.svc.SetFounding(c, rid, true) },
		"SetBillingMode": func(c context.Context) error {
			return f.svc.SetBillingMode(c, rid, restaurantv1.BillingMode_BILLING_MODE_TAX_INVOICE)
		},
		"AddNote":            func(c context.Context) error { return f.svc.AddNote(c, rid, "hi") },
		"ResetOwnerPassword": func(c context.Context) error { return f.svc.ResetOwnerPassword(c, rid) },
	}
	for name, call := range calls {
		wantReason(t, call(ownerCtx), restaurantv1.ErrorReason_ERROR_REASON_NOT_ALLOWED)
		var ae *connecterr.Error
		if err := call(context.Background()); !errors.As(err, &ae) || ae.Code != connect.CodeUnauthenticated {
			t.Fatalf("%s logged out: want unauthenticated, got %v", name, err)
		}
	}
	if got := f.restaurant(t, r.ID); got.Paused || got.Founding {
		t.Fatalf("owner changed the restaurant: %+v", got)
	}
}

func TestConfirmPaymentExtendsAndUnpauses(t *testing.T) {
	f := newFixture(t)
	ctx := f.opCtx()

	// Paid until 10 days from now, manually paused: the year is added to paid_until.
	a := f.newRestaurant(t, "Paying", "paying@x.com", "9800000002")
	dbtest.MustExec(t, "UPDATE restaurants SET paused = true, paid_until = now() + interval '10 days' WHERE id = $1", a.ID)
	rep := f.pendingReport(t, a.ID)
	if err := f.svc.ConfirmPayment(ctx, rep); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	got := f.restaurant(t, a.ID)
	if got.Paused || !got.PaidUntil.Valid {
		t.Fatalf("after confirm: %+v", got)
	}
	near(t, "paid_until", got.PaidUntil.Time, time.Now().Add(375*day))

	reports, err := f.svc.ListPaymentReports(ctx)
	if err != nil || len(reports) != 1 {
		t.Fatalf("list reports: %v %d", err, len(reports))
	}
	if r := reports[0]; r.Status != restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_CONFIRMED ||
		r.RestaurantId != a.ID.String() || r.AmountNpr != 12000 || r.Method != restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_QR {
		t.Fatalf("report = %+v", r)
	}
	wantAudit(t, "console.payment.confirm", a.ID)

	// Deciding it again is rejected.
	wantInvalidField(t, f.svc.ConfirmPayment(ctx, rep), "id")

	// Never paid (paid_until null): a year from now.
	b := f.newRestaurant(t, "First pay", "", "")
	if err := f.svc.ConfirmPayment(ctx, f.pendingReport(t, b.ID)); err != nil {
		t.Fatalf("confirm b: %v", err)
	}
	near(t, "b paid_until", f.restaurant(t, b.ID).PaidUntil.Time, time.Now().Add(365*day))

	// Lapsed (paid_until in the past): a year from now, not from the old date.
	c := f.newRestaurant(t, "Lapsed", "", "")
	dbtest.MustExec(t, "UPDATE restaurants SET paid_until = now() - interval '20 days' WHERE id = $1", c.ID)
	if err := f.svc.ConfirmPayment(ctx, f.pendingReport(t, c.ID)); err != nil {
		t.Fatalf("confirm c: %v", err)
	}
	near(t, "c paid_until", f.restaurant(t, c.ID).PaidUntil.Time, time.Now().Add(365*day))

	wantReason(t, f.svc.ConfirmPayment(ctx, uuid.NewString()), restaurantv1.ErrorReason_ERROR_REASON_NOT_FOUND)
}

func TestRejectNeedsReason(t *testing.T) {
	f := newFixture(t)
	ctx := f.opCtx()
	r := f.newRestaurant(t, "Rejected", "", "")
	rep := f.pendingReport(t, r.ID)

	wantInvalidField(t, f.svc.RejectPayment(ctx, rep, "   "), "reason")
	if err := f.svc.RejectPayment(ctx, rep, "  no such transfer "); err != nil {
		t.Fatalf("reject: %v", err)
	}
	reports, err := f.svc.ListPaymentReports(ctx)
	if err != nil || len(reports) != 1 {
		t.Fatalf("list: %v %d", err, len(reports))
	}
	if reports[0].Status != restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_REJECTED || reports[0].Reason != "no such transfer" {
		t.Fatalf("report = %+v", reports[0])
	}
	if got := f.restaurant(t, r.ID); got.PaidUntil.Valid {
		t.Fatalf("rejecting must not extend: %+v", got)
	}
	wantAudit(t, "console.payment.reject", r.ID)
	wantInvalidField(t, f.svc.RejectPayment(ctx, rep, "again"), "id")
}

func TestExtendTrial(t *testing.T) {
	f := newFixture(t)
	ctx := f.opCtx()

	// Trial already ended: the extension counts from now.
	ended := f.newRestaurant(t, "Ended", "", "")
	dbtest.MustExec(t, "UPDATE restaurants SET trial_ends_at = now() - interval '5 days' WHERE id = $1", ended.ID)
	if err := f.svc.ExtendTrial(ctx, ended.ID.String(), 7); err != nil {
		t.Fatalf("extend: %v", err)
	}
	near(t, "ended trial", f.restaurant(t, ended.ID).TrialEndsAt, time.Now().Add(7*day))

	// Trial still running: the extension counts from its end.
	running := f.newRestaurant(t, "Running", "", "")
	dbtest.MustExec(t, "UPDATE restaurants SET trial_ends_at = now() + interval '10 days' WHERE id = $1", running.ID)
	if err := f.svc.ExtendTrial(ctx, running.ID.String(), 30); err != nil {
		t.Fatalf("extend: %v", err)
	}
	near(t, "running trial", f.restaurant(t, running.ID).TrialEndsAt, time.Now().Add(40*day))
	if got := auditRestaurants(t, "console.trial.extend"); len(got) != 2 || got[0] != ended.ID || got[1] != running.ID {
		t.Fatalf("audit = %v", got)
	}

	wantInvalidField(t, f.svc.ExtendTrial(ctx, running.ID.String(), 14), "days")
	wantReason(t, f.svc.ExtendTrial(ctx, uuid.NewString(), 7), restaurantv1.ErrorReason_ERROR_REASON_NOT_FOUND)
	wantInvalidField(t, f.svc.ExtendTrial(ctx, "not-a-uuid", 7), "restaurant_id")
}

func TestListFilterAndDuplicatePan(t *testing.T) {
	f := newFixture(t)
	ctx := f.opCtx()
	marker := "Zq" + uuid.NewString()[:6]
	pan := "9" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	mobileB := randomMobile()
	a := f.newRestaurant(t, marker+" Momo", "momo-"+marker+"@x.com", randomMobile())
	b := f.newRestaurant(t, marker+" Thakali", "", mobileB)
	c := f.newRestaurant(t, "Other "+uuid.NewString()[:6], "other-"+marker+"@x.com", randomMobile())
	dbtest.MustExec(t, "UPDATE settings SET pan_number = $1 WHERE restaurant_id = ANY($2::uuid[])", pan, []uuid.UUID{a.ID, b.ID})
	dbtest.MustExec(t, "UPDATE settings SET pan_number = $1, address = 'Lakeside', phone = '061-1' WHERE restaurant_id = $2", pan+"1", c.ID)
	dbtest.MustExec(t, "UPDATE restaurants SET printer_tested = true, cash_only = true WHERE id = $1", c.ID)
	if err := f.svc.AddNote(ctx, a.ID.String(), "called owner"); err != nil {
		t.Fatalf("note: %v", err)
	}

	byID := func(list []*restaurantv1.RestaurantSummary) map[string]*restaurantv1.RestaurantSummary {
		m := map[string]*restaurantv1.RestaurantSummary{}
		for _, s := range list {
			m[s.Id] = s
		}
		return m
	}

	all, err := f.svc.ListRestaurants(ctx, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	m := byID(all)
	for _, r := range []sqlc.Restaurant{a, b, c} {
		if m[r.ID.String()] == nil {
			t.Fatalf("restaurant %s missing from unfiltered list", r.Name)
		}
	}
	sa, sb, sc := m[a.ID.String()], m[b.ID.String()], m[c.ID.String()]
	if !sa.DuplicatePan || !sb.DuplicatePan || sc.DuplicatePan {
		t.Fatalf("duplicate_pan a=%v b=%v c=%v", sa.DuplicatePan, sb.DuplicatePan, sc.DuplicatePan)
	}
	if !strings.EqualFold(sa.OwnerEmail, "momo-"+marker+"@x.com") || sb.OwnerEmail != "" {
		t.Fatalf("owner email a=%q b=%q", sa.OwnerEmail, sb.OwnerEmail)
	}
	if sa.Mobile != a.Mobile || sa.Name != a.Name || sa.BillingMode != restaurantv1.BillingMode_BILLING_MODE_ESTIMATE {
		t.Fatalf("summary a = %+v", sa)
	}
	if sa.Subscription == nil || sa.Subscription.State != restaurantv1.SubscriptionState_SUBSCRIPTION_STATE_TRIAL {
		t.Fatalf("subscription a = %+v", sa.Subscription)
	}
	if len(sa.Notes) != 1 || sa.Notes[0].Text != "called owner" || sa.Notes[0].By != f.operator.User.Name || len(sb.Notes) != 0 {
		t.Fatalf("notes a=%+v b=%+v", sa.Notes, sb.Notes)
	}
	// c: business (name, address, phone, PAN) + printer + payment (cash only) = 3 of 7.
	if sa.ChecklistDone != 0 || sc.ChecklistDone != 3 {
		t.Fatalf("checklist a=%d c=%d", sa.ChecklistDone, sc.ChecklistDone)
	}

	ids := func(filter string) map[string]*restaurantv1.RestaurantSummary {
		t.Helper()
		list, err := f.svc.ListRestaurants(ctx, filter)
		if err != nil {
			t.Fatalf("list %q: %v", filter, err)
		}
		return byID(list)
	}
	if got := ids(strings.ToUpper(marker)); len(got) != 3 || got[a.ID.String()] == nil || got[b.ID.String()] == nil || got[c.ID.String()] == nil {
		t.Fatalf("filter by marker (name or email, any case) = %d", len(got)) // c matches by owner email
	}
	if got := ids("  " + marker + " thakali  "); len(got) != 1 || got[b.ID.String()] == nil {
		t.Fatalf("filter is trimmed and case-insensitive: %d", len(got))
	}
	if got := ids(" " + mobileB[2:] + " "); len(got) != 1 || got[b.ID.String()] == nil {
		t.Fatalf("filter by mobile = %v", got)
	}
	if got := ids("%"); got[a.ID.String()] != nil {
		t.Fatalf("%% must be a literal, not a wildcard")
	}
}

func TestSetBillingModeWritesThatRestaurant(t *testing.T) {
	f := newFixture(t)
	ctx := f.opCtx()
	a := f.newRestaurant(t, "Mode A", "", "")
	b := f.newRestaurant(t, "Mode B", "", "")
	if err := f.svc.SetBillingMode(ctx, b.ID.String(), restaurantv1.BillingMode_BILLING_MODE_TAX_INVOICE); err != nil {
		t.Fatalf("set mode: %v", err)
	}
	modeOf := func(id uuid.UUID) string {
		s, err := f.q.GetSettings(tenant.WithRestaurant(context.Background(), id))
		if err != nil {
			t.Fatalf("settings: %v", err)
		}
		return s.BillingMode
	}
	if modeOf(b.ID) != "TAX_INVOICE" || modeOf(a.ID) != "ESTIMATE" {
		t.Fatalf("modes a=%s b=%s", modeOf(a.ID), modeOf(b.ID))
	}
	wantAudit(t, "console.billing_mode.set", b.ID)
	wantInvalidField(t, f.svc.SetBillingMode(ctx, b.ID.String(), restaurantv1.BillingMode_BILLING_MODE_UNSPECIFIED), "mode")

	list, err := f.svc.ListRestaurants(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.Id == b.ID.String() && s.BillingMode != restaurantv1.BillingMode_BILLING_MODE_TAX_INVOICE {
			t.Fatalf("list billing mode = %v", s.BillingMode)
		}
	}
}

func TestPauseFoundingNotesAndOwnerReset(t *testing.T) {
	f := newFixture(t)
	ctx := f.opCtx()
	r := f.newRestaurant(t, "Flags", "Flags-Owner@X.com", "")
	rid := r.ID.String()

	if err := f.svc.SetPaused(ctx, rid, true); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetFounding(ctx, rid, true); err != nil {
		t.Fatal(err)
	}
	if got := f.restaurant(t, r.ID); !got.Paused || !got.Founding {
		t.Fatalf("flags = %+v", got)
	}
	if err := f.svc.SetPaused(ctx, rid, false); err != nil {
		t.Fatal(err)
	}
	if f.restaurant(t, r.ID).Paused {
		t.Fatal("still paused")
	}
	wantAudit(t, "console.founding.set", r.ID)
	if got := auditRestaurants(t, "console.paused.set"); len(got) != 2 {
		t.Fatalf("paused audit = %v", got)
	}

	wantInvalidField(t, f.svc.AddNote(ctx, rid, "  "), "text")
	if err := f.svc.AddNote(ctx, rid, "  wants a demo  "); err != nil {
		t.Fatal(err)
	}
	notes, err := f.q.ListRestaurantNotes(tenant.Unscoped(context.Background()), r.ID)
	if err != nil || len(notes) != 1 || notes[0].Text != "wants a demo" || notes[0].ByName != f.operator.User.Name {
		t.Fatalf("notes: %v %+v", err, notes)
	}
	wantAudit(t, "console.note.add", r.ID)

	if err := f.svc.ResetOwnerPassword(ctx, rid); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if len(f.codes.calls) != 1 || f.codes.calls[0] != (issued{"flags-owner@x.com", "RESET"}) {
		t.Fatalf("codes = %+v", f.codes.calls)
	}
	if len(f.mail.sent) != 1 || f.mail.sent[0].to != "flags-owner@x.com" || !strings.Contains(f.mail.sent[0].body, "123456") {
		t.Fatalf("mail = %+v", f.mail.sent)
	}
	wantAudit(t, "console.owner_password.reset", r.ID)

	// A restaurant whose owner has no login email cannot be reset by email.
	noEmail := f.newRestaurant(t, "No email", "", "")
	wantReason(t, f.svc.ResetOwnerPassword(ctx, noEmail.ID.String()), restaurantv1.ErrorReason_ERROR_REASON_NOT_FOUND)
}

func TestOperatorLoginLandsWithoutRestaurant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// Seeding again is a no-op.
	if created, err := console.SeedOperator(ctx, f.q, "second@restro.com", "operatorpass"); err != nil || created {
		t.Fatalf("second seed: %v %v", created, err)
	}

	_, token, err := f.authSvc.PasswordLogin(ctx, "OPS@restro.com", "operatorpass")
	if err != nil {
		t.Fatalf("operator login: %v", err)
	}
	actor := f.authSvc.ResolveActor(ctx, token, "")
	if !actor.LoggedIn() || actor.User.Role != auth.RoleOperator || actor.RestaurantID != uuid.Nil {
		t.Fatalf("actor = %+v", actor)
	}
	resp, err := auth.NewHandler(f.authSvc, false).GetSession(auth.WithActor(ctx, actor), connect.NewRequest(&restaurantv1.GetSessionRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Msg.RestaurantId != "" || resp.Msg.User.GetRole() != restaurantv1.Role_ROLE_OPERATOR {
		t.Fatalf("session = %+v", resp.Msg)
	}
	// And the console works from that session's context.
	if _, err := f.svc.ListRestaurants(auth.WithActor(ctx, actor), ""); err != nil {
		t.Fatalf("list as logged-in operator: %v", err)
	}
}

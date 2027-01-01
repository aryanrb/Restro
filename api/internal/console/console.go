// Package console is the ConsoleService: the Restro operators' console over all
// restaurants. Every method requires role OPERATOR and runs unscoped
// (tenant.Unscoped); a mutation then scopes its transaction to the affected
// restaurant (SetRestaurantScope), so its writes and its audit_log row belong
// to that restaurant only.
package console

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/audit"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbx"
	"github.com/oneaccord/restro/api/internal/mail"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// SubscriptionReader is a restaurant's subscription as the client sees it
// (SubscriptionService, Task 5).
type SubscriptionReader interface {
	For(ctx context.Context, q *sqlc.Queries, r sqlc.Restaurant, now time.Time) (*restaurantv1.Subscription, error)
}

// CodeIssuer stores a fresh one-time code for email and returns it
// (AccountService, Task 6). purpose is e.g. "RESET".
type CodeIssuer interface {
	IssueCode(ctx context.Context, q *sqlc.Queries, email, purpose string) (string, error)
}

// Service owns the ConsoleService rules, DB access and errors.
type Service struct {
	pool  *pgxpool.Pool
	q     *sqlc.Queries
	auth  *auth.Service
	mail  mail.Sender
	subs  SubscriptionReader
	codes CodeIssuer
	now   func() time.Time
}

func New(pool *pgxpool.Pool, q *sqlc.Queries, authSvc *auth.Service, mailer mail.Sender, subs SubscriptionReader, codes CodeIssuer) *Service {
	return &Service{pool: pool, q: q, auth: authSvc, mail: mailer, subs: subs, codes: codes, now: time.Now}
}

const year = 365 * 24 * time.Hour

// SeedOperator creates the first Restro operator (no restaurant) from email and
// password. No-op (false) when any operator exists.
func SeedOperator(ctx context.Context, q *sqlc.Queries, email, password string) (bool, error) {
	ctx = tenant.Unscoped(ctx)
	n, err := q.CountOperators(ctx)
	if err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	ph, err := auth.HashSecret(password)
	if err != nil {
		return false, err
	}
	if _, err := q.CreateUser(ctx, sqlc.CreateUserParams{
		Name: "Restro operator", Role: auth.RoleOperator,
		PasswordHash: dbx.Text(ph), Language: "en", Active: true,
		Email: dbx.Text(auth.NormaliseEmail(email)),
	}); err != nil {
		return false, err
	}
	return true, nil
}

// operator checks the role and returns the actor with an unscoped ctx.
func operator(ctx context.Context) (context.Context, *auth.Actor, error) {
	a, err := auth.RequireRole(ctx, auth.RoleOperator)
	if err != nil {
		return nil, nil, err
	}
	return tenant.Unscoped(ctx), a, nil
}

func parseID(field, s string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		return uuid.Nil, connecterr.Invalid(field, "not a valid id")
	}
	return id, nil
}

// inRestaurant runs fn in a transaction scoped to restaurant rid.
func (s *Service) inRestaurant(ctx context.Context, rid uuid.UUID, fn func(q *sqlc.Queries) error) error {
	return dbx.WithTx(ctx, s.pool, s.q, func(q *sqlc.Queries) error {
		if err := q.SetRestaurantScope(ctx, rid.String()); err != nil {
			return connecterr.Internal(err)
		}
		return fn(q)
	})
}

// lockRestaurant locks restaurant rid (NOT_FOUND if there is none).
func lockRestaurant(ctx context.Context, q *sqlc.Queries, rid uuid.UUID) (sqlc.Restaurant, error) {
	r, err := q.ConsoleGetRestaurantForUpdate(ctx, rid)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, connecterr.NotFound("restaurant not found")
	}
	if err != nil {
		return r, connecterr.Internal(err)
	}
	return r, nil
}

func writeAudit(ctx context.Context, q *sqlc.Queries, a *auth.Actor, action, entity, entityID string, before, after any, reason string) error {
	e := audit.Entry{ActorID: a.User.ID, Action: action, Entity: entity, EntityID: entityID, Reason: reason}
	if before != nil {
		e.Before = audit.JSON(before)
	}
	if after != nil {
		e.After = audit.JSON(after)
	}
	if err := audit.Write(ctx, q, e); err != nil {
		return connecterr.Internal(err)
	}
	return nil
}

// likePattern turns free text into an ILIKE "contains" pattern (” = all).
func likePattern(filter string) string {
	f := strings.TrimSpace(filter)
	if f == "" {
		return ""
	}
	f = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f)
	return "%" + f + "%"
}

// ListRestaurants is every restaurant matching filter (name, owner email or mobile).
func (s *Service) ListRestaurants(ctx context.Context, filter string) ([]*restaurantv1.RestaurantSummary, error) {
	ctx, _, err := operator(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ConsoleListRestaurants(ctx, likePattern(filter))
	if err != nil {
		return nil, connecterr.Internal(err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	notes, err := s.q.ConsoleListNotes(ctx, ids)
	if err != nil {
		return nil, connecterr.Internal(err)
	}
	byRestaurant := map[uuid.UUID][]*restaurantv1.RestaurantNote{}
	for _, n := range notes {
		byRestaurant[n.RestaurantID] = append(byRestaurant[n.RestaurantID], protoNote(n))
	}
	now := s.now()
	out := make([]*restaurantv1.RestaurantSummary, 0, len(rows))
	for _, r := range rows {
		sub, err := s.subs.For(ctx, s.q, restaurantOf(r), now)
		if err != nil {
			return nil, connecterr.Internal(err)
		}
		out = append(out, protoSummary(r, sub, byRestaurant[r.ID]))
	}
	return out, nil
}

// ListPaymentReports is every payment report, newest first.
func (s *Service) ListPaymentReports(ctx context.Context) ([]*restaurantv1.PaymentReport, error) {
	ctx, _, err := operator(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ConsoleListPaymentReports(ctx)
	if err != nil {
		return nil, connecterr.Internal(err)
	}
	out := make([]*restaurantv1.PaymentReport, 0, len(rows))
	for _, r := range rows {
		out = append(out, protoReport(r))
	}
	return out, nil
}

// decide locks PENDING report id in its restaurant's scope and runs fn.
func (s *Service) decide(ctx context.Context, id string, fn func(q *sqlc.Queries, rep sqlc.ConsoleGetPaymentReportForUpdateRow) error) error {
	rid, err := parseID("id", id)
	if err != nil {
		return err
	}
	// Unscoped read to learn the restaurant; re-read and locked in its scope below.
	rep, err := s.q.ConsoleGetPaymentReportForUpdate(ctx, rid)
	if errors.Is(err, pgx.ErrNoRows) {
		return connecterr.NotFound("payment report not found")
	}
	if err != nil {
		return connecterr.Internal(err)
	}
	return s.inRestaurant(ctx, rep.RestaurantID, func(q *sqlc.Queries) error {
		rep, err := q.ConsoleGetPaymentReportForUpdate(ctx, rid)
		if err != nil {
			return connecterr.Internal(err)
		}
		if rep.Status != "PENDING" {
			return connecterr.Invalid("id", "this payment report was already decided")
		}
		return fn(q, rep)
	})
}

// ConfirmPayment accepts a PENDING report: paid a year past max(now, paid_until), unpaused.
func (s *Service) ConfirmPayment(ctx context.Context, id string) error {
	ctx, a, err := operator(ctx)
	if err != nil {
		return err
	}
	return s.decide(ctx, id, func(q *sqlc.Queries, rep sqlc.ConsoleGetPaymentReportForUpdateRow) error {
		r, err := lockRestaurant(ctx, q, rep.RestaurantID)
		if err != nil {
			return err
		}
		from := s.now()
		if r.PaidUntil.Valid && r.PaidUntil.Time.After(from) {
			from = r.PaidUntil.Time
		}
		paidUntil := from.Add(year)
		if _, err := q.ConsoleSetPaidUntil(ctx, sqlc.ConsoleSetPaidUntilParams{
			PaidUntil: pgtype.Timestamptz{Time: paidUntil, Valid: true}, ID: r.ID,
		}); err != nil {
			return connecterr.Internal(err)
		}
		if err := q.ConsoleDecidePaymentReport(ctx, sqlc.ConsoleDecidePaymentReportParams{
			Status: "CONFIRMED", DecidedBy: dbx.UUID(a.User.ID), ID: rep.ID,
		}); err != nil {
			return connecterr.Internal(err)
		}
		return writeAudit(ctx, q, a, "console.payment.confirm", "payment_report", rep.ID.String(),
			map[string]any{"paid_until": nullTime(r.PaidUntil), "paused": r.Paused},
			map[string]any{"paid_until": paidUntil, "paused": false, "amount_npr": rep.AmountNpr}, "")
	})
}

// RejectPayment declines a PENDING report with a reason.
func (s *Service) RejectPayment(ctx context.Context, id, reason string) error {
	ctx, a, err := operator(ctx)
	if err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return connecterr.Invalid("reason", "a reason is required")
	}
	return s.decide(ctx, id, func(q *sqlc.Queries, rep sqlc.ConsoleGetPaymentReportForUpdateRow) error {
		if err := q.ConsoleDecidePaymentReport(ctx, sqlc.ConsoleDecidePaymentReportParams{
			Status: "REJECTED", Reason: reason, DecidedBy: dbx.UUID(a.User.ID), ID: rep.ID,
		}); err != nil {
			return connecterr.Internal(err)
		}
		return writeAudit(ctx, q, a, "console.payment.reject", "payment_report", rep.ID.String(),
			nil, map[string]any{"amount_npr": rep.AmountNpr}, reason)
	})
}

// ExtendTrial moves the trial end to max(now, trial_ends_at) + days (7 or 30).
func (s *Service) ExtendTrial(ctx context.Context, restaurantID string, days int32) error {
	ctx, a, err := operator(ctx)
	if err != nil {
		return err
	}
	rid, err := parseID("restaurant_id", restaurantID)
	if err != nil {
		return err
	}
	if days != 7 && days != 30 {
		return connecterr.Invalid("days", "extend by 7 or 30 days")
	}
	return s.inRestaurant(ctx, rid, func(q *sqlc.Queries) error {
		r, err := lockRestaurant(ctx, q, rid)
		if err != nil {
			return err
		}
		from := s.now()
		if r.TrialEndsAt.After(from) {
			from = r.TrialEndsAt
		}
		ends := from.Add(time.Duration(days) * 24 * time.Hour)
		if _, err := q.ConsoleSetTrialEndsAt(ctx, sqlc.ConsoleSetTrialEndsAtParams{TrialEndsAt: ends, ID: rid}); err != nil {
			return connecterr.Internal(err)
		}
		return writeAudit(ctx, q, a, "console.trial.extend", "restaurant", rid.String(),
			map[string]any{"trial_ends_at": r.TrialEndsAt}, map[string]any{"trial_ends_at": ends, "days": days}, "")
	})
}

// SetPaused pauses or unpauses a restaurant by hand.
func (s *Service) SetPaused(ctx context.Context, restaurantID string, paused bool) error {
	return s.setFlag(ctx, restaurantID, "console.paused.set", "paused", paused,
		func(r sqlc.Restaurant) bool { return r.Paused },
		func(ctx context.Context, q *sqlc.Queries, id uuid.UUID) error {
			_, err := q.ConsoleSetPaused(ctx, sqlc.ConsoleSetPausedParams{Paused: paused, ID: id})
			return err
		})
}

// SetFounding marks a restaurant as a founding customer (or not).
func (s *Service) SetFounding(ctx context.Context, restaurantID string, founding bool) error {
	return s.setFlag(ctx, restaurantID, "console.founding.set", "founding", founding,
		func(r sqlc.Restaurant) bool { return r.Founding },
		func(ctx context.Context, q *sqlc.Queries, id uuid.UUID) error {
			_, err := q.ConsoleSetFounding(ctx, sqlc.ConsoleSetFoundingParams{Founding: founding, ID: id})
			return err
		})
}

func (s *Service) setFlag(ctx context.Context, restaurantID, action, key string, value bool,
	get func(sqlc.Restaurant) bool, set func(ctx context.Context, q *sqlc.Queries, id uuid.UUID) error) error {
	ctx, a, err := operator(ctx)
	if err != nil {
		return err
	}
	rid, err := parseID("restaurant_id", restaurantID)
	if err != nil {
		return err
	}
	return s.inRestaurant(ctx, rid, func(q *sqlc.Queries) error {
		r, err := lockRestaurant(ctx, q, rid)
		if err != nil {
			return err
		}
		if err := set(ctx, q, rid); err != nil {
			return connecterr.Internal(err)
		}
		return writeAudit(ctx, q, a, action, "restaurant", rid.String(),
			map[string]any{key: get(r)}, map[string]any{key: value}, "")
	})
}

// SetBillingMode switches that restaurant's settings between ESTIMATE and TAX_INVOICE.
func (s *Service) SetBillingMode(ctx context.Context, restaurantID string, mode restaurantv1.BillingMode) error {
	ctx, a, err := operator(ctx)
	if err != nil {
		return err
	}
	rid, err := parseID("restaurant_id", restaurantID)
	if err != nil {
		return err
	}
	var m string
	switch mode {
	case restaurantv1.BillingMode_BILLING_MODE_ESTIMATE:
		m = "ESTIMATE"
	case restaurantv1.BillingMode_BILLING_MODE_TAX_INVOICE:
		m = "TAX_INVOICE"
	default:
		return connecterr.Invalid("mode", "choose ESTIMATE or TAX_INVOICE")
	}
	return s.inRestaurant(ctx, rid, func(q *sqlc.Queries) error {
		before, err := q.ConsoleGetBillingMode(ctx, rid)
		if errors.Is(err, pgx.ErrNoRows) {
			return connecterr.NotFound("restaurant not found")
		}
		if err != nil {
			return connecterr.Internal(err)
		}
		if err := q.ConsoleSetBillingMode(ctx, sqlc.ConsoleSetBillingModeParams{BillingMode: m, RestaurantID: rid}); err != nil {
			return connecterr.Internal(err)
		}
		return writeAudit(ctx, q, a, "console.billing_mode.set", "settings", rid.String(),
			map[string]any{"billing_mode": before}, map[string]any{"billing_mode": m}, "")
	})
}

// AddNote records an operator note on a restaurant (by = the operator's name).
func (s *Service) AddNote(ctx context.Context, restaurantID, text string) error {
	ctx, a, err := operator(ctx)
	if err != nil {
		return err
	}
	rid, err := parseID("restaurant_id", restaurantID)
	if err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return connecterr.Invalid("text", "the note is empty")
	}
	return s.inRestaurant(ctx, rid, func(q *sqlc.Queries) error {
		if _, err := lockRestaurant(ctx, q, rid); err != nil {
			return err
		}
		n, err := q.ConsoleAddNote(ctx, sqlc.ConsoleAddNoteParams{RestaurantID: rid, ByName: a.User.Name, Text: text})
		if err != nil {
			return connecterr.Internal(err)
		}
		return writeAudit(ctx, q, a, "console.note.add", "restaurant_note", n.ID.String(), nil, map[string]any{"text": text}, "")
	})
}

// ResetOwnerPassword emails the restaurant's owner a password-reset code.
func (s *Service) ResetOwnerPassword(ctx context.Context, restaurantID string) error {
	ctx, a, err := operator(ctx)
	if err != nil {
		return err
	}
	rid, err := parseID("restaurant_id", restaurantID)
	if err != nil {
		return err
	}
	var email, code string
	if err := s.inRestaurant(ctx, rid, func(q *sqlc.Queries) error {
		e, err := q.ConsoleOwnerEmail(ctx, dbx.UUID(rid))
		if errors.Is(err, pgx.ErrNoRows) {
			return connecterr.NotFound("this restaurant has no owner with a login email")
		}
		if err != nil {
			return connecterr.Internal(err)
		}
		email = auth.NormaliseEmail(e)
		if code, err = s.codes.IssueCode(ctx, q, email, "RESET"); err != nil {
			return connecterr.Internal(err)
		}
		return writeAudit(ctx, q, a, "console.owner_password.reset", "restaurant", rid.String(), nil, map[string]any{"email": email}, "")
	}); err != nil {
		return err
	}
	body := fmt.Sprintf("Restro support started a password reset for your account.\n\nYour code is %s. Enter it on the reset password page to choose a new password.\n", code)
	if err := s.mail.Send(ctx, email, "Your Restro password reset code", body); err != nil {
		return connecterr.Internal(err)
	}
	return nil
}

func nullTime(t pgtype.Timestamptz) any {
	if !t.Valid {
		return nil
	}
	return t.Time
}

func restaurantOf(r sqlc.ConsoleListRestaurantsRow) sqlc.Restaurant {
	return sqlc.Restaurant{
		ID: r.ID, OrganisationID: r.OrganisationID, Name: r.Name, CreatedAt: r.CreatedAt,
		TrialEndsAt: r.TrialEndsAt, PaidUntil: r.PaidUntil, Paused: r.Paused, Founding: r.Founding,
		EmailVerified: r.EmailVerified, VerifyBy: r.VerifyBy, PriceNpr: r.PriceNpr, Mobile: r.Mobile,
		City: r.City, PrinterTested: r.PrinterTested, CashOnly: r.CashOnly, NoPan: r.NoPan,
		ChecklistDismissed: r.ChecklistDismissed,
	}
}

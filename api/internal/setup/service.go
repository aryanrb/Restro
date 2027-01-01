// Package setup is the SetupService: the owner's setup checklist, computed from the restaurant's data.
package setup

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/audit"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbx"
)

// Service owns the SetupService rules, DB access and errors.
type Service struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}

func New(pool *pgxpool.Pool, q *sqlc.Queries) *Service {
	return &Service{pool: pool, q: q}
}

// minMenuItems is how many active menu items tick the MENU step (spec 5.2).
const minMenuItems = 5

// checklist turns the raw counts into the seven steps, in proto order.
func checklist(d sqlc.GetChecklistDataRow) *restaurantv1.Checklist {
	done := []struct {
		step restaurantv1.ChecklistStep
		ok   bool
	}{
		{restaurantv1.ChecklistStep_CHECKLIST_STEP_BUSINESS, d.HasBusinessDetails && (d.HasPan || d.NoPan)},
		{restaurantv1.ChecklistStep_CHECKLIST_STEP_MENU, d.ActiveMenuItems >= minMenuItems},
		{restaurantv1.ChecklistStep_CHECKLIST_STEP_TABLES, d.HasTable},
		{restaurantv1.ChecklistStep_CHECKLIST_STEP_STAFF, d.HasPinStaff},
		{restaurantv1.ChecklistStep_CHECKLIST_STEP_PRINTER, d.PrinterTested},
		{restaurantv1.ChecklistStep_CHECKLIST_STEP_PAYMENT_QR, d.HasQr || d.CashOnly},
		{restaurantv1.ChecklistStep_CHECKLIST_STEP_FIRST_ORDER, d.HasIssuedInvoice},
	}
	c := &restaurantv1.Checklist{Dismissed: d.ChecklistDismissed}
	for _, s := range done {
		c.Steps = append(c.Steps, &restaurantv1.ChecklistItem{Step: s.step, Done: s.ok})
	}
	return c
}

// GetChecklist returns the checklist for the caller's restaurant (OWNER/MANAGER).
func (s *Service) GetChecklist(ctx context.Context) (*restaurantv1.Checklist, error) {
	if _, err := auth.RequireRole(ctx, "OWNER", "MANAGER"); err != nil {
		return nil, err
	}
	d, err := s.q.GetChecklistData(ctx)
	if err != nil {
		return nil, connecterr.Internal(err)
	}
	return checklist(d), nil
}

// MarkPrinterTested records that the owner printed a test page (PRINTER done).
func (s *Service) MarkPrinterTested(ctx context.Context) error {
	return s.mark(ctx, "setup.printer_tested", func(q *sqlc.Queries) error { return q.MarkPrinterTested(ctx) })
}

// MarkCashOnly records that the restaurant takes no QR payments (PAYMENT_QR done).
func (s *Service) MarkCashOnly(ctx context.Context) error {
	return s.mark(ctx, "setup.cash_only", func(q *sqlc.Queries) error { return q.MarkCashOnly(ctx) })
}

// MarkNoPan records that the restaurant has no PAN/VAT number (PAN part of BUSINESS done).
func (s *Service) MarkNoPan(ctx context.Context) error {
	return s.mark(ctx, "setup.no_pan", func(q *sqlc.Queries) error { return q.MarkNoPan(ctx) })
}

// Dismiss hides the checklist; allowed only once the first order is billed.
func (s *Service) Dismiss(ctx context.Context) error {
	return s.mark(ctx, "setup.dismissed", func(q *sqlc.Queries) error {
		d, err := q.GetChecklistData(ctx)
		if err != nil {
			return connecterr.Internal(err)
		}
		if !d.HasIssuedInvoice {
			return connecterr.Precondition("finish your first order before dismissing the checklist")
		}
		return q.DismissChecklist(ctx)
	})
}

// mark runs an OWNER-only flag change and its audit row in one transaction.
func (s *Service) mark(ctx context.Context, action string, change func(q *sqlc.Queries) error) error {
	actor, err := auth.RequireRole(ctx, "OWNER")
	if err != nil {
		return err
	}
	return dbx.WithTx(ctx, s.pool, s.q, func(q *sqlc.Queries) error {
		if err := change(q); err != nil {
			if _, ok := err.(*connecterr.Error); ok {
				return err
			}
			return connecterr.Internal(err)
		}
		if err := audit.Write(ctx, q, audit.Entry{
			ActorID: actor.User.ID, Action: action, Entity: "restaurant", EntityID: actor.RestaurantID.String(),
		}); err != nil {
			return connecterr.Internal(err)
		}
		return nil
	})
}

// Package subscription is the SubscriptionService: a restaurant's trial/grace/paused state and its payment reports; the pause interceptor blocks new orders and bills while PAUSED.
package subscription

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/audit"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// MaxImageBytes is the largest payment screenshot accepted (5 MB).
const MaxImageBytes = 5 * 1024 * 1024

// Service owns the SubscriptionService rules, DB access and errors.
type Service struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
}

func New(pool *pgxpool.Pool, q *sqlc.Queries) *Service {
	return &Service{pool: pool, q: q}
}

// Load is the subscription of the restaurant ctx is scoped to (reused by the
// console, which scopes ctx to the restaurant it is looking at).
func Load(ctx context.Context, q *sqlc.Queries) (*restaurantv1.Subscription, error) {
	rid, ok := tenant.RestaurantID(ctx)
	if !ok {
		return nil, connecterr.NotFound("no restaurant")
	}
	r, err := q.GetRestaurant(ctx, rid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connecterr.NotFound("restaurant not found")
	}
	if err != nil {
		return nil, connecterr.Internal(err)
	}
	state, graceEnds := StateAt(r, time.Now())
	sub := &restaurantv1.Subscription{
		State:         state,
		TrialEndsAt:   timestamppb.New(r.TrialEndsAt),
		PriceNpr:      r.PriceNpr,
		Founding:      r.Founding,
		EmailVerified: r.EmailVerified,
	}
	if r.PaidUntil.Valid {
		sub.PaidUntil = timestamppb.New(r.PaidUntil.Time)
	}
	if state == Grace && graceEnds != nil {
		sub.GraceEndsAt = timestamppb.New(*graceEnds)
	}
	if !r.EmailVerified && r.VerifyBy.Valid {
		sub.VerifyBy = timestamppb.New(r.VerifyBy.Time)
	}
	p, err := q.GetPendingPaymentReport(ctx, rid)
	switch {
	case err == nil:
		sub.PendingPayment = reportProto(sqlc.CreatePaymentReportRow(p))
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, connecterr.Internal(err)
	}
	return sub, nil
}

// Get is the caller's restaurant's subscription; any logged-in role may read it.
func (s *Service) Get(ctx context.Context) (*restaurantv1.Subscription, error) {
	if _, err := auth.RequireActor(ctx); err != nil {
		return nil, err
	}
	return Load(ctx, s.q)
}

// ReportPayment records an owner's or manager's claim to have paid Restro; an
// operator confirms or rejects it from the console. One PENDING report at a time.
func (s *Service) ReportPayment(ctx context.Context, req *restaurantv1.ReportPaymentRequest) (*restaurantv1.PaymentReport, error) {
	actor, err := auth.RequireManager(ctx)
	if err != nil {
		return nil, err
	}
	var method string
	switch req.GetMethod() {
	case restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_QR:
		method = "QR"
	case restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_BANK:
		method = "BANK"
	}
	reference := strings.TrimSpace(req.GetReference())
	switch {
	case req.GetAmountNpr() <= 0:
		return nil, connecterr.Invalid("amount_npr", "amount must be more than 0")
	case method == "":
		return nil, connecterr.Invalid("method", "choose QR or bank transfer")
	case reference == "":
		return nil, connecterr.Invalid("reference", "reference is required")
	case len(req.GetImage()) > MaxImageBytes:
		return nil, connecterr.Invalid("image", "image must be at most 5 MB")
	}
	rid, ok := tenant.RestaurantID(ctx)
	if !ok {
		return nil, connecterr.NotFound("no restaurant")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, connecterr.Internal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := s.q.WithTx(tx)
	if _, err := q.LockRestaurant(ctx, rid); err != nil {
		return nil, connecterr.Internal(err)
	}
	if _, err := q.GetPendingPaymentReport(ctx, rid); err == nil {
		return nil, connecterr.Invalid("id", "a payment report is already waiting for confirmation")
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, connecterr.Internal(err)
	}
	row, err := q.CreatePaymentReport(ctx, sqlc.CreatePaymentReportParams{
		RestaurantID: rid, AmountNpr: req.GetAmountNpr(), Method: method, Reference: reference, Image: req.GetImage(),
	})
	if err != nil {
		return nil, connecterr.Internal(err)
	}
	if err := audit.Write(ctx, q, audit.Entry{
		ActorID: actor.User.ID, Action: "subscription.payment.report", Entity: "payment_report", EntityID: row.ID.String(),
		After: audit.JSON(map[string]any{"amount_npr": row.AmountNpr, "method": row.Method, "reference": row.Reference}),
	}); err != nil {
		return nil, connecterr.Internal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, connecterr.Internal(err)
	}
	return reportProto(row), nil
}

func reportProto(r sqlc.CreatePaymentReportRow) *restaurantv1.PaymentReport {
	out := &restaurantv1.PaymentReport{
		Id: r.ID.String(), RestaurantId: r.RestaurantID.String(), AmountNpr: r.AmountNpr,
		Reference: r.Reference, ReportedAt: timestamppb.New(r.ReportedAt), Reason: r.Reason,
	}
	switch r.Method {
	case "QR":
		out.Method = restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_QR
	case "BANK":
		out.Method = restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_BANK
	}
	switch r.Status {
	case "PENDING":
		out.Status = restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_PENDING
	case "CONFIRMED":
		out.Status = restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_CONFIRMED
	case "REJECTED":
		out.Status = restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_REJECTED
	}
	return out
}

// IsPaused reports whether restaurant r is PAUSED now.
func IsPaused(r sqlc.Restaurant) bool {
	st, _ := StateAt(r, time.Now())
	return st == Paused
}

// PausedError is the error order and billing RPCs return on a PAUSED restaurant.
func PausedError() *connecterr.Error {
	return connecterr.New(connect.CodeFailedPrecondition, restaurantv1.ErrorReason_ERROR_REASON_SUBSCRIPTION_PAUSED,
		"this restaurant's subscription is paused")
}

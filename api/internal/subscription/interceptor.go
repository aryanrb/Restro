package subscription

import (
	"context"

	"connectrpc.com/connect"

	"github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"
	"github.com/oneaccord/restro/api/internal/auth"
)

// blocked are the procedures a PAUSED restaurant may not call: every order
// mutation, the bill-issuing and payment-taking billing RPCs, and accepting a
// guest order. Reads, kitchen status changes, reports, settings and the
// subscription RPCs keep working. (The public SubmitGuestOrder has no actor; the
// guest service checks the table's restaurant itself.)
var blocked = map[string]bool{
	restaurantv1connect.OrderServiceCreateOrderProcedure:          true,
	restaurantv1connect.OrderServiceAddItemsProcedure:             true,
	restaurantv1connect.OrderServiceSendItemsProcedure:            true,
	restaurantv1connect.OrderServiceVoidItemProcedure:             true,
	restaurantv1connect.OrderServiceMarkServedProcedure:           true,
	restaurantv1connect.OrderServiceTransferTableProcedure:        true,
	restaurantv1connect.OrderServiceMergeTablesProcedure:          true,
	restaurantv1connect.OrderServiceSetGuestCountProcedure:        true,
	restaurantv1connect.BillingServiceIssueBillProcedure:          true,
	restaurantv1connect.BillingServiceIssueFullBillProcedure:      true,
	restaurantv1connect.BillingServiceSplitByItemProcedure:        true,
	restaurantv1connect.BillingServiceRecordPaymentProcedure:      true,
	restaurantv1connect.BillingServiceCounterSaleProcedure:        true,
	restaurantv1connect.GuestDeskServiceAcceptGuestOrderProcedure: true,
	// Seating a booking opens a new order.
	restaurantv1connect.ReservationServiceSeatReservationProcedure: true,
}

// PauseInterceptor rejects the blocked procedures with SUBSCRIPTION_PAUSED when
// the request's restaurant is PAUSED. It reads the restaurant row the session
// interceptor already loaded (Actor.Restaurant), so it must run after it; place
// it after connecterr.Interceptor() (inner to it) so its *connecterr.Error is
// rendered with the SUBSCRIPTION_PAUSED detail.
func PauseInterceptor() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if blocked[req.Spec().Procedure] {
				if r := auth.ActorFrom(ctx).Restaurant; r != nil && IsPaused(*r) {
					return nil, PausedError()
				}
			}
			return next(ctx, req)
		}
	}
}

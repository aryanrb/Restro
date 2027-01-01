package subscription

import (
	"context"

	"connectrpc.com/connect"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"
)

// Handler implements restaurantv1connect.SubscriptionServiceHandler.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

var _ restaurantv1connect.SubscriptionServiceHandler = (*Handler)(nil)

func (h *Handler) GetSubscription(ctx context.Context, _ *connect.Request[restaurantv1.GetSubscriptionRequest]) (*connect.Response[restaurantv1.GetSubscriptionResponse], error) {
	sub, err := h.svc.Get(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.GetSubscriptionResponse{Subscription: sub}), nil
}

func (h *Handler) ReportPayment(ctx context.Context, req *connect.Request[restaurantv1.ReportPaymentRequest]) (*connect.Response[restaurantv1.ReportPaymentResponse], error) {
	rep, err := h.svc.ReportPayment(ctx, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.ReportPaymentResponse{Report: rep}), nil
}

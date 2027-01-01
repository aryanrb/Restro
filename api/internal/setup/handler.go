package setup

import (
	"context"

	"connectrpc.com/connect"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"
)

// Handler implements restaurantv1connect.SetupServiceHandler.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

var _ restaurantv1connect.SetupServiceHandler = (*Handler)(nil)

func (h *Handler) GetChecklist(ctx context.Context, _ *connect.Request[restaurantv1.GetChecklistRequest]) (*connect.Response[restaurantv1.GetChecklistResponse], error) {
	c, err := h.svc.GetChecklist(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.GetChecklistResponse{Checklist: c}), nil
}

func (h *Handler) Dismiss(ctx context.Context, _ *connect.Request[restaurantv1.DismissRequest]) (*connect.Response[restaurantv1.DismissResponse], error) {
	if err := h.svc.Dismiss(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.DismissResponse{}), nil
}

func (h *Handler) MarkPrinterTested(ctx context.Context, _ *connect.Request[restaurantv1.MarkPrinterTestedRequest]) (*connect.Response[restaurantv1.MarkPrinterTestedResponse], error) {
	if err := h.svc.MarkPrinterTested(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.MarkPrinterTestedResponse{}), nil
}

func (h *Handler) MarkCashOnly(ctx context.Context, _ *connect.Request[restaurantv1.MarkCashOnlyRequest]) (*connect.Response[restaurantv1.MarkCashOnlyResponse], error) {
	if err := h.svc.MarkCashOnly(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.MarkCashOnlyResponse{}), nil
}

func (h *Handler) MarkNoPan(ctx context.Context, _ *connect.Request[restaurantv1.MarkNoPanRequest]) (*connect.Response[restaurantv1.MarkNoPanResponse], error) {
	if err := h.svc.MarkNoPan(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.MarkNoPanResponse{}), nil
}

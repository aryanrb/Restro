package console

import (
	"context"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
)

// Handler implements restaurantv1connect.ConsoleServiceHandler.
type Handler struct {
	restaurantv1connect.UnimplementedConsoleServiceHandler
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

var _ restaurantv1connect.ConsoleServiceHandler = (*Handler)(nil)

func (h *Handler) ListRestaurants(ctx context.Context, req *connect.Request[restaurantv1.ListRestaurantsRequest]) (*connect.Response[restaurantv1.ListRestaurantsResponse], error) {
	list, err := h.svc.ListRestaurants(ctx, req.Msg.Filter)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.ListRestaurantsResponse{Restaurants: list}), nil
}

func (h *Handler) ListPaymentReports(ctx context.Context, _ *connect.Request[restaurantv1.ListPaymentReportsRequest]) (*connect.Response[restaurantv1.ListPaymentReportsResponse], error) {
	list, err := h.svc.ListPaymentReports(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.ListPaymentReportsResponse{Reports: list}), nil
}

func (h *Handler) ConfirmPayment(ctx context.Context, req *connect.Request[restaurantv1.ConfirmPaymentRequest]) (*connect.Response[restaurantv1.ConfirmPaymentResponse], error) {
	if err := h.svc.ConfirmPayment(ctx, req.Msg.Id); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.ConfirmPaymentResponse{}), nil
}

func (h *Handler) RejectPayment(ctx context.Context, req *connect.Request[restaurantv1.RejectPaymentRequest]) (*connect.Response[restaurantv1.RejectPaymentResponse], error) {
	if err := h.svc.RejectPayment(ctx, req.Msg.Id, req.Msg.Reason); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.RejectPaymentResponse{}), nil
}

func (h *Handler) ExtendTrial(ctx context.Context, req *connect.Request[restaurantv1.ExtendTrialRequest]) (*connect.Response[restaurantv1.ExtendTrialResponse], error) {
	if err := h.svc.ExtendTrial(ctx, req.Msg.RestaurantId, req.Msg.Days); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.ExtendTrialResponse{}), nil
}

func (h *Handler) SetPaused(ctx context.Context, req *connect.Request[restaurantv1.SetPausedRequest]) (*connect.Response[restaurantv1.SetPausedResponse], error) {
	if err := h.svc.SetPaused(ctx, req.Msg.RestaurantId, req.Msg.Paused); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.SetPausedResponse{}), nil
}

func (h *Handler) SetFounding(ctx context.Context, req *connect.Request[restaurantv1.SetFoundingRequest]) (*connect.Response[restaurantv1.SetFoundingResponse], error) {
	if err := h.svc.SetFounding(ctx, req.Msg.RestaurantId, req.Msg.Founding); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.SetFoundingResponse{}), nil
}

func (h *Handler) SetBillingMode(ctx context.Context, req *connect.Request[restaurantv1.SetBillingModeRequest]) (*connect.Response[restaurantv1.SetBillingModeResponse], error) {
	if err := h.svc.SetBillingMode(ctx, req.Msg.RestaurantId, req.Msg.Mode); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.SetBillingModeResponse{}), nil
}

func (h *Handler) AddNote(ctx context.Context, req *connect.Request[restaurantv1.AddNoteRequest]) (*connect.Response[restaurantv1.AddNoteResponse], error) {
	if err := h.svc.AddNote(ctx, req.Msg.RestaurantId, req.Msg.Text); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.AddNoteResponse{}), nil
}

func (h *Handler) ResetOwnerPassword(ctx context.Context, req *connect.Request[restaurantv1.ResetOwnerPasswordRequest]) (*connect.Response[restaurantv1.ResetOwnerPasswordResponse], error) {
	if err := h.svc.ResetOwnerPassword(ctx, req.Msg.RestaurantId); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.ResetOwnerPasswordResponse{}), nil
}

// --- proto mapping (used by the service's list methods) ---

func protoNote(n sqlc.RestaurantNote) *restaurantv1.RestaurantNote {
	return &restaurantv1.RestaurantNote{At: timestamppb.New(n.At), By: n.ByName, Text: n.Text}
}

func protoSummary(r sqlc.ConsoleListRestaurantsRow, sub *restaurantv1.Subscription, notes []*restaurantv1.RestaurantNote) *restaurantv1.RestaurantSummary {
	mode := restaurantv1.BillingMode_BILLING_MODE_ESTIMATE
	if r.BillingMode == "TAX_INVOICE" {
		mode = restaurantv1.BillingMode_BILLING_MODE_TAX_INVOICE
	}
	return &restaurantv1.RestaurantSummary{
		Id: r.ID.String(), Name: r.Name, OwnerEmail: r.OwnerEmail, Mobile: r.Mobile, City: r.City,
		CreatedAt: timestamppb.New(r.CreatedAt), Subscription: sub, ChecklistDone: r.ChecklistDone,
		DuplicatePan: r.DuplicatePan, BillingMode: mode, Notes: notes,
	}
}

func protoReport(r sqlc.ConsoleListPaymentReportsRow) *restaurantv1.PaymentReport {
	method := restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_UNSPECIFIED
	switch r.Method {
	case "QR":
		method = restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_QR
	case "BANK":
		method = restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_BANK
	}
	status := restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_UNSPECIFIED
	switch r.Status {
	case "PENDING":
		status = restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_PENDING
	case "CONFIRMED":
		status = restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_CONFIRMED
	case "REJECTED":
		status = restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_REJECTED
	}
	return &restaurantv1.PaymentReport{
		Id: r.ID.String(), RestaurantId: r.RestaurantID.String(), AmountNpr: r.AmountNpr, Method: method,
		Reference: r.Reference, ReportedAt: timestamppb.New(r.ReportedAt), Status: status, Reason: r.Reason,
	}
}

package feedback

import (
	"context"

	"connectrpc.com/connect"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
)

// Handler implements FeedbackServiceHandler. OpenRatingLink and SubmitRating are
// public (no session needed); the reads require OWNER/MANAGER (in the service).
type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) OpenRatingLink(ctx context.Context, req *connect.Request[restaurantv1.OpenRatingLinkRequest]) (*connect.Response[restaurantv1.RatingLink], error) {
	link, err := h.svc.OpenRatingLink(ctx, req.Msg.GetToken())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(link), nil
}

func (h *Handler) SubmitRating(ctx context.Context, req *connect.Request[restaurantv1.SubmitRatingRequest]) (*connect.Response[restaurantv1.SubmitRatingResponse], error) {
	if err := h.svc.SubmitRating(ctx, req.Msg); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.SubmitRatingResponse{}), nil
}

func (h *Handler) GetRatingsSummary(ctx context.Context, req *connect.Request[restaurantv1.RatingsRangeRequest]) (*connect.Response[restaurantv1.RatingsSummary], error) {
	sum, err := h.svc.GetRatingsSummary(ctx, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(sum), nil
}

func (h *Handler) ListRatings(ctx context.Context, req *connect.Request[restaurantv1.RatingsRangeRequest]) (*connect.Response[restaurantv1.ListRatingsResponse], error) {
	list, err := h.svc.ListRatings(ctx, req.Msg)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.ListRatingsResponse{Ratings: list}), nil
}

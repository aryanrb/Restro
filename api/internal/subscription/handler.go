package subscription

import "github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"

// Handler implements restaurantv1connect.SubscriptionServiceHandler. RPCs not yet
// implemented fall through to the embedded Unimplemented handler
// (connect.CodeUnimplemented).
type Handler struct {
	restaurantv1connect.UnimplementedSubscriptionServiceHandler
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

var _ restaurantv1connect.SubscriptionServiceHandler = (*Handler)(nil)

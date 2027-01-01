package console

import "github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"

// Handler implements restaurantv1connect.ConsoleServiceHandler. RPCs not yet
// implemented fall through to the embedded Unimplemented handler
// (connect.CodeUnimplemented).
type Handler struct {
	restaurantv1connect.UnimplementedConsoleServiceHandler
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

var _ restaurantv1connect.ConsoleServiceHandler = (*Handler)(nil)

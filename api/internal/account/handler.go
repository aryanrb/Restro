package account

import (
	"context"

	"connectrpc.com/connect"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"
	"github.com/oneaccord/restro/api/internal/auth"
)

// Handler implements restaurantv1connect.AccountServiceHandler: proto <-> service,
// and the rm_session / rm_device cookies on logins.
type Handler struct {
	svc       *Service
	secure    bool // Secure flag on cookies (prod)
	crossSite bool // SameSite=None; Secure
	limit     *limiter
}

func NewHandler(svc *Service, secure, crossSite bool) *Handler {
	return &Handler{svc: svc, secure: secure, crossSite: crossSite, limit: newLimiter()}
}

var _ restaurantv1connect.AccountServiceHandler = (*Handler)(nil)

func respond[T any](h *Handler, l *Login, msg *T) *connect.Response[T] {
	resp := connect.NewResponse(msg)
	auth.SetSessionCookie(resp.Header(), l.SessionToken, h.secure, h.crossSite)
	if l.DeviceToken != "" {
		auth.SetDeviceCookie(resp.Header(), l.DeviceToken, h.secure, h.crossSite)
	}
	return resp
}

func (h *Handler) Signup(ctx context.Context, req *connect.Request[restaurantv1.SignupRequest]) (*connect.Response[restaurantv1.SignupResponse], error) {
	if err := h.limit.check(req.Header(), req.Peer().Addr, "signup", signupsPerClient); err != nil {
		return nil, err
	}
	l, err := h.svc.Signup(ctx, req.Msg)
	if err != nil {
		return nil, err
	}
	return respond(h, l, &restaurantv1.SignupResponse{Session: l.Session}), nil
}

func (h *Handler) GoogleSignup(ctx context.Context, req *connect.Request[restaurantv1.GoogleSignupRequest]) (*connect.Response[restaurantv1.GoogleSignupResponse], error) {
	if err := h.limit.check(req.Header(), req.Peer().Addr, "signup", signupsPerClient); err != nil {
		return nil, err
	}
	l, err := h.svc.GoogleSignup(ctx, req.Msg)
	if err != nil {
		return nil, err
	}
	return respond(h, l, &restaurantv1.GoogleSignupResponse{Session: l.Session}), nil
}

func (h *Handler) GoogleLogin(ctx context.Context, req *connect.Request[restaurantv1.GoogleLoginRequest]) (*connect.Response[restaurantv1.GoogleLoginResponse], error) {
	l, err := h.svc.GoogleLogin(ctx, req.Msg)
	if err != nil {
		return nil, err
	}
	return respond(h, l, &restaurantv1.GoogleLoginResponse{Session: l.Session}), nil
}

func (h *Handler) VerifyEmail(ctx context.Context, req *connect.Request[restaurantv1.VerifyEmailRequest]) (*connect.Response[restaurantv1.VerifyEmailResponse], error) {
	if err := h.svc.VerifyEmail(ctx, req.Msg.GetCode()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.VerifyEmailResponse{}), nil
}

func (h *Handler) ResendCode(ctx context.Context, _ *connect.Request[restaurantv1.ResendCodeRequest]) (*connect.Response[restaurantv1.ResendCodeResponse], error) {
	if err := h.svc.ResendCode(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.ResendCodeResponse{}), nil
}

func (h *Handler) RequestPasswordReset(ctx context.Context, req *connect.Request[restaurantv1.RequestPasswordResetRequest]) (*connect.Response[restaurantv1.RequestPasswordResetResponse], error) {
	if err := h.limit.check(req.Header(), req.Peer().Addr, "reset", resetsPerClient); err != nil {
		return nil, err
	}
	if err := h.svc.RequestPasswordReset(ctx, req.Msg.GetEmail()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.RequestPasswordResetResponse{}), nil
}

func (h *Handler) ResetPassword(ctx context.Context, req *connect.Request[restaurantv1.ResetPasswordRequest]) (*connect.Response[restaurantv1.ResetPasswordResponse], error) {
	if err := h.svc.ResetPassword(ctx, req.Msg.GetEmail(), req.Msg.GetCode(), req.Msg.GetNewPassword()); err != nil {
		return nil, err
	}
	return connect.NewResponse(&restaurantv1.ResetPasswordResponse{}), nil
}

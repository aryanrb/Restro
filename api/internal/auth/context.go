package auth

import (
	"context"

	"github.com/google/uuid"

	"github.com/oneaccord/restro/api/internal/db/sqlc"
)

// Actor is who (and what device) is behind a request. The session-loading
// interceptor puts one in context for every request; User is nil when logged out,
// Device is nil when the request is from an un-enrolled device.
//
// RestaurantID is the restaurant the request acts for: the session's restaurant
// when logged in, else the enrolled device's; uuid.Nil for operators and for
// logged-out, un-enrolled browsers. Restaurant is that restaurant's row (nil when
// RestaurantID is Nil). User.Role is the user's membership role there.
type Actor struct {
	User         *sqlc.User
	Token        string // session token, for logout
	Device       *sqlc.Device
	RestaurantID uuid.UUID
	Restaurant   *sqlc.Restaurant
}

// restaurant is the restaurant the actor acts for, falling back to the user's
// home restaurant for actors built directly from a user row (tests, seeding).
func (a *Actor) restaurant() uuid.UUID {
	if a.RestaurantID != uuid.Nil {
		return a.RestaurantID
	}
	if a.User != nil && a.User.RestaurantID.Valid {
		return a.User.RestaurantID.Bytes
	}
	return uuid.Nil
}

// LoggedIn reports whether a user session is present.
func (a *Actor) LoggedIn() bool { return a != nil && a.User != nil }

type ctxKey int

const actorKey ctxKey = iota

// WithActor puts a into ctx (the interceptor does this for every request; tests
// use it to act as a device or user).
func WithActor(ctx context.Context, a *Actor) context.Context {
	return context.WithValue(ctx, actorKey, a)
}

// DeviceLabel is the label of the enrolled device behind the request, "" when
// the request is from an un-enrolled device (or outside a request).
func DeviceLabel(ctx context.Context) string {
	if a, ok := ctx.Value(actorKey).(*Actor); ok && a != nil && a.Device != nil {
		return a.Device.Label
	}
	return ""
}

// ActorFrom returns the request's actor. It always returns a non-nil Actor (an
// empty one when nothing was resolved), so callers can check LoggedIn().
func ActorFrom(ctx context.Context) *Actor {
	if a, ok := ctx.Value(actorKey).(*Actor); ok && a != nil {
		return a
	}
	return &Actor{}
}

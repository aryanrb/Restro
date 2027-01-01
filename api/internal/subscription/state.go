package subscription

import (
	"time"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
)

// State is a restaurant's subscription state.
type State = restaurantv1.SubscriptionState

const (
	Trial  = restaurantv1.SubscriptionState_SUBSCRIPTION_STATE_TRIAL
	Active = restaurantv1.SubscriptionState_SUBSCRIPTION_STATE_ACTIVE
	Grace  = restaurantv1.SubscriptionState_SUBSCRIPTION_STATE_GRACE
	Paused = restaurantv1.SubscriptionState_SUBSCRIPTION_STATE_PAUSED
)

// GraceDays is how long a restaurant keeps working after its trial or paid year ends.
const GraceDays = 7

// StateAt is r's state at now, and when its grace period ends (nil while the
// trial or paid year is still running). Same rules as the web's
// web/src/lib/subscription/state.ts.
func StateAt(r sqlc.Restaurant, now time.Time) (State, *time.Time) {
	if r.Paused {
		return Paused, nil
	}
	if !r.EmailVerified && r.VerifyBy.Valid && now.After(r.VerifyBy.Time) {
		return Paused, nil
	}
	end := r.TrialEndsAt
	if r.PaidUntil.Valid {
		end = r.PaidUntil.Time
	}
	if now.Before(end) {
		if r.PaidUntil.Valid {
			return Active, nil
		}
		return Trial, nil
	}
	graceEnds := end.AddDate(0, 0, GraceDays)
	if now.Before(graceEnds) {
		return Grace, &graceEnds
	}
	return Paused, &graceEnds
}

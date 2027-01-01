package subscription_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/subscription"
)

// Same cases as the web's web/src/lib/subscription/state.test.ts.
func TestStateAt(t *testing.T) {
	const day = 24 * time.Hour
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(d int) time.Time { return t0.Add(time.Duration(d) * day) }
	ts := func(d int) pgtype.Timestamptz { return pgtype.Timestamptz{Time: at(d), Valid: true} }
	base := func() sqlc.Restaurant { return sqlc.Restaurant{TrialEndsAt: at(30), EmailVerified: true} }

	cases := []struct {
		name  string
		r     func() sqlc.Restaurant
		now   time.Time
		state subscription.State
		grace *time.Time
	}{
		{"trial day 10 → TRIAL", base, at(10), subscription.Trial, nil},
		{"trial day 1 → TRIAL", base, at(1), subscription.Trial, nil},
		{"trial ended 2d ago → GRACE", base, at(32), subscription.Grace, ptr(at(37))},
		{"trial ended 8d ago → PAUSED", base, at(38), subscription.Paused, ptr(at(37))},
		{"exactly at trial end → GRACE", base, at(30), subscription.Grace, ptr(at(37))},
		{"exactly at grace end → PAUSED", base, at(37), subscription.Paused, ptr(at(37))},
		{"paidUntil future → ACTIVE", func() sqlc.Restaurant { r := base(); r.PaidUntil = ts(395); return r }, at(38), subscription.Active, nil},
		{"paidUntil ended 3d ago → GRACE from paidUntil", func() sqlc.Restaurant { r := base(); r.PaidUntil = ts(395); return r }, at(398), subscription.Grace, ptr(at(402))},
		{"manual pause wins over paid", func() sqlc.Restaurant { r := base(); r.Paused = true; r.PaidUntil = ts(395); return r }, at(1), subscription.Paused, nil},
		{"unverified past verifyBy → PAUSED", func() sqlc.Restaurant { r := base(); r.EmailVerified = false; r.VerifyBy = ts(3); return r }, at(4), subscription.Paused, nil},
		{"unverified before verifyBy → TRIAL", func() sqlc.Restaurant { r := base(); r.EmailVerified = false; r.VerifyBy = ts(3); return r }, at(2), subscription.Trial, nil},
		{"unverified without verifyBy → TRIAL", func() sqlc.Restaurant { r := base(); r.EmailVerified = false; return r }, at(10), subscription.Trial, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st, grace := subscription.StateAt(c.r(), c.now)
			if st != c.state {
				t.Errorf("state = %v, want %v", st, c.state)
			}
			switch {
			case c.grace == nil && grace != nil:
				t.Errorf("graceEndsAt = %v, want nil", *grace)
			case c.grace != nil && (grace == nil || !grace.Equal(*c.grace)):
				t.Errorf("graceEndsAt = %v, want %v", grace, *c.grace)
			}
		})
	}
}

func ptr(t time.Time) *time.Time { return &t }

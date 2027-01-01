package alerts

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbx"
	"github.com/oneaccord/restro/api/internal/tenancy"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// summaryGrace: the day summary goes out at closing time + 30 min (or when the
// last open shift closes after closing, whichever is later — see queueSummary).
const summaryGrace = 30 * time.Minute

// RunSummaryTimer is the in-process daily job (one deployment = one process): every
// interval it sends the summary push for the previous and the current business
// day once closing + 30 min has passed and no shift is open. On a restart it so
// catches up a missed summary for the previous day. Blocks until ctx is done.
func (s *Service) RunSummaryTimer(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		s.SendDueSummariesAll(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// SendDueSummariesAll runs one timer tick for every restaurant, each in its own scope.
func (s *Service) SendDueSummariesAll(ctx context.Context, now time.Time) {
	ids, err := tenancy.ListRestaurantIDs(tenant.Unscoped(ctx), s.q)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("alerts: list restaurants", zap.Error(err))
		}
		return
	}
	for _, id := range ids {
		if err := s.SendDueSummaries(tenant.WithRestaurant(ctx, id), now); err != nil && ctx.Err() == nil {
			s.log.Error("alerts: day summary", zap.String("restaurant", id.String()), zap.Error(err))
		}
	}
}

// SendDueSummaries does one timer tick at now for ctx's restaurant.
func (s *Service) SendDueSummaries(ctx context.Context, now time.Time) error {
	ctx, _ = WithEvents(ctx)
	defer SendQueuedPushes(ctx) // after the transaction committed
	return dbx.WithTx(ctx, s.pool, s.q, func(q *sqlc.Queries) error {
		cfg, err := loadConfig(ctx, q)
		if err != nil {
			return err
		}
		open, err := q.AlertCountOpenShifts(ctx)
		if err != nil || open > 0 {
			return err
		}
		today := businessDate(now, cfg.OpeningHours)
		for _, day := range []string{addDays(today, -1), today} {
			closeAt := businessDayClose(day, cfg.OpeningHours)
			if closeAt == nil || now.Before(closeAt.Add(summaryGrace)) {
				continue
			}
			if err := insertSummaryPush(ctx, q, cfg, day, now); err != nil {
				return err
			}
		}
		return nil
	})
}

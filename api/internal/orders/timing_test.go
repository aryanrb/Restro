package orders

import (
	"testing"

	"github.com/google/uuid"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbtest"
)

// Table timing: READY, SERVED and the order's close are stamped once, when they happen.
func TestTimestampsOnStatusChange(t *testing.T) {
	f := newFixture(t)
	ctx := f.as(auth.RoleWaiter)
	ocid := f.newOrder(ctx, restaurantv1.OrderType_ORDER_TYPE_DINE_IN)
	ids := f.addSent(ctx, ocid, 2)

	o := f.get(ctx, ocid)
	for _, it := range o.Items {
		if it.ReadyAtUnix != 0 || it.ServedAtUnix != 0 {
			t.Fatalf("fresh line stamped: %+v", it)
		}
	}
	// The kitchen marks both READY (the kitchen service's query).
	uids := []uuid.UUID{uuid.MustParse(ids[0]), uuid.MustParse(ids[1])}
	if err := f.q.KdsSetItemsStatus(dbtest.Ctx(), sqlc.KdsSetItemsStatusParams{Status: "READY", Ids: uids, FromStatus: []string{"SENT", "PREPARING"}}); err != nil {
		t.Fatalf("ready: %v", err)
	}
	o = f.get(ctx, ocid)
	for _, it := range o.Items {
		if it.ReadyAtUnix == 0 || it.ServedAtUnix != 0 {
			t.Fatalf("after READY: ready=%d served=%d", it.ReadyAtUnix, it.ServedAtUnix)
		}
	}
	readyAt := o.Items[0].ReadyAtUnix

	f.bill("ISSUED", ids...)
	res, err := f.svc.MarkServed(ctx, &restaurantv1.MarkServedRequest{CommandId: uuid.NewString(), OrderClientId: ocid, ItemIds: ids[:1]})
	if err != nil {
		t.Fatalf("serve 1: %v", err)
	}
	if res.Order.ClosedAtUnix != 0 {
		t.Fatal("closed_at set while a line is still on the pass")
	}
	res, err = f.svc.MarkServed(ctx, &restaurantv1.MarkServedRequest{CommandId: uuid.NewString(), OrderClientId: ocid, ItemIds: ids[1:]})
	if err != nil {
		t.Fatalf("serve 2: %v", err)
	}
	if res.Order.Status != restaurantv1.OrderStatus_ORDER_STATUS_CLOSED || res.Order.ClosedAtUnix == 0 {
		t.Fatalf("status=%v closed_at=%d", res.Order.Status, res.Order.ClosedAtUnix)
	}
	for _, it := range res.Order.Items {
		if it.ServedAtUnix == 0 || it.ReadyAtUnix == 0 || it.ServedAtUnix < it.ReadyAtUnix {
			t.Fatalf("after SERVED: ready=%d served=%d", it.ReadyAtUnix, it.ServedAtUnix)
		}
	}
	if res.Order.Items[0].ReadyAtUnix != readyAt {
		t.Fatal("ready_at moved when the line was served")
	}
}

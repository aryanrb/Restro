package subscription_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"go.uber.org/zap"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"
	"github.com/oneaccord/restro/api/internal/config"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/realtime"
	"github.com/oneaccord/restro/api/internal/server"
	"github.com/oneaccord/restro/api/internal/subscription"
	"github.com/oneaccord/restro/api/internal/tenant"
)

const (
	reasonInvalid    = restaurantv1.ErrorReason_ERROR_REASON_INVALID
	reasonNotAllowed = restaurantv1.ErrorReason_ERROR_REASON_NOT_ALLOWED
	reasonPaused     = restaurantv1.ErrorReason_ERROR_REASON_SUBSCRIPTION_PAUSED
)

func validReport() *restaurantv1.ReportPaymentRequest {
	return &restaurantv1.ReportPaymentRequest{
		AmountNpr: 12000, Method: restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_QR, Reference: " TXN-1 ",
	}
}

func TestGetSubscriptionIncludesPendingPayment(t *testing.T) {
	pool := openPool(t)
	s := newShop(t, pool)
	svc := subscription.New(pool, sqlc.New(pool))

	// Any logged-in role may read it.
	sub, err := svc.Get(s.waiterCtx)
	if err != nil {
		t.Fatal(err)
	}
	if sub.GetState() != restaurantv1.SubscriptionState_SUBSCRIPTION_STATE_TRIAL || sub.GetPendingPayment() != nil || !sub.GetEmailVerified() {
		t.Fatalf("fresh subscription = %v", sub)
	}
	if d := time.Until(sub.GetTrialEndsAt().AsTime()); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("trial ends in %v", d)
	}

	rep, err := svc.ReportPayment(s.ownerCtx, validReport())
	if err != nil {
		t.Fatal(err)
	}
	sub, err = svc.Get(s.waiterCtx)
	if err != nil {
		t.Fatal(err)
	}
	p := sub.GetPendingPayment()
	if p.GetId() != rep.GetId() || p.GetAmountNpr() != 12000 || p.GetReference() != "TXN-1" ||
		p.GetStatus() != restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_PENDING ||
		p.GetMethod() != restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_QR ||
		p.GetRestaurantId() != s.id.String() {
		t.Fatalf("pending payment = %v", p)
	}

	// Load (used by the console) reads the same thing for the scoped restaurant.
	got, err := subscription.Load(tenant.WithRestaurant(context.Background(), s.id), sqlc.New(pool))
	if err != nil || got.GetPendingPayment().GetId() != rep.GetId() {
		t.Fatalf("Load = %v, %v", got, err)
	}
}

func TestReportPaymentValidation(t *testing.T) {
	pool := openPool(t)
	s := newShop(t, pool)
	svc := subscription.New(pool, sqlc.New(pool))

	cases := []struct {
		name  string
		edit  func(r *restaurantv1.ReportPaymentRequest)
		field string
	}{
		{"amount 0", func(r *restaurantv1.ReportPaymentRequest) { r.AmountNpr = 0 }, "amount_npr"},
		{"method unspecified", func(r *restaurantv1.ReportPaymentRequest) {
			r.Method = restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_UNSPECIFIED
		}, "method"},
		{"blank reference", func(r *restaurantv1.ReportPaymentRequest) { r.Reference = "  " }, "reference"},
		{"image over 5 MB", func(r *restaurantv1.ReportPaymentRequest) { r.Image = bytes.Repeat([]byte{1}, 5*1024*1024+1) }, "image"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := validReport()
			c.edit(r)
			_, err := svc.ReportPayment(s.ownerCtx, r)
			wantReason(t, err, reasonInvalid, c.field)
		})
	}

	_, err := svc.ReportPayment(s.waiterCtx, validReport())
	wantReason(t, err, reasonNotAllowed, "")

	r := validReport()
	r.Method = restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_BANK
	r.Image = []byte("png")
	rep, err := svc.ReportPayment(s.ownerCtx, r)
	if err != nil {
		t.Fatal(err)
	}
	if rep.GetStatus() != restaurantv1.PaymentReportStatus_PAYMENT_REPORT_STATUS_PENDING ||
		rep.GetMethod() != restaurantv1.SubscriptionPaymentMethod_SUBSCRIPTION_PAYMENT_METHOD_BANK {
		t.Fatalf("report = %v", rep)
	}
	// One PENDING report at a time.
	_, err = svc.ReportPayment(s.ownerCtx, validReport())
	wantReason(t, err, reasonInvalid, "id")

	var audits int
	if err := pool.QueryRow(tenant.WithRestaurant(context.Background(), s.id),
		`SELECT count(*) FROM audit_log WHERE action = 'subscription.payment.report'`).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("audit rows = %d, %v", audits, err)
	}
}

// bearer authenticates every call of a client with token.
func bearer(token string) connect.ClientOption {
	return connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set("Authorization", "Bearer "+token)
			return next(ctx, req)
		}
	}))
}

func TestPausedBlocksOnlyOrdersAndBills(t *testing.T) {
	pool := openPool(t)
	s, other := newShop(t, pool), newShop(t, pool)
	srv := httptest.NewServer(server.New(server.Deps{Cfg: &config.Config{Env: "dev"}, Log: zap.NewNop(), Pool: pool, Hub: realtime.NewHub()}))
	t.Cleanup(srv.Close)
	base := srv.URL + "/api"
	ctx := context.Background()
	orders := func(tok string) restaurantv1connect.OrderServiceClient {
		return restaurantv1connect.NewOrderServiceClient(http.DefaultClient, base, bearer(tok))
	}
	createOrder := func(tok string) (string, error) {
		ocid := uuid.NewString()
		_, err := orders(tok).CreateOrder(ctx, connect.NewRequest(&restaurantv1.CreateOrderRequest{
			CommandId: uuid.NewString(), OrderClientId: ocid, Type: restaurantv1.OrderType_ORDER_TYPE_TAKEAWAY,
		}))
		return ocid, err
	}

	// While unpaused: a takeaway order with one line sent to the kitchen.
	ocid, err := createOrder(s.waiter)
	if err != nil {
		t.Fatal(err)
	}
	added, err := orders(s.waiter).AddItems(ctx, connect.NewRequest(&restaurantv1.AddItemsRequest{
		CommandId: uuid.NewString(), OrderClientId: ocid, Send: true,
		Items: []*restaurantv1.NewItem{{ClientId: uuid.NewString(), MenuItemId: s.menuItem.String(), Quantity: 1}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	itemID := added.Msg.GetOrder().GetItems()[0].GetId()

	// A guest-ordering table, to check the public SubmitGuestOrder.
	sctx := tenant.WithRestaurant(ctx, s.id)
	var area uuid.UUID
	var code string
	if err := pool.QueryRow(sctx, `INSERT INTO areas (name_en) VALUES ('Hall') RETURNING id`).Scan(&area); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(sctx, `INSERT INTO dining_tables (area_id, name) VALUES ($1, 'T1') RETURNING guest_code`, area).Scan(&code); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(sctx, `UPDATE settings SET guest_ordering = true WHERE restaurant_id = $1`, s.id); err != nil {
		t.Fatal(err)
	}

	s.pause(t)

	// Orders and bills are blocked.
	_, err = createOrder(s.waiter)
	wantReason(t, err, reasonPaused, "")
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("code = %v", connect.CodeOf(err))
	}
	_, err = orders(s.waiter).AddItems(ctx, connect.NewRequest(&restaurantv1.AddItemsRequest{
		CommandId: uuid.NewString(), OrderClientId: ocid,
		Items: []*restaurantv1.NewItem{{ClientId: uuid.NewString(), MenuItemId: s.menuItem.String(), Quantity: 1}},
	}))
	wantReason(t, err, reasonPaused, "")
	billing := restaurantv1connect.NewBillingServiceClient(http.DefaultClient, base, bearer(s.owner))
	_, err = billing.IssueBill(ctx, connect.NewRequest(&restaurantv1.IssueBillRequest{CommandId: uuid.NewString(), OrderClientId: ocid}))
	wantReason(t, err, reasonPaused, "")
	guestClient := restaurantv1connect.NewGuestServiceClient(http.DefaultClient, base)
	_, err = guestClient.SubmitGuestOrder(ctx, connect.NewRequest(&restaurantv1.SubmitGuestOrderRequest{
		TableCode: code, RequestId: uuid.NewString(),
		Lines: []*restaurantv1.GuestLineInput{{MenuItemId: s.menuItem.String(), Quantity: 1}},
	}))
	wantReason(t, err, reasonPaused, "")

	// Reads still work.
	if _, err := orders(s.waiter).ListOpenOrders(ctx, connect.NewRequest(&restaurantv1.ListOpenOrdersRequest{})); err != nil {
		t.Fatalf("ListOpenOrders: %v", err)
	}
	// The kitchen still works the sent line.
	kitchen := restaurantv1connect.NewKitchenServiceClient(http.DefaultClient, base, bearer(s.kitchen))
	if _, err := kitchen.StartItems(ctx, connect.NewRequest(&restaurantv1.StartItemsRequest{ItemIds: []string{itemID}})); err != nil {
		t.Fatalf("StartItems: %v", err)
	}
	// Reports still work.
	reports := restaurantv1connect.NewReportServiceClient(http.DefaultClient, base, bearer(s.owner))
	if _, err := reports.SalesBook(ctx, connect.NewRequest(&restaurantv1.RangeRequest{
		FromUnix: time.Now().Add(-24 * time.Hour).Unix(), ToUnix: time.Now().Add(time.Hour).Unix(),
	})); err != nil {
		t.Fatalf("SalesBook: %v", err)
	}
	// The subscription RPCs still work, and say PAUSED.
	subs := restaurantv1connect.NewSubscriptionServiceClient(http.DefaultClient, base, bearer(s.owner))
	got, err := subs.GetSubscription(ctx, connect.NewRequest(&restaurantv1.GetSubscriptionRequest{}))
	if err != nil || got.Msg.GetSubscription().GetState() != restaurantv1.SubscriptionState_SUBSCRIPTION_STATE_PAUSED {
		t.Fatalf("GetSubscription = %v, %v", got, err)
	}
	if _, err := subs.ReportPayment(ctx, connect.NewRequest(validReport())); err != nil {
		t.Fatalf("ReportPayment: %v", err)
	}

	// Another restaurant is unaffected.
	if _, err := createOrder(other.waiter); err != nil {
		t.Fatalf("other restaurant CreateOrder: %v", err)
	}
}

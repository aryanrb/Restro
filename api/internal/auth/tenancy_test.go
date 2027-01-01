package auth_test

import (
	"context"
	"testing"
	"time"

	"github.com/oneaccord/restro/api/internal/dbtest"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// newRestaurant creates a second (or third...) restaurant with its organisation.
// Restaurants are never truncated by fixtures, so the name is made unique.
func newRestaurant(t *testing.T, ctx context.Context, q *sqlc.Queries, name string) sqlc.Restaurant {
	t.Helper()
	ctx = tenant.Unscoped(ctx) // creating a restaurant is a cross-restaurant act
	org, err := q.CreateOrganisation(ctx, name+" org")
	if err != nil {
		t.Fatalf("create org: %v", err)
	}
	r, err := q.CreateRestaurant(ctx, sqlc.CreateRestaurantParams{
		OrganisationID: org.ID, Name: name + " " + uuid.NewString()[:8],
		TrialEndsAt: time.Now().Add(30 * 24 * time.Hour), EmailVerified: true,
	})
	if err != nil {
		t.Fatalf("create restaurant: %v", err)
	}
	return r
}

func mkUser(t *testing.T, ctx context.Context, q *sqlc.Queries, restaurantID uuid.UUID, role, username, email, password string) sqlc.User {
	t.Helper()
	ph, err := auth.HashSecret(password)
	if err != nil {
		t.Fatal(err)
	}
	var rid pgtype.UUID
	if restaurantID != uuid.Nil {
		rid = pgtype.UUID{Bytes: restaurantID, Valid: true}
		ctx = tenant.WithRestaurant(ctx, restaurantID)
	}
	u, err := q.CreateUser(ctx, sqlc.CreateUserParams{
		Name: role + " " + username, Role: role,
		Username:     pgtype.Text{String: username, Valid: username != ""},
		Email:        pgtype.Text{String: email, Valid: email != ""},
		PasswordHash: pgtype.Text{String: ph, Valid: true}, Language: "en", Active: true,
		RestaurantID: rid,
	})
	if err != nil {
		t.Fatalf("create user %q: %v", username, err)
	}
	return u
}

func defaultRestaurant(t *testing.T, ctx context.Context, q *sqlc.Queries) sqlc.Restaurant {
	t.Helper()
	r, err := q.FirstRestaurant(ctx)
	if err != nil {
		t.Fatalf("first restaurant: %v", err)
	}
	return r
}

// The pre-existing single-restaurant data becomes the oldest restaurant: it is
// never paused by the trial, and every user of it has a membership with their role.
func TestExistingDataFoldsIntoDefaultRestaurant(t *testing.T) {
	ctx := dbtest.Ctx()
	svc, q := newTestService(t)
	r := defaultRestaurant(t, ctx, q)
	if !r.EmailVerified || r.TrialEndsAt.Before(time.Now().AddDate(50, 0, 0)) || r.Paused {
		t.Fatalf("default restaurant must be verified, unpaused, trial ~forever: %+v", r)
	}
	seedOwnerActor(t, ctx, svc, q)
	staff, err := q.ListStaff(ctx)
	if err != nil || len(staff) != 1 {
		t.Fatalf("staff: %v %d", err, len(staff))
	}
	u := staff[0]
	if !u.RestaurantID.Valid || uuid.UUID(u.RestaurantID.Bytes) != r.ID {
		t.Fatalf("owner restaurant = %v, want %v", u.RestaurantID, r.ID)
	}
	g, err := q.GetStaffGrant(ctx, sqlc.GetStaffGrantParams{UserID: u.ID, RestaurantID: r.ID})
	if err != nil || g.Role != auth.RoleOwner {
		t.Fatalf("grant: %v %+v", err, g)
	}
	// A staff member saved later also gets a membership.
	owner := actorFor(t, ctx, q, u.ID)
	w, err := svc.SaveStaff(ctx, owner, auth.StaffInput{Name: "Gita", Role: auth.RoleWaiter, Active: true, Pin: "4444"})
	if err != nil {
		t.Fatalf("save staff: %v", err)
	}
	if g, err := q.GetStaffGrant(ctx, sqlc.GetStaffGrantParams{UserID: w.ID, RestaurantID: r.ID}); err != nil || g.Role != auth.RoleWaiter {
		t.Fatalf("waiter grant: %v %+v", err, g)
	}
}

func TestPasswordLoginByEmailCaseInsensitive(t *testing.T) {
	ctx := dbtest.Ctx()
	svc, q := newTestService(t)
	b := newRestaurant(t, ctx, q, "Email Cafe")
	mkUser(t, ctx, q, b.ID, auth.RoleOwner, "", "owner@x.com", "secret123")

	_, token, err := svc.PasswordLogin(ctx, " Owner@X.com ", "secret123")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	actor := svc.ResolveActor(ctx, token, "")
	if !actor.LoggedIn() || actor.RestaurantID != b.ID {
		t.Fatalf("actor restaurant = %v, want %v", actor.RestaurantID, b.ID)
	}
	resp, err := auth.NewHandler(svc, false).GetSession(auth.WithActor(ctx, actor), connect.NewRequest(&restaurantv1.GetSessionRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.Msg.GetRestaurantId() != b.ID.String() || resp.Msg.GetRestaurantName() != b.Name {
		t.Fatalf("session restaurant = %q %q", resp.Msg.GetRestaurantId(), resp.Msg.GetRestaurantName())
	}
	_, _, err = svc.PasswordLogin(ctx, "owner@x.com", "wrong")
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)
}

func TestUsernameUniquePerRestaurant(t *testing.T) {
	ctx := dbtest.Ctx()
	svc, q := newTestService(t)
	owner := seedOwnerActor(t, ctx, svc, q)
	b := newRestaurant(t, ctx, q, "Ram Cafe")

	if _, err := svc.SaveStaff(ctx, owner, auth.StaffInput{Name: "Ram", Role: auth.RoleManager, Active: true, Username: "ram", Password: "managerpass", Pin: "2222"}); err != nil {
		t.Fatalf("ram in A: %v", err)
	}
	bOwner := mkUser(t, ctx, q, b.ID, auth.RoleOwner, "bowner", "", "secret123")
	bActor := actorFor(t, ctx, q, bOwner.ID)
	if _, err := svc.SaveStaff(ctx, bActor, auth.StaffInput{Name: "Ram", Role: auth.RoleManager, Active: true, Username: "ram", Password: "managerpass", Pin: "2222"}); err != nil {
		t.Fatalf("ram in B: %v", err)
	}
	_, err := svc.SaveStaff(ctx, owner, auth.StaffInput{Name: "Ram 2", Role: auth.RoleManager, Active: true, Username: "ram", Password: "managerpass", Pin: "3333"})
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_DUPLICATE)
}

func TestUsernameLoginUsesDeviceRestaurant(t *testing.T) {
	ctx := dbtest.Ctx()
	svc, q := newTestService(t)
	a := defaultRestaurant(t, ctx, q)
	b := newRestaurant(t, ctx, q, "Device Cafe")
	mkUser(t, ctx, q, a.ID, auth.RoleOwner, "ram", "", "passwordA")
	ramB := mkUser(t, ctx, q, b.ID, auth.RoleOwner, "ram", "", "passwordB")

	// Enrol a device at B (as B's ram).
	dev, _, err := svc.EnrollDevice(ctx, actorFor(t, ctx, q, ramB.ID), "B counter")
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	if !dev.RestaurantID.Valid || uuid.UUID(dev.RestaurantID.Bytes) != b.ID {
		t.Fatalf("device restaurant = %v, want %v", dev.RestaurantID, b.ID)
	}
	onB := auth.WithActor(ctx, &auth.Actor{Device: &dev})
	u, token, err := svc.PasswordLogin(onB, "ram", "passwordB")
	if err != nil {
		t.Fatalf("login on B's device: %v", err)
	}
	if u.ID != ramB.ID || svc.ResolveActor(ctx, token, "").RestaurantID != b.ID {
		t.Fatalf("logged into the wrong ram")
	}
	// A's password on B's device: B's ram, wrong password.
	_, _, err = svc.PasswordLogin(onB, "ram", "passwordA")
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)
	// No device, two matches: refuse without saying which.
	_, _, err = svc.PasswordLogin(ctx, "ram", "passwordA")
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_INVALID_CREDENTIALS)
}

func TestOperatorHasNoRestaurant(t *testing.T) {
	ctx := tenant.Unscoped(dbtest.Ctx())
	_, q := newTestService(t)
	a := defaultRestaurant(t, ctx, q)
	ph, _ := auth.HashSecret("operator1")

	_, err := q.CreateUser(ctx, sqlc.CreateUserParams{
		Name: "Op", Role: auth.RoleOperator, Email: pgtype.Text{String: "op@restro.com.np", Valid: true},
		PasswordHash: pgtype.Text{String: ph, Valid: true}, Language: "en", Active: true,
		RestaurantID: pgtype.UUID{Bytes: a.ID, Valid: true},
	})
	if err == nil {
		t.Fatal("operator with a restaurant must violate the check")
	}
	_, err = q.CreateUser(ctx, sqlc.CreateUserParams{
		Name: "Owner", Role: auth.RoleOwner, Username: pgtype.Text{String: "nohome", Valid: true},
		PasswordHash: pgtype.Text{String: ph, Valid: true}, Language: "en", Active: true,
	})
	if err == nil {
		t.Fatal("owner without a restaurant must violate the check")
	}
	op, err := q.CreateUser(ctx, sqlc.CreateUserParams{
		Name: "Op", Role: auth.RoleOperator, Email: pgtype.Text{String: "op@restro.com.np", Valid: true},
		PasswordHash: pgtype.Text{String: ph, Valid: true}, Language: "en", Active: true,
	})
	if err != nil {
		t.Fatalf("operator without restaurant: %v", err)
	}
	if op.RestaurantID.Valid {
		t.Fatal("operator has a restaurant")
	}
}

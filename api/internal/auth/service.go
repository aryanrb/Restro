// Package auth owns authentication, sessions, device enrolment, staff accounts and
// the manager-PIN override. Service methods own business rules, DB access and
// errors; the Connect handlers stay thin. Audit rows are written in the same
// transaction as the change.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/oneaccord/restro/api/internal/audit/hook"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/tenant"
)

const (
	sessionTTL   = 12 * time.Hour
	pinLockAfter = 5 // failed PIN attempts
)

// pinLockDurations is the progressive PIN lockout: the 1st lock lasts 2 min, the
// 2nd 5 min, the 3rd and later 30 min. A correct PIN or an owner/manager reset
// clears the escalation; an expired lock gives a fresh pinLockAfter attempts.
var pinLockDurations = []time.Duration{2 * time.Minute, 5 * time.Minute, 30 * time.Minute}

func pinLockSecs() []int32 {
	out := make([]int32, len(pinLockDurations))
	for i, d := range pinLockDurations {
		out[i] = int32(d / time.Second)
	}
	return out
}

// pinLocked reports whether u's PIN is locked at now. A row at the attempt limit
// with no expiry is treated as locked (fail closed).
func pinLocked(u sqlc.User, now time.Time) bool {
	if u.PinLockedUntil.Valid {
		return u.PinLockedUntil.Time.After(now)
	}
	return u.FailedPinAttempts >= pinLockAfter
}

// pinLockedErr is PIN_LOCKED with the remaining wait (rounded up to a minute).
func pinLockedErr(u sqlc.User, now time.Time) *connecterr.Error {
	e := connecterr.PinLocked()
	if u.PinLockedUntil.Valid {
		mins := int((u.PinLockedUntil.Time.Sub(now) + time.Minute - 1) / time.Minute)
		if mins < 1 {
			mins = 1
		}
		e.Message = fmt.Sprintf("PIN locked, try again in %d min", mins)
	}
	return e
}

// Service holds the connection pool (for transactions) and a non-tx Queries for
// reads.
type Service struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
	log  *zap.Logger
	now  func() time.Time // PIN lockout clock; injectable for tests
}

func NewService(pool *pgxpool.Pool, log *zap.Logger) *Service {
	return &Service{pool: pool, q: sqlc.New(pool), log: log, now: time.Now}
}

// ManagerApproval is an inline manager-PIN override carried by privileged commands.
type ManagerApproval struct {
	ManagerUserID string
	Pin           string
}

// --- pgtype helpers ---

func ptext(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
func ptextOpt(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return ptext(s)
}
func puuid(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

// puuidOpt is NULL for uuid.Nil.
func puuidOpt(id uuid.UUID) pgtype.UUID {
	if id == uuid.Nil {
		return pgtype.UUID{}
	}
	return puuid(id)
}

// sameRestaurant reports whether a nullable restaurant column is restaurant id.
func sameRestaurant(col pgtype.UUID, id uuid.UUID) bool {
	return col.Valid && uuid.UUID(col.Bytes) == id
}

// NormaliseEmail is how emails are stored and looked up: trimmed, lowercased.
func NormaliseEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

func auditJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func (s *Service) internal(where string, err error) *connecterr.Error {
	s.log.Error(where, zap.Error(err))
	return connecterr.Internal(err)
}

// ResolveActor is best-effort: it never errors, returning an empty-ish Actor when
// the session/device can't be resolved (treated as logged out / un-enrolled).
// A session acts for its restaurant with the user's membership role there; a
// session whose user has no membership at that restaurant is treated as logged
// out. Operator sessions have no restaurant. A device cookie from another
// restaurant than the session's is ignored.
// The lookups run unscoped (the session/device decide the restaurant).
func (s *Service) ResolveActor(ctx context.Context, sessionToken, deviceToken string) *Actor {
	ctx = tenant.Unscoped(ctx)
	a := &Actor{}
	if deviceToken != "" {
		if d, err := s.q.GetDeviceByTokenHash(ctx, hashToken(deviceToken)); err == nil {
			a.Device = &d
			if d.RestaurantID.Valid {
				a.RestaurantID = d.RestaurantID.Bytes
			}
		}
	}
	if sessionToken != "" {
		if row, err := s.q.GetActiveSessionByTokenHash(ctx, hashToken(sessionToken)); err == nil {
			u := row.User
			var rid uuid.UUID
			ok := false
			switch {
			case !row.Session.RestaurantID.Valid:
				ok = u.Role == RoleOperator
			case row.GrantRole != "":
				rid, ok = row.Session.RestaurantID.Bytes, true
				u.Role = row.GrantRole
			}
			if ok {
				a.User, a.Token = &u, sessionToken
				if a.Device != nil && !sameRestaurant(a.Device.RestaurantID, rid) {
					a.Device = nil
				}
				a.RestaurantID = rid
			}
		}
	}
	if a.RestaurantID != uuid.Nil {
		r, err := s.q.GetRestaurant(ctx, a.RestaurantID)
		if err != nil {
			s.log.Error("resolve actor restaurant", zap.Error(err))
			return &Actor{}
		}
		a.Restaurant = &r
	}
	return a
}

// issueSession creates a session + a login audit row in one transaction and clears
// any PIN-failure count. Returns the raw token (the handler sets the cookie).
// The session belongs to the user's home restaurant (NULL for operators), and
// the writes act for it. Operator logins are not written to audit_log (a
// restaurant's log); they are logged instead.
func (s *Service) issueSession(ctx context.Context, u sqlc.User, deviceID pgtype.UUID) (string, *connecterr.Error) {
	return s.issueSessionVia(ctx, u, deviceID, "")
}

func (s *Service) issueSessionVia(ctx context.Context, u sqlc.User, deviceID pgtype.UUID, via string) (string, *connecterr.Error) {
	ctx = userScope(ctx, u)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", s.internal("begin", err)
	}
	defer tx.Rollback(ctx)
	token, cerr := s.createSession(ctx, s.q.WithTx(tx), u, deviceID, via)
	if cerr != nil {
		return "", cerr
	}
	if err := tx.Commit(ctx); err != nil {
		return "", s.internal("commit", err)
	}
	return token, nil
}

// createSession writes the session, clears PIN failures and audits the login on
// q (the caller's transaction, acting for u's restaurant). via ("signup",
// "google"...) is recorded in the audit row when set.
func (s *Service) createSession(ctx context.Context, q *sqlc.Queries, u sqlc.User, deviceID pgtype.UUID, via string) (string, *connecterr.Error) {
	token, err := newToken()
	if err != nil {
		return "", s.internal("new token", err)
	}
	if _, err := q.CreateSession(ctx, sqlc.CreateSessionParams{
		TokenHash:    hashToken(token),
		UserID:       u.ID,
		DeviceID:     deviceID,
		ExpiresAt:    time.Now().Add(sessionTTL),
		RestaurantID: u.RestaurantID,
	}); err != nil {
		return "", s.internal("create session", err)
	}
	if err := q.ResetPinFailures(ctx, u.ID); err != nil {
		return "", s.internal("reset pin failures", err)
	}
	if !u.RestaurantID.Valid {
		s.log.Info("operator login", zap.String("user", u.ID.String()), zap.String("via", via))
		return token, nil
	}
	var after []byte
	if via != "" {
		after = auditJSON(map[string]any{"via": via})
	}
	if err := hook.Insert(ctx, q, sqlc.InsertAuditParams{
		ActorUserID: puuid(u.ID), Action: "login", Entity: "user", EntityID: ptext(u.ID.String()), After: after, DeviceLabel: ptextOpt(DeviceLabel(ctx)),
	}); err != nil {
		return "", s.internal("audit login", err)
	}
	return token, nil
}

// IssueSessionTx logs u in inside the caller's transaction q (which must act for
// u's home restaurant): session row, PIN-failure reset and a login audit row
// (after = {"via": via} when via is set). deviceID may be NULL. Returns the raw
// session token for the cookie. Used by AccountService signup.
func (s *Service) IssueSessionTx(ctx context.Context, q *sqlc.Queries, u sqlc.User, deviceID pgtype.UUID, via string) (string, error) {
	token, cerr := s.createSession(ctx, q, u, deviceID, via)
	if cerr != nil {
		return "", cerr
	}
	return token, nil
}

// IssueSession logs u in with its own transaction (no device), as a password
// login does. Used by AccountService's Google login.
func (s *Service) IssueSession(ctx context.Context, u sqlc.User, via string) (string, error) {
	token, cerr := s.issueSessionVia(ctx, u, pgtype.UUID{}, via)
	if cerr != nil {
		return "", cerr
	}
	return token, nil
}

// EnrollDeviceTx enrols a shared PIN-login device for restaurantID inside the
// caller's transaction q (acting for that restaurant), audited as actorUserID.
// Returns the device and its raw token for the rm_device cookie. Used by
// AccountService signup ("Owner's device").
func (s *Service) EnrollDeviceTx(ctx context.Context, q *sqlc.Queries, restaurantID, actorUserID uuid.UUID, label string) (sqlc.Device, string, error) {
	token, err := newToken()
	if err != nil {
		return sqlc.Device{}, "", s.internal("new device token", err)
	}
	d, err := q.CreateDevice(ctx, sqlc.CreateDeviceParams{TokenHash: hashToken(token), Label: label, RestaurantID: puuidOpt(restaurantID)})
	if err != nil {
		return sqlc.Device{}, "", s.internal("create device", err)
	}
	if err := hook.Insert(ctx, q, sqlc.InsertAuditParams{
		ActorUserID: puuid(actorUserID), Action: "device.enroll", Entity: "device",
		EntityID: ptext(d.ID.String()), After: auditJSON(map[string]any{"label": label}), DeviceLabel: ptext(label),
	}); err != nil {
		return sqlc.Device{}, "", s.internal("audit device enroll", err)
	}
	return d, token, nil
}

// PasswordLogin validates an email or username + password and issues a session.
// An identifier containing "@" is an email (one global identity, matched
// case-insensitively). A username is unique only within a restaurant: it is
// resolved within the enrolled device's restaurant, or, with no device, only when
// exactly one restaurant has it. Every miss is INVALID_CREDENTIALS, with no hint.
func (s *Service) PasswordLogin(ctx context.Context, identifier, password string) (sqlc.User, string, error) {
	u, cerr := s.findPasswordUser(ctx, strings.TrimSpace(identifier))
	if cerr != nil {
		return sqlc.User{}, "", cerr
	}
	if !u.Active || !u.PasswordHash.Valid {
		return sqlc.User{}, "", connecterr.InvalidCredentials()
	}
	ok, err := VerifySecret(password, u.PasswordHash.String)
	if err != nil {
		return sqlc.User{}, "", s.internal("verify password", err)
	}
	if !ok {
		return sqlc.User{}, "", connecterr.InvalidCredentials()
	}
	token, cerr := s.issueSession(ctx, u, pgtype.UUID{})
	if cerr != nil {
		return sqlc.User{}, "", cerr
	}
	return u, token, nil
}

// findPasswordUser looks the identity up across restaurants (unscoped).
func (s *Service) findPasswordUser(ctx context.Context, ident string) (sqlc.User, *connecterr.Error) {
	ctx = tenant.Unscoped(ctx)
	if strings.Contains(ident, "@") {
		u, err := s.q.GetUserByEmail(ctx, NormaliseEmail(ident))
		if errors.Is(err, pgx.ErrNoRows) {
			return sqlc.User{}, connecterr.InvalidCredentials()
		}
		if err != nil {
			return sqlc.User{}, s.internal("get user by email", err)
		}
		return u, nil
	}
	users, err := s.q.GetUsersByUsername(ctx, ptext(ident))
	if err != nil {
		return sqlc.User{}, s.internal("get users by username", err)
	}
	if d := ActorFrom(ctx).Device; d != nil && d.RestaurantID.Valid {
		kept := users[:0]
		for _, u := range users {
			if sameRestaurant(u.RestaurantID, d.RestaurantID.Bytes) {
				kept = append(kept, u)
			}
		}
		users = kept
	}
	if len(users) != 1 {
		return sqlc.User{}, connecterr.InvalidCredentials()
	}
	return users[0], nil
}

// PinLogin validates a staff PIN on an enrolled shared device and issues a session.
func (s *Service) PinLogin(ctx context.Context, userID uuid.UUID, pin string, device *sqlc.Device) (sqlc.User, string, error) {
	if device == nil || !device.Shared || !device.RestaurantID.Valid {
		return sqlc.User{}, "", connecterr.DeviceNotShared()
	}
	ctx = tenant.WithRestaurant(ctx, device.RestaurantID.Bytes) // the device decides the restaurant
	u, err := s.q.GetUserByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return sqlc.User{}, "", connecterr.InvalidCredentials()
	}
	if err != nil {
		return sqlc.User{}, "", s.internal("get user by id", err)
	}
	if !device.RestaurantID.Valid || !sameRestaurant(u.RestaurantID, device.RestaurantID.Bytes) {
		return sqlc.User{}, "", connecterr.InvalidCredentials() // not this device's restaurant
	}
	if now := s.now(); pinLocked(u, now) {
		return sqlc.User{}, "", pinLockedErr(u, now)
	}
	if !u.Active || !u.PinHash.Valid {
		return sqlc.User{}, "", connecterr.InvalidCredentials()
	}
	if cerr := s.checkPin(ctx, u, pin, connecterr.InvalidCredentials()); cerr != nil {
		return sqlc.User{}, "", cerr
	}
	token, cerr := s.issueSession(ctx, u, puuid(device.ID))
	if cerr != nil {
		return sqlc.User{}, "", cerr
	}
	return u, token, nil
}

// checkPin verifies pin against u's PIN hash under the shared lockout used by PIN
// login and manager approval. The attempt is counted atomically BEFORE the
// (slow) hash check, so parallel guesses can't each slip under the limit; the
// attempt reaching the limit sets a progressive, auto-expiring lock in the same
// statement, and a correct PIN clears the counter, lock and escalation. Returns
// nil on success, PinLocked (with the remaining wait) once locked, otherwise
// wrongPin. Runs on the pool (not a caller's tx) so failures persist even if the
// surrounding command rolls back.
func (s *Service) checkPin(ctx context.Context, u sqlc.User, pin string, wrongPin *connecterr.Error) *connecterr.Error {
	now := s.now()
	reserved, err := s.q.ReservePinAttempt(ctx, sqlc.ReservePinAttemptParams{
		ID: u.ID, LockAfter: pinLockAfter, Now: now, LockSecs: pinLockSecs(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Locked by a concurrent attempt since u was read: report the live lock.
		cur, gerr := s.q.GetUserByID(ctx, u.ID)
		if gerr != nil {
			return connecterr.PinLocked()
		}
		return pinLockedErr(cur, now)
	}
	if err != nil {
		return s.internal("reserve pin attempt", err)
	}
	ok, err := VerifySecret(pin, u.PinHash.String)
	if err != nil {
		return s.internal("verify pin", err)
	}
	if !ok {
		if pinLocked(reserved, now) {
			// This attempt set the lock (an already-locked PIN gets ErrNoRows above).
			s.auditPinLocked(ctx, reserved)
			return pinLockedErr(reserved, now)
		}
		return wrongPin
	}
	if err := s.q.ResetPinFailures(ctx, u.ID); err != nil {
		return s.internal("reset pin failures", err)
	}
	return nil
}

// auditPinLocked records an owner's or manager's PIN getting locked out
// ("manager_pin.locked": actor = whoever was trying, "" on a PIN-login screen;
// entity = the locked user). It runs on the pool like the attempt counter, so it
// stays even though the request fails. Best-effort: a failure is only logged.
func (s *Service) auditPinLocked(ctx context.Context, u sqlc.User) {
	if !isPrivileged(u.Role) {
		return
	}
	var actor pgtype.UUID
	if a := ActorFrom(ctx); a.LoggedIn() {
		actor = puuid(a.User.ID)
	}
	if err := hook.Insert(ctx, s.q, sqlc.InsertAuditParams{
		ActorUserID: actor, Action: "manager_pin.locked", Entity: "user", EntityID: ptext(u.ID.String()),
		DeviceLabel: ptextOpt(DeviceLabel(ctx)),
	}); err != nil {
		s.log.Error("audit pin lock", zap.Error(err))
	}
}

// EnrollDevice marks the caller's device as a shared PIN-login device.
func (s *Service) EnrollDevice(ctx context.Context, actor *Actor, label string) (sqlc.Device, string, error) {
	if !actor.LoggedIn() {
		return sqlc.Device{}, "", connecterr.Unauthenticated("login required")
	}
	if !isPrivileged(actor.User.Role) {
		return sqlc.Device{}, "", connecterr.NotAllowed("only owners and managers can enrol a device")
	}
	ctx = tenant.WithRestaurant(ctx, actor.restaurant())
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return sqlc.Device{}, "", s.internal("begin", err)
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)

	d, token, err := s.EnrollDeviceTx(ctx, q, actor.restaurant(), actor.User.ID, label)
	if err != nil {
		return sqlc.Device{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return sqlc.Device{}, "", s.internal("commit", err)
	}
	return d, token, nil
}

// Logout revokes the current session. Idempotent when already logged out.
func (s *Service) Logout(ctx context.Context, actor *Actor) error {
	if !actor.LoggedIn() {
		return nil
	}
	operator := actor.User.Role == RoleOperator
	ctx = actorScope(ctx, actor)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return s.internal("begin", err)
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if err := q.RevokeSession(ctx, hashToken(actor.Token)); err != nil {
		return s.internal("revoke session", err)
	}
	if operator {
		return tx.Commit(ctx)
	}
	if err := hook.Insert(ctx, q, sqlc.InsertAuditParams{
		ActorUserID: puuid(actor.User.ID), Action: "logout", Entity: "user", EntityID: ptext(actor.User.ID.String()), DeviceLabel: ptextOpt(DeviceLabel(ctx)),
	}); err != nil {
		return s.internal("audit logout", err)
	}
	return tx.Commit(ctx)
}

// SetLanguage saves the caller's per-user language preference.
func (s *Service) SetLanguage(ctx context.Context, actor *Actor, language string) (sqlc.User, error) {
	if !actor.LoggedIn() {
		return sqlc.User{}, connecterr.Unauthenticated("login required")
	}
	u, err := s.q.SetUserLanguage(actorScope(ctx, actor), sqlc.SetUserLanguageParams{ID: actor.User.ID, Language: language})
	if err != nil {
		return sqlc.User{}, s.internal("set language", err)
	}
	return u, nil
}

// ListPinUsers returns the staff picker, only on an enrolled shared device.
func (s *Service) ListPinUsers(ctx context.Context, device *sqlc.Device) ([]sqlc.User, error) {
	if device == nil || !device.Shared {
		return nil, connecterr.DeviceNotShared()
	}
	if !device.RestaurantID.Valid {
		return nil, connecterr.DeviceNotShared()
	}
	users, err := s.q.ListActiveUsers(tenant.WithRestaurant(ctx, device.RestaurantID.Bytes), device.RestaurantID)
	if err != nil {
		return nil, s.internal("list active users", err)
	}
	return users, nil
}

// ListStaff returns all accounts (owner/manager only).
func (s *Service) ListStaff(ctx context.Context, actor *Actor) ([]sqlc.User, error) {
	if !actor.LoggedIn() || !isPrivileged(actor.User.Role) {
		return nil, connecterr.NotAllowed("only owners and managers can view staff")
	}
	staff, err := s.q.ListStaff(actorScope(ctx, actor))
	if err != nil {
		return nil, s.internal("list staff", err)
	}
	return staff, nil
}

// SaveStaff creates or updates a staff account, enforcing the role hierarchy,
// self-protection and last-owner rules, with validation and username uniqueness.
func (s *Service) SaveStaff(ctx context.Context, actor *Actor, in StaffInput) (sqlc.User, error) {
	if !actor.LoggedIn() || !isPrivileged(actor.User.Role) {
		return sqlc.User{}, connecterr.NotAllowed("only owners and managers can manage staff")
	}
	if verr := in.validate(); verr != nil {
		return sqlc.User{}, verr
	}

	rid := actor.restaurant()
	if rid == uuid.Nil {
		return sqlc.User{}, connecterr.NotAllowed("no restaurant")
	}
	ctx = tenant.WithRestaurant(ctx, rid)
	editing := !in.isNew()
	var existing sqlc.User
	if editing {
		id, err := uuid.Parse(in.ID)
		if err != nil {
			return sqlc.User{}, connecterr.Invalid("id", "invalid id")
		}
		existing, err = s.q.GetUserByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !sameRestaurant(existing.RestaurantID, rid)) {
			return sqlc.User{}, connecterr.NotFound("staff not found")
		}
		if err != nil {
			return sqlc.User{}, s.internal("get user by id", err)
		}
	}

	// A manager may not create or edit a privileged account.
	if actor.User.Role == RoleManager && (isPrivileged(in.Role) || (editing && isPrivileged(existing.Role))) {
		return sqlc.User{}, connecterr.NotAllowed("managers cannot manage owner or manager accounts")
	}
	// No changing your own role or deactivating yourself.
	if editing && existing.ID == actor.User.ID && (in.Role != existing.Role || !in.Active) {
		return sqlc.User{}, connecterr.NotAllowed("you cannot change your own role or deactivate yourself")
	}
	// The last active owner cannot be demoted or deactivated.
	if editing && existing.Role == RoleOwner && existing.Active && (in.Role != RoleOwner || !in.Active) {
		n, err := s.q.CountActiveOwners(ctx, puuid(rid))
		if err != nil {
			return sqlc.User{}, s.internal("count owners", err)
		}
		if n <= 1 {
			return sqlc.User{}, connecterr.NotAllowed("the last active owner cannot be removed or demoted")
		}
	}

	username := ""
	if isPrivileged(in.Role) {
		username = in.Username
	}
	if username != "" {
		if u, err := s.q.GetUserByRestaurantUsername(ctx, sqlc.GetUserByRestaurantUsernameParams{RestaurantID: puuid(rid), Username: ptext(username)}); err == nil {
			if !editing || u.ID != existing.ID {
				return sqlc.User{}, connecterr.Duplicate("username", "username already taken")
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return sqlc.User{}, s.internal("check username", err)
		}
	}

	// Carry forward existing secrets; hash any provided ones.
	var passwordHash, pinHash pgtype.Text
	if editing {
		passwordHash, pinHash = existing.PasswordHash, existing.PinHash
	}
	if in.Password != "" {
		h, err := HashSecret(in.Password)
		if err != nil {
			return sqlc.User{}, s.internal("hash password", err)
		}
		passwordHash = ptext(h)
	}
	if in.Pin != "" {
		h, err := HashSecret(in.Pin)
		if err != nil {
			return sqlc.User{}, s.internal("hash pin", err)
		}
		pinHash = ptext(h)
	}
	if !isPrivileged(in.Role) { // non-privileged accounts have no username/password
		username = ""
		passwordHash = pgtype.Text{}
	}
	phone := existing.Phone // "" for a new account
	if in.Phone != nil {
		phone, _ = NormalisePhone(*in.Phone) // validated above
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return sqlc.User{}, s.internal("begin", err)
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)

	var saved sqlc.User
	action := "staff.create"
	if editing {
		action = "staff.update"
		saved, err = q.UpdateUser(ctx, sqlc.UpdateUserParams{
			ID: existing.ID, Name: in.Name, Role: in.Role, Username: ptextOpt(username),
			PasswordHash: passwordHash, PinHash: pinHash, Active: in.Active, Phone: phone,
		})
	} else {
		saved, err = q.CreateUser(ctx, sqlc.CreateUserParams{
			Name: in.Name, Role: in.Role, Username: ptextOpt(username),
			PasswordHash: passwordHash, PinHash: pinHash, Language: "en", Active: in.Active, Phone: phone,
			RestaurantID: puuid(rid), // the membership row follows (users_sync_home_grant trigger, same tx)
		})
	}
	if err != nil {
		return sqlc.User{}, s.internal("save staff", err)
	}

	var before []byte
	if editing {
		before = auditJSON(map[string]any{"name": existing.Name, "role": existing.Role, "active": existing.Active})
	}
	if err := hook.Insert(ctx, q, sqlc.InsertAuditParams{
		ActorUserID: puuid(actor.User.ID), Action: action, Entity: "user", EntityID: ptext(saved.ID.String()),
		Before: before, After: auditJSON(map[string]any{"name": saved.Name, "role": saved.Role, "active": saved.Active}), DeviceLabel: ptextOpt(DeviceLabel(ctx)),
	}); err != nil {
		return sqlc.User{}, s.internal("audit staff save", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return sqlc.User{}, s.internal("commit", err)
	}
	return saved, nil
}

// ResetPin sets a new PIN, unlocks immediately and clears the lockout escalation
// (owner/manager only).
func (s *Service) ResetPin(ctx context.Context, actor *Actor, userID uuid.UUID, pin string) error {
	if !actor.LoggedIn() || !isPrivileged(actor.User.Role) {
		return connecterr.NotAllowed("only owners and managers can reset PINs")
	}
	if !pinRe.MatchString(pin) {
		return connecterr.Invalid("pin", "PIN must be 4–6 digits")
	}
	ctx = actorScope(ctx, actor)
	target, err := s.q.GetUserByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !sameRestaurant(target.RestaurantID, actor.restaurant())) {
		return connecterr.NotFound("staff not found")
	}
	if err != nil {
		return s.internal("get user by id", err)
	}
	// Same hierarchy as SaveStaff: a manager may not touch owner/manager accounts,
	// which includes their own (otherwise a locked manager could unlock themselves).
	// Owners may reset anyone.
	if actor.User.Role == RoleManager && isPrivileged(target.Role) {
		return connecterr.NotAllowed("managers can only reset PINs of cashier, waiter or kitchen staff")
	}
	h, err := HashSecret(pin)
	if err != nil {
		return s.internal("hash pin", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return s.internal("begin", err)
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	if err := q.SetUserPin(ctx, sqlc.SetUserPinParams{ID: target.ID, PinHash: ptext(h)}); err != nil {
		return s.internal("set pin", err)
	}
	if err := hook.Insert(ctx, q, sqlc.InsertAuditParams{
		ActorUserID: puuid(actor.User.ID), Action: "staff.reset_pin", Entity: "user", EntityID: ptext(userID.String()), DeviceLabel: ptextOpt(DeviceLabel(ctx)),
	}); err != nil {
		return s.internal("audit reset pin", err)
	}
	return tx.Commit(ctx)
}

// VerifyManagerApproval checks an inline manager override. Returns the approving
// manager, ManagerApprovalInvalid, or PinLocked. Wrong PINs share the PIN-login
// failure counter and progressive lockout (pinLockAfter, pinLockDurations), so an
// approval PIN cannot be brute-forced; a correct PIN clears the counter. The counter updates run on the
// pool, not the caller's transaction, so a rolled-back command still counts.
func (s *Service) VerifyManagerApproval(ctx context.Context, a ManagerApproval) (sqlc.User, error) {
	id, err := uuid.Parse(a.ManagerUserID)
	if err != nil {
		return sqlc.User{}, connecterr.ManagerApprovalInvalid()
	}
	u, err := s.q.GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return sqlc.User{}, connecterr.ManagerApprovalInvalid()
	}
	if err != nil {
		return sqlc.User{}, s.internal("get manager", err)
	}
	if !u.Active || !isPrivileged(u.Role) || !u.PinHash.Valid {
		return sqlc.User{}, connecterr.ManagerApprovalInvalid()
	}
	if rid := ActorFrom(ctx).restaurant(); rid != uuid.Nil && !sameRestaurant(u.RestaurantID, rid) {
		return sqlc.User{}, connecterr.ManagerApprovalInvalid() // another restaurant's manager
	}
	if now := s.now(); pinLocked(u, now) {
		return sqlc.User{}, pinLockedErr(u, now)
	}
	if cerr := s.checkPin(ctx, u, a.Pin, connecterr.ManagerApprovalInvalid()); cerr != nil {
		return sqlc.User{}, cerr
	}
	return u, nil
}

// SeedOwner creates the first owner of the oldest restaurant (the one migration
// 021 folds the pre-existing deployment into), bypassing the actor/role checks.
// Used by boot seeding and tests. No-op if that restaurant already has users.
func (s *Service) SeedOwner(ctx context.Context, name, username, password, pin string) (created bool, err error) {
	rest, err := s.q.FirstRestaurant(tenant.Unscoped(ctx))
	if err != nil {
		return false, err
	}
	ctx = tenant.WithRestaurant(ctx, rest.ID)
	n, err := s.q.CountRestaurantUsers(ctx, puuid(rest.ID))
	if err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	ph, err := HashSecret(password)
	if err != nil {
		return false, err
	}
	pinH, err := HashSecret(pin)
	if err != nil {
		return false, err
	}
	// The OWNER membership is written by the users_sync_home_grant trigger in the
	// same statement.
	if _, err := s.q.CreateUser(ctx, sqlc.CreateUserParams{
		Name: name, Role: RoleOwner, Username: ptext(username),
		PasswordHash: ptext(ph), PinHash: ptext(pinH), Language: "en", Active: true,
		RestaurantID: puuid(rest.ID),
	}); err != nil {
		return false, err
	}
	return true, nil
}

// userScope acts for u's home restaurant; operators (no restaurant) run unscoped.
func userScope(ctx context.Context, u sqlc.User) context.Context {
	if !u.RestaurantID.Valid {
		return tenant.Unscoped(ctx)
	}
	return tenant.WithRestaurant(ctx, u.RestaurantID.Bytes)
}

// actorScope acts for the actor's restaurant; an operator (no restaurant) runs
// unscoped, for their own user/session rows only.
func actorScope(ctx context.Context, a *Actor) context.Context {
	if rid := a.restaurant(); rid != uuid.Nil {
		return tenant.WithRestaurant(ctx, rid)
	}
	if a.LoggedIn() && a.User.Role == RoleOperator {
		return tenant.Unscoped(ctx)
	}
	return ctx
}

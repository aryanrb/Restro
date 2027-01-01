package account

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/googleauth"
	"github.com/oneaccord/restro/api/internal/tenancy"
	"github.com/oneaccord/restro/api/internal/tenant"

	"connectrpc.com/connect"
)

const (
	trialDays       = 30
	verifyDays      = 3
	trialMemory     = 365 * 24 * time.Hour // a mobile/email may start one trial per 12 months
	ownerDeviceName = "Owner's device"
)

// Login is a logged-in owner: the session (and, after signup, device) tokens for
// the cookies and the Session message.
type Login struct {
	SessionToken string
	DeviceToken  string // "" when no device was enrolled
	Session      *restaurantv1.Session
}

// SignupInput is a password or Google signup.
type SignupInput struct {
	Name, RestaurantName, Email, Mobile string
	Password                            string // "" for Google
	Language                            string // "en" / "ne"
	GoogleSub                           string // set for Google signups (email already verified)
}

func alreadyUsedTrial(field string) *connecterr.Error {
	e := connecterr.New(connect.CodeFailedPrecondition, restaurantv1.ErrorReason_ERROR_REASON_ALREADY_USED_TRIAL,
		"this "+field+" has already been used for a free trial")
	e.Field = field
	return e
}

func langOf(l restaurantv1.Language) string {
	if l == restaurantv1.Language_LANGUAGE_NE {
		return "ne"
	}
	return "en"
}

func (s *Service) internal(where string, err error) *connecterr.Error {
	s.log.Error("account: "+where, zap.Error(err))
	return connecterr.Internal(fmt.Errorf("%s: %w", where, err))
}

// sendCode mails code; a failure is logged, not returned (the caller's change is
// already committed and the user can ask for a new code).
func (s *Service) sendCode(ctx context.Context, to, purpose, lang, code string) {
	subject, body := CodeMail(purpose, lang, code)
	if err := s.mail.Send(ctx, to, subject, body); err != nil {
		s.log.Error("account: send code mail", zap.String("purpose", purpose), zap.Error(err))
	}
}

func (s *Service) googleOn() error {
	if s.google == nil {
		return connecterr.Precondition("Google sign-in is not configured")
	}
	return nil
}

func (s *Service) signupOn() error {
	if !s.cfg.SignupEnabled {
		return connecterr.Precondition("signup is disabled")
	}
	return nil
}

// Signup creates a trial restaurant with its owner, logs the owner in on a new
// shared device and mails an email verification code.
func (s *Service) Signup(ctx context.Context, req *restaurantv1.SignupRequest) (*Login, error) {
	if err := s.signupOn(); err != nil {
		return nil, err
	}
	return s.signup(ctx, SignupInput{
		Name: strings.TrimSpace(req.GetName()), RestaurantName: strings.TrimSpace(req.GetRestaurantName()),
		Email: auth.NormaliseEmail(req.GetEmail()), Mobile: req.GetMobile(), Password: req.GetPassword(),
		Language: langOf(req.GetLanguage()),
	})
}

// GoogleSignup is Signup with a Google ID token: the email is Google-verified, so
// the restaurant starts verified and no code is sent; the Google account is claimed.
func (s *Service) GoogleSignup(ctx context.Context, req *restaurantv1.GoogleSignupRequest) (*Login, error) {
	if err := s.googleOn(); err != nil {
		return nil, err
	}
	if err := s.signupOn(); err != nil {
		return nil, err
	}
	id, err := s.verifyGoogle(ctx, req.GetIdToken())
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(id.Name)
	if name == "" {
		name, _, _ = strings.Cut(id.Email, "@")
	}
	return s.signup(ctx, SignupInput{
		Name: name, RestaurantName: strings.TrimSpace(req.GetRestaurantName()), Email: id.Email,
		Mobile: req.GetMobile(), Language: langOf(req.GetLanguage()), GoogleSub: id.Sub,
	})
}

func (s *Service) verifyGoogle(ctx context.Context, token string) (googleauth.Identity, error) {
	id, err := s.google.Verify(ctx, token)
	if err != nil {
		s.log.Info("account: google token rejected", zap.Error(err))
		return id, connecterr.Invalid("id_token", "Google sign-in failed")
	}
	id.Email = auth.NormaliseEmail(id.Email)
	if id.Email == "" {
		return id, connecterr.Invalid("id_token", "Google account has no email")
	}
	return id, nil
}

// signup runs in one transaction: unscoped for the global uniqueness checks
// (serialised per email and mobile by advisory locks), then acting for the new
// restaurant (tenancy.CreateRestaurant switches it) for its rows. Mail goes
// after commit.
func (s *Service) signup(ctx context.Context, in SignupInput) (*Login, error) {
	ctx = tenant.Unscoped(ctx)
	now := time.Now()
	var pwHash pgtype.Text
	if in.Password != "" {
		h, err := auth.HashSecret(in.Password)
		if err != nil {
			return nil, s.internal("hash password", err)
		}
		pwHash = pgtype.Text{String: h, Valid: true}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, s.internal("begin", err)
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)

	claims := [][2]string{{"EMAIL", in.Email}, {"MOBILE", in.Mobile}}
	if in.GoogleSub != "" {
		claims = append(claims, [2]string{"GOOGLE", in.GoogleSub})
	}
	for _, c := range claims {
		if err := q.LockAccountKey(ctx, c[0]+":"+c[1]); err != nil {
			return nil, s.internal("lock", err)
		}
	}
	if _, err := q.GetUserByEmail(ctx, in.Email); err == nil {
		return nil, alreadyUsedTrial("email")
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, s.internal("user by email", err)
	}
	for _, c := range claims {
		used, err := q.TrialClaimExists(ctx, sqlc.TrialClaimExistsParams{Kind: c[0], Value: c[1], Since: now.Add(-trialMemory)})
		if err != nil {
			return nil, s.internal("trial claim", err)
		}
		if used {
			field := strings.ToLower(c[0])
			if c[0] == "GOOGLE" {
				field = "id_token"
			}
			return nil, alreadyUsedTrial(field)
		}
	}

	verified := in.GoogleSub != ""
	var verifyBy *time.Time
	if !verified {
		v := now.AddDate(0, 0, verifyDays)
		verifyBy = &v
	}
	r, err := tenancy.CreateRestaurant(ctx, q, tenancy.NewRestaurant{
		OrganisationName: in.RestaurantName, Name: in.RestaurantName, TrialEndsAt: now.AddDate(0, 0, trialDays),
		EmailVerified: verified, VerifyBy: verifyBy, Mobile: in.Mobile,
	})
	if err != nil {
		return nil, s.internal("create restaurant", err)
	}
	owner, err := q.CreateUser(ctx, sqlc.CreateUserParams{
		Name: in.Name, Role: auth.RoleOwner, PasswordHash: pwHash, Language: in.Language, Active: true,
		Phone: in.Mobile, Email: pgtype.Text{String: in.Email, Valid: true},
		RestaurantID: pgtype.UUID{Bytes: r.ID, Valid: true},
	})
	if err != nil {
		return nil, s.internal("create owner", err)
	}
	for _, c := range claims {
		if err := q.InsertTrialClaim(ctx, sqlc.InsertTrialClaimParams{Kind: c[0], Value: c[1], RestaurantID: r.ID}); err != nil {
			return nil, s.internal("insert trial claim", err)
		}
	}
	dev, devToken, err := s.auth.EnrollDeviceTx(ctx, q, r.ID, owner.ID, ownerDeviceName)
	if err != nil {
		return nil, err
	}
	via := "signup"
	if verified {
		via = "google signup"
	}
	token, err := s.auth.IssueSessionTx(ctx, q, owner, pgtype.UUID{Bytes: dev.ID, Valid: true}, via)
	if err != nil {
		return nil, err
	}
	var code string
	if !verified {
		if code, err = IssueCode(ctx, q, in.Email, PurposeVerify); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, s.internal("commit", err)
	}
	if code != "" {
		s.sendCode(ctx, in.Email, PurposeVerify, in.Language, code)
	}
	return &Login{SessionToken: token, DeviceToken: devToken, Session: auth.ProtoSession(&owner, &dev, &r)}, nil
}

// GoogleLogin logs in the active user whose email the Google account verified.
// Unknown email → NOT_FOUND (the web offers signup).
func (s *Service) GoogleLogin(ctx context.Context, req *restaurantv1.GoogleLoginRequest) (*Login, error) {
	if err := s.googleOn(); err != nil {
		return nil, err
	}
	id, err := s.verifyGoogle(ctx, req.GetIdToken())
	if err != nil {
		return nil, err
	}
	uctx := tenant.Unscoped(ctx)
	u, err := s.q.GetUserByEmail(uctx, id.Email)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !u.Active) {
		return nil, connecterr.NotFound("no account for this Google email")
	}
	if err != nil {
		return nil, s.internal("user by email", err)
	}
	token, err := s.auth.IssueSession(ctx, u, "google")
	if err != nil {
		return nil, err
	}
	var rp *sqlc.Restaurant
	if u.RestaurantID.Valid {
		r, err := s.q.GetRestaurant(uctx, u.RestaurantID.Bytes)
		if err != nil {
			return nil, s.internal("restaurant", err)
		}
		rp = &r
	}
	return &Login{SessionToken: token, Session: auth.ProtoSession(&u, nil, rp)}, nil
}

// ownerEmail is the verification address of the caller's restaurant.
func (s *Service) ownerEmail(ctx context.Context) (*auth.Actor, string, error) {
	actor, err := auth.RequireActor(ctx)
	if err != nil {
		return nil, "", err
	}
	if actor.RestaurantID == uuid.Nil {
		return nil, "", connecterr.Precondition("no restaurant to verify")
	}
	email, err := s.q.RestaurantOwnerEmail(tenant.Unscoped(ctx), pgtype.UUID{Bytes: actor.RestaurantID, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", connecterr.Precondition("this restaurant has no owner email")
	}
	if err != nil {
		return nil, "", s.internal("owner email", err)
	}
	return actor, email, nil
}

// VerifyEmail checks the newest VERIFY code of the caller's restaurant's owner
// email and marks the restaurant verified (verify_by cleared).
func (s *Service) VerifyEmail(ctx context.Context, code string) error {
	actor, email, err := s.ownerEmail(ctx)
	if err != nil {
		return err
	}
	uctx := tenant.Unscoped(ctx)
	if err := checkCode(uctx, s.q, email, PurposeVerify, code); err != nil {
		return err
	}
	tx, err := s.pool.Begin(uctx)
	if err != nil {
		return s.internal("begin", err)
	}
	defer tx.Rollback(uctx)
	q := s.q.WithTx(tx)
	if err := q.UseVerificationCodes(uctx, sqlc.UseVerificationCodesParams{Email: email, Purpose: PurposeVerify}); err != nil {
		return s.internal("use codes", err)
	}
	if err := q.MarkRestaurantEmailVerified(uctx, actor.RestaurantID); err != nil {
		return s.internal("mark verified", err)
	}
	if err := tx.Commit(uctx); err != nil {
		return s.internal("commit", err)
	}
	return nil
}

// ResendCode mails a new VERIFY code to the caller's restaurant's owner email
// (60 s gap → TOO_SOON, 5 per hour → TOO_MANY).
func (s *Service) ResendCode(ctx context.Context) error {
	actor, email, err := s.ownerEmail(ctx)
	if err != nil {
		return err
	}
	code, err := s.issueCodeTx(ctx, email, PurposeVerify)
	if err != nil {
		return err
	}
	s.sendCode(ctx, email, PurposeVerify, actor.User.Language, code)
	return nil
}

func (s *Service) issueCodeTx(ctx context.Context, email, purpose string) (string, error) {
	ctx = tenant.Unscoped(ctx)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", s.internal("begin", err)
	}
	defer tx.Rollback(ctx)
	code, err := IssueCode(ctx, s.q.WithTx(tx), email, purpose)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", s.internal("commit", err)
	}
	return code, nil
}

// RequestPasswordReset mails a RESET code when an active user has this email.
// It always succeeds from the caller's view: unknown emails and rate-limited
// requests send nothing and answer OK (no account enumeration).
func (s *Service) RequestPasswordReset(ctx context.Context, rawEmail string) error {
	email := auth.NormaliseEmail(rawEmail)
	u, err := s.q.GetUserByEmail(tenant.Unscoped(ctx), email)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !u.Active) {
		return nil
	}
	if err != nil {
		return s.internal("user by email", err)
	}
	code, err := s.issueCodeTx(ctx, email, PurposeReset)
	var cerr *connecterr.Error
	if errors.As(err, &cerr) && (cerr.Reason == restaurantv1.ErrorReason_ERROR_REASON_TOO_SOON || cerr.Reason == restaurantv1.ErrorReason_ERROR_REASON_TOO_MANY) {
		return nil
	}
	if err != nil {
		return err
	}
	s.sendCode(ctx, email, PurposeReset, u.Language, code)
	return nil
}

// ResetPassword sets a new password with a RESET code and revokes every session
// of the user. Wrong/expired code or unknown email → INVALID field "code".
func (s *Service) ResetPassword(ctx context.Context, rawEmail, code, newPassword string) error {
	email := auth.NormaliseEmail(rawEmail)
	uctx := tenant.Unscoped(ctx)
	if err := checkCode(uctx, s.q, email, PurposeReset, code); err != nil {
		return err
	}
	u, err := s.q.GetUserByEmail(uctx, email)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !u.Active) {
		return connecterr.Invalid("code", "wrong or expired code")
	}
	if err != nil {
		return s.internal("user by email", err)
	}
	hash, err := auth.HashSecret(newPassword)
	if err != nil {
		return s.internal("hash password", err)
	}
	tx, err := s.pool.Begin(uctx)
	if err != nil {
		return s.internal("begin", err)
	}
	defer tx.Rollback(uctx)
	q := s.q.WithTx(tx)
	if err := q.UseVerificationCodes(uctx, sqlc.UseVerificationCodesParams{Email: email, Purpose: PurposeReset}); err != nil {
		return s.internal("use codes", err)
	}
	if err := q.SetUserPassword(uctx, sqlc.SetUserPasswordParams{ID: u.ID, PasswordHash: pgtype.Text{String: hash, Valid: true}}); err != nil {
		return s.internal("set password", err)
	}
	if err := q.RevokeUserSessions(uctx, u.ID); err != nil {
		return s.internal("revoke sessions", err)
	}
	if err := tx.Commit(uctx); err != nil {
		return s.internal("commit", err)
	}
	return nil
}

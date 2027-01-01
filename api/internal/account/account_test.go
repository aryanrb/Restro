package account_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/account"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/config"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbtest"
	"github.com/oneaccord/restro/api/internal/googleauth"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// fakeMail records sent mail.
type fakeMail struct {
	mu   sync.Mutex
	sent []sentMail
}

type sentMail struct{ to, subject, body string }

func (m *fakeMail) Send(_ context.Context, to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, sentMail{to, subject, body})
	return nil
}

var codeRe = regexp.MustCompile(`\b[0-9]{6}\b`)

// lastCode is the code in the last mail sent to email ("" if none).
func (m *fakeMail) lastCode(email string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.sent) - 1; i >= 0; i-- {
		if m.sent[i].to == email {
			return codeRe.FindString(m.sent[i].body)
		}
	}
	return ""
}

func (m *fakeMail) count(email string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, s := range m.sent {
		if s.to == email {
			n++
		}
	}
	return n
}

type fakeGoogle struct{ id googleauth.Identity }

func (g fakeGoogle) Verify(context.Context, string) (googleauth.Identity, error) { return g.id, nil }

type env struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
	auth *auth.Service
	mail *fakeMail
	h    *account.Handler
}

func newEnv(t *testing.T, cfg *config.Config, google googleauth.Verifier) *env {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run account integration tests")
	}
	ctx := context.Background()
	pool, err := db.New(ctx, url)
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	if err := db.RunMigrations(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(pool.Close)
	if cfg == nil {
		cfg = &config.Config{SignupEnabled: true}
	}
	authSvc := auth.NewService(pool, zap.NewNop())
	m := &fakeMail{}
	q := sqlc.New(pool)
	svc := account.New(pool, q, authSvc, m, google, cfg, zap.NewNop())
	return &env{pool: pool, q: q, auth: authSvc, mail: m, h: account.NewHandler(svc, false, false)}
}

func uniq() string { return fmt.Sprintf("%d%04d", time.Now().UnixNano()%1e9, rand.IntN(10000)) }

func mobile() string { return fmt.Sprintf("98%08d", rand.IntN(1e8)) }

func signupReq(email, mob string) *restaurantv1.SignupRequest {
	return &restaurantv1.SignupRequest{
		Name: "Ram", RestaurantName: "Momo House " + uniq(), Email: email, Mobile: mob,
		Password: "secret123", Language: restaurantv1.Language_LANGUAGE_EN,
	}
}

func cookie(t *testing.T, h http.Header, name string) string {
	t.Helper()
	for _, c := range (&http.Response{Header: h}).Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	t.Fatalf("cookie %s not set (%v)", name, h.Values("Set-Cookie"))
	return ""
}

func reason(err error) restaurantv1.ErrorReason {
	var ce *connecterr.Error
	if errors.As(err, &ce) {
		return ce.Reason
	}
	return restaurantv1.ErrorReason_ERROR_REASON_UNSPECIFIED
}

func wantReason(t *testing.T, err error, want restaurantv1.ErrorReason, field string) {
	t.Helper()
	var ce *connecterr.Error
	if !errors.As(err, &ce) || ce.Reason != want || (field != "" && ce.Field != field) {
		t.Fatalf("err = %v, want %s (field %q)", err, want, field)
	}
}

func wantCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	var ce *connecterr.Error
	if !errors.As(err, &ce) || ce.Code != want {
		t.Fatalf("err = %v, want code %s", err, want)
	}
}

// signup signs up and returns the session token and the owner's context (as the
// auth interceptor would build it).
func (e *env) signup(t *testing.T, email, mob string) (string, context.Context, *restaurantv1.Session) {
	t.Helper()
	resp, err := e.h.Signup(context.Background(), connect.NewRequest(signupReq(email, mob)))
	if err != nil {
		t.Fatalf("Signup: %v", err)
	}
	tok := cookie(t, resp.Header(), "rm_session")
	return tok, e.ownerCtx(t, tok), resp.Msg.GetSession()
}

func (e *env) ownerCtx(t *testing.T, tok string) context.Context {
	t.Helper()
	a := e.auth.ResolveActor(context.Background(), tok, "")
	if !a.LoggedIn() {
		t.Fatal("session token does not resolve to a logged-in user")
	}
	return auth.Scope(auth.WithActor(context.Background(), a), a)
}

func (e *env) restaurant(t *testing.T, sess *restaurantv1.Session) sqlc.Restaurant {
	t.Helper()
	r, err := e.q.GetRestaurant(tenant.Unscoped(context.Background()), mustUUID(t, sess.GetRestaurantId()))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSignupCreatesTrialRestaurant(t *testing.T) {
	e := newEnv(t, nil, nil)
	email := "owner" + uniq() + "@example.com"
	req := signupReq(email, mobile())
	resp, err := e.h.Signup(context.Background(), connect.NewRequest(req))
	if err != nil {
		t.Fatalf("Signup: %v", err)
	}
	sess := resp.Msg.GetSession()
	if sess.GetRestaurantName() != req.RestaurantName || sess.GetUser().GetRole() != restaurantv1.Role_ROLE_OWNER {
		t.Fatalf("session = %+v", sess)
	}
	if !sess.GetDevice().GetShared() || sess.GetDevice().GetLabel() != "Owner's device" {
		t.Fatalf("device = %+v", sess.GetDevice())
	}
	devTok := cookie(t, resp.Header(), "rm_device")
	tok := cookie(t, resp.Header(), "rm_session")
	a := e.auth.ResolveActor(context.Background(), tok, devTok)
	if !a.LoggedIn() || a.Device == nil || a.Restaurant == nil || a.Restaurant.Name != req.RestaurantName {
		t.Fatalf("actor = %+v", a)
	}
	r := e.restaurant(t, sess)
	if d := time.Until(r.TrialEndsAt); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("trial ends in %v, want ~30 days", d)
	}
	if r.EmailVerified || !r.VerifyBy.Valid {
		t.Fatalf("verified=%v verifyBy=%v, want unverified with verify_by", r.EmailVerified, r.VerifyBy)
	}
	if d := time.Until(r.VerifyBy.Time); d < 71*time.Hour || d > 73*time.Hour {
		t.Fatalf("verify_by in %v, want ~3 days", d)
	}
	u, err := e.q.GetUserByEmail(tenant.Unscoped(context.Background()), email)
	if err != nil || u.Role != auth.RoleOwner {
		t.Fatalf("owner by email: %+v %v", u, err)
	}
	if e.mail.lastCode(email) == "" {
		t.Fatal("no verification code mailed")
	}
}

func TestSignupEmailNormalised(t *testing.T) {
	e := newEnv(t, nil, nil)
	id := uniq()
	raw := " Owner" + id + "@Example.COM "
	lower := "owner" + id + "@example.com"
	e.signup(t, raw, mobile())
	if _, err := e.q.GetUserByEmail(tenant.Unscoped(context.Background()), lower); err != nil {
		t.Fatalf("stored email not normalised: %v", err)
	}
	if _, _, err := e.auth.PasswordLogin(context.Background(), lower, "secret123"); err != nil {
		t.Fatalf("login with lowercase email: %v", err)
	}
	for _, spelling := range []string{raw, lower} {
		_, err := e.h.Signup(context.Background(), connect.NewRequest(signupReq(spelling, mobile())))
		wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_ALREADY_USED_TRIAL, "email")
	}
}

func TestSignupMobileOncePer12Months(t *testing.T) {
	e := newEnv(t, nil, nil)
	mob := mobile()
	e.signup(t, "a"+uniq()+"@example.com", mob)
	_, err := e.h.Signup(context.Background(), connect.NewRequest(signupReq("b"+uniq()+"@example.com", mob)))
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_ALREADY_USED_TRIAL, "mobile")
	dbtest.MustExec(t, "UPDATE trial_claims SET claimed_at = now() - interval '13 months' WHERE kind = 'MOBILE' AND value = $1", mob)
	e.signup(t, "c"+uniq()+"@example.com", mob)
}

func TestVerifyEmail(t *testing.T) {
	e := newEnv(t, nil, nil)
	email := "v" + uniq() + "@example.com"
	_, ctx, sess := e.signup(t, email, mobile())
	code := e.mail.lastCode(email)
	wrong := fmt.Sprintf("%06d", (mustAtoi(code)+1)%1e6)

	_, err := e.h.VerifyEmail(ctx, connect.NewRequest(&restaurantv1.VerifyEmailRequest{Code: wrong}))
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_INVALID, "code")

	// Right code → verified, verify_by cleared.
	if _, err := e.h.VerifyEmail(ctx, connect.NewRequest(&restaurantv1.VerifyEmailRequest{Code: code})); err != nil {
		t.Fatalf("VerifyEmail: %v", err)
	}
	if r := e.restaurant(t, sess); !r.EmailVerified || r.VerifyBy.Valid {
		t.Fatalf("verified=%v verifyBy=%v", r.EmailVerified, r.VerifyBy)
	}

	// 5 wrong → TOO_MANY, even for the right code afterwards.
	email2 := "v" + uniq() + "@example.com"
	_, ctx2, _ := e.signup(t, email2, mobile())
	code2 := e.mail.lastCode(email2)
	wrong2 := fmt.Sprintf("%06d", (mustAtoi(code2)+1)%1e6)
	for i := 1; i <= 5; i++ {
		_, err := e.h.VerifyEmail(ctx2, connect.NewRequest(&restaurantv1.VerifyEmailRequest{Code: wrong2}))
		want := restaurantv1.ErrorReason_ERROR_REASON_INVALID
		if i == 5 {
			want = restaurantv1.ErrorReason_ERROR_REASON_TOO_MANY
		}
		if reason(err) != want {
			t.Fatalf("wrong attempt %d: %v, want %s", i, err, want)
		}
	}
	_, err = e.h.VerifyEmail(ctx2, connect.NewRequest(&restaurantv1.VerifyEmailRequest{Code: code2}))
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_TOO_MANY, "")

	// Expired code → INVALID.
	email3 := "v" + uniq() + "@example.com"
	_, ctx3, _ := e.signup(t, email3, mobile())
	dbtest.MustExec(t, "UPDATE verification_codes SET expires_at = now() - interval '1 second' WHERE email = $1", email3)
	_, err = e.h.VerifyEmail(ctx3, connect.NewRequest(&restaurantv1.VerifyEmailRequest{Code: e.mail.lastCode(email3)}))
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_INVALID, "code")
}

func TestResendCodeLimits(t *testing.T) {
	e := newEnv(t, nil, nil)
	email := "r" + uniq() + "@example.com"
	_, ctx, _ := e.signup(t, email, mobile())
	_, err := e.h.ResendCode(ctx, connect.NewRequest(&restaurantv1.ResendCodeRequest{}))
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_TOO_SOON, "")

	age := func() {
		dbtest.MustExec(t, "UPDATE verification_codes SET created_at = created_at - interval '61 seconds' WHERE email = $1", email)
	}
	for i := 2; i <= 5; i++ { // the signup code was #1
		age()
		if _, err := e.h.ResendCode(ctx, connect.NewRequest(&restaurantv1.ResendCodeRequest{})); err != nil {
			t.Fatalf("resend #%d: %v", i, err)
		}
	}
	if n := e.mail.count(email); n != 5 {
		t.Fatalf("mails = %d, want 5", n)
	}
	age()
	_, err = e.h.ResendCode(ctx, connect.NewRequest(&restaurantv1.ResendCodeRequest{}))
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_TOO_MANY, "")
}

func TestPasswordResetNoEnumeration(t *testing.T) {
	e := newEnv(t, nil, nil)
	unknown := "nobody" + uniq() + "@example.com"
	if _, err := e.h.RequestPasswordReset(context.Background(), connect.NewRequest(&restaurantv1.RequestPasswordResetRequest{Email: unknown})); err != nil {
		t.Fatalf("unknown email: %v", err)
	}
	if e.mail.count(unknown) != 0 {
		t.Fatal("mail sent to an unknown email")
	}

	email := "p" + uniq() + "@example.com"
	tok, _, _ := e.signup(t, email, mobile())
	if _, err := e.h.RequestPasswordReset(context.Background(), connect.NewRequest(&restaurantv1.RequestPasswordResetRequest{Email: " " + strings.ToUpper(email)})); err != nil {
		t.Fatalf("RequestPasswordReset: %v", err)
	}
	if n := e.mail.count(email); n != 2 { // verify + reset
		t.Fatalf("mails = %d, want 2", n)
	}
	code := e.mail.lastCode(email)
	// A second request within 60 s is silently not sent.
	if _, err := e.h.RequestPasswordReset(context.Background(), connect.NewRequest(&restaurantv1.RequestPasswordResetRequest{Email: email})); err != nil {
		t.Fatalf("rate-limited reset must still succeed: %v", err)
	}
	if n := e.mail.count(email); n != 2 {
		t.Fatalf("mails = %d, want 2 (rate limited)", n)
	}

	if _, err := e.h.ResetPassword(context.Background(), connect.NewRequest(&restaurantv1.ResetPasswordRequest{Email: email, Code: code, NewPassword: "newsecret9"})); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if _, _, err := e.auth.PasswordLogin(context.Background(), email, "newsecret9"); err != nil {
		t.Fatalf("new password: %v", err)
	}
	if _, _, err := e.auth.PasswordLogin(context.Background(), email, "secret123"); err == nil {
		t.Fatal("old password still works")
	}
	if e.auth.ResolveActor(context.Background(), tok, "").LoggedIn() {
		t.Fatal("old session not revoked")
	}
	// The code is used up.
	_, err := e.h.ResetPassword(context.Background(), connect.NewRequest(&restaurantv1.ResetPasswordRequest{Email: email, Code: code, NewPassword: "another99"}))
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_INVALID, "code")
}

func TestGoogleDisabledWithoutClientID(t *testing.T) {
	e := newEnv(t, nil, nil)
	_, err := e.h.GoogleSignup(context.Background(), connect.NewRequest(&restaurantv1.GoogleSignupRequest{
		IdToken: "x", RestaurantName: "R", Mobile: mobile(), Language: restaurantv1.Language_LANGUAGE_EN}))
	wantCode(t, err, connect.CodeFailedPrecondition)
	_, err = e.h.GoogleLogin(context.Background(), connect.NewRequest(&restaurantv1.GoogleLoginRequest{IdToken: "x"}))
	wantCode(t, err, connect.CodeFailedPrecondition)
}

func TestGoogleSignupWithFakeVerifier(t *testing.T) {
	sub := "google-" + uniq()
	email := "g" + uniq() + "@gmail.com"
	e := newEnv(t, nil, fakeGoogle{googleauth.Identity{Sub: sub, Email: strings.ToUpper(email), Name: "Sita"}})
	resp, err := e.h.GoogleSignup(context.Background(), connect.NewRequest(&restaurantv1.GoogleSignupRequest{
		IdToken: "tok", RestaurantName: "Sita's Kitchen " + uniq(), Mobile: mobile(), Language: restaurantv1.Language_LANGUAGE_NE}))
	if err != nil {
		t.Fatalf("GoogleSignup: %v", err)
	}
	cookie(t, resp.Header(), "rm_session")
	cookie(t, resp.Header(), "rm_device")
	r := e.restaurant(t, resp.Msg.GetSession())
	if !r.EmailVerified || r.VerifyBy.Valid {
		t.Fatalf("verified=%v verifyBy=%v, want verified", r.EmailVerified, r.VerifyBy)
	}
	if e.mail.count(email) != 0 {
		t.Fatal("verification code mailed for a Google signup")
	}
	var n int
	if err := dbtest.Admin().QueryRow(context.Background(),
		"SELECT count(*) FROM trial_claims WHERE kind = 'GOOGLE' AND value = $1 AND restaurant_id = $2", sub, r.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("GOOGLE claims = %d (%v), want 1", n, err)
	}
	// GoogleLogin with the same account logs the owner in.
	lresp, err := e.h.GoogleLogin(context.Background(), connect.NewRequest(&restaurantv1.GoogleLoginRequest{IdToken: "tok"}))
	if err != nil {
		t.Fatalf("GoogleLogin: %v", err)
	}
	if lresp.Msg.GetSession().GetRestaurantId() != r.ID.String() {
		t.Fatalf("login restaurant = %s, want %s", lresp.Msg.GetSession().GetRestaurantId(), r.ID)
	}
	e.ownerCtx(t, cookie(t, lresp.Header(), "rm_session"))
	// A second Google signup with the same account → ALREADY_USED_TRIAL.
	_, err = e.h.GoogleSignup(context.Background(), connect.NewRequest(&restaurantv1.GoogleSignupRequest{
		IdToken: "tok", RestaurantName: "Again", Mobile: mobile(), Language: restaurantv1.Language_LANGUAGE_EN}))
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_ALREADY_USED_TRIAL, "")
}

func TestSignupDisabled(t *testing.T) {
	e := newEnv(t, &config.Config{SignupEnabled: false}, nil)
	_, err := e.h.Signup(context.Background(), connect.NewRequest(signupReq("d"+uniq()+"@example.com", mobile())))
	wantCode(t, err, connect.CodeFailedPrecondition)
}

func mustAtoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Parallel wrong guesses must not get more than the allowed attempts checked:
// at most 4 come back INVALID, the rest TOO_MANY, and then even the right code
// is refused.
func TestParallelGuessesCannotPassTheLimit(t *testing.T) {
	e := newEnv(t, nil, nil)
	email := "g" + uniq() + "@example.com"
	e.signup(t, email, mobile())
	if _, err := e.h.RequestPasswordReset(context.Background(), connect.NewRequest(&restaurantv1.RequestPasswordResetRequest{Email: email})); err != nil {
		t.Fatalf("RequestPasswordReset: %v", err)
	}
	code := e.mail.lastCode(email)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	var (
		mu      sync.Mutex
		invalid int
		wg      sync.WaitGroup
	)
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.h.ResetPassword(context.Background(), connect.NewRequest(&restaurantv1.ResetPasswordRequest{Email: email, Code: wrong, NewPassword: "guessed99"}))
			if reason(err) == restaurantv1.ErrorReason_ERROR_REASON_INVALID {
				mu.Lock()
				invalid++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if invalid > 4 {
		t.Fatalf("%d parallel guesses were checked (want at most 4 INVALID)", invalid)
	}
	_, err := e.h.ResetPassword(context.Background(), connect.NewRequest(&restaurantv1.ResetPasswordRequest{Email: email, Code: code, NewPassword: "right9999"}))
	wantReason(t, err, restaurantv1.ErrorReason_ERROR_REASON_TOO_MANY, "")
}

// Signup is public: one address gets 5 signups an hour, then RATE_LIMITED.
func TestSignupRateLimitedPerClient(t *testing.T) {
	e := newEnv(t, nil, nil)
	try := func() error {
		req := connect.NewRequest(signupReq("rl"+uniq()+"@example.com", mobile()))
		req.Header().Set("X-Forwarded-For", "203.0.113.7")
		_, err := e.h.Signup(context.Background(), req)
		return err
	}
	for i := range 5 {
		if err := try(); err != nil {
			t.Fatalf("signup %d: %v", i+1, err)
		}
	}
	wantReason(t, try(), restaurantv1.ErrorReason_ERROR_REASON_RATE_LIMITED, "")
}

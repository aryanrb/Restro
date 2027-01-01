package account

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
)

const (
	codeTTLSecs    = 30 * 60 // mock's CODE_TTL_MS
	resendGapSecs  = 60
	codesPerHour   = 5
	maxCodeAttempt = 5
)

// TooSoon / TooMany are the rate-limit errors for codes.
func TooSoon() *connecterr.Error {
	return connecterr.New(connect.CodeResourceExhausted, restaurantv1.ErrorReason_ERROR_REASON_TOO_SOON, "wait a minute before asking for another code")
}

func TooMany() *connecterr.Error {
	return connecterr.New(connect.CodeResourceExhausted, restaurantv1.ErrorReason_ERROR_REASON_TOO_MANY, "too many codes or attempts; try again later")
}

// IssueCode creates a new 6-digit code for (email, purpose) on q (which should be
// bound to a transaction, so the advisory lock serialises concurrent issues) and
// returns it for mailing. At most one code per 60 s (TOO_SOON) and 5 per hour
// (TOO_MANY). Only the newest code is valid. email must be normalised.
func IssueCode(ctx context.Context, q *sqlc.Queries, email, purpose string) (string, error) {
	if err := q.LockAccountKey(ctx, "code:"+purpose+":"+email); err != nil {
		return "", connecterr.Internal(fmt.Errorf("lock code key: %w", err))
	}
	st, err := q.CodeSendStats(ctx, sqlc.CodeSendStatsParams{Email: email, Purpose: purpose})
	if err != nil {
		return "", connecterr.Internal(fmt.Errorf("code stats: %w", err))
	}
	if st.LastHour >= codesPerHour {
		return "", TooMany()
	}
	if st.SecsSinceLast >= 0 && st.SecsSinceLast < resendGapSecs {
		return "", TooSoon()
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", connecterr.Internal(err)
	}
	code := fmt.Sprintf("%06d", n.Int64())
	hash, err := auth.HashSecret(code)
	if err != nil {
		return "", connecterr.Internal(err)
	}
	if _, err := q.InsertVerificationCode(ctx, sqlc.InsertVerificationCodeParams{
		Email: email, Purpose: purpose, CodeHash: hash, TtlSecs: codeTTLSecs,
	}); err != nil {
		return "", connecterr.Internal(fmt.Errorf("insert code: %w", err))
	}
	return code, nil
}

// checkCode checks code against the newest live code of (email, purpose). The
// attempt is counted (committed) before the comparison. Wrong, missing or
// expired → INVALID field "code"; the 5th wrong attempt and every attempt after
// it → TOO_MANY until a new code is issued. It does not consume the code.
func checkCode(ctx context.Context, q *sqlc.Queries, email, purpose, code string) error {
	latest, err := q.LatestVerificationCode(ctx, sqlc.LatestVerificationCodeParams{Email: email, Purpose: purpose})
	if errors.Is(err, pgx.ErrNoRows) {
		return connecterr.Invalid("code", "wrong or expired code")
	}
	if err != nil {
		return connecterr.Internal(fmt.Errorf("latest code: %w", err))
	}
	if latest.Attempts >= maxCodeAttempt {
		return TooMany()
	}
	counted, err := q.CountCodeAttempt(ctx, latest.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return connecterr.Invalid("code", "wrong or expired code")
	}
	if err != nil {
		return connecterr.Internal(fmt.Errorf("count attempt: %w", err))
	}
	// The counter is the gate: parallel guesses that all read the code before any
	// was counted each get their own count here, and only the first
	// maxCodeAttempt are compared at all (a right guess past the limit fails too).
	if counted.Attempts > maxCodeAttempt {
		return TooMany()
	}
	ok, err := auth.VerifySecret(code, counted.CodeHash)
	if err != nil {
		return connecterr.Internal(err)
	}
	if ok {
		return nil
	}
	if counted.Attempts >= maxCodeAttempt {
		return TooMany()
	}
	return connecterr.Invalid("code", "wrong or expired code")
}

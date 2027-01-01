-- Signup, verification codes and trial claims (AccountService).
-- verification_codes and trial_claims are global (no row-level security); the
-- account service reaches them unscoped or inside the signup transaction.

-- name: LatestVerificationCode :one
-- The newest code for (email, purpose): only it is valid.
SELECT * FROM verification_codes WHERE email = $1 AND purpose = $2 ORDER BY created_at DESC LIMIT 1;

-- name: LockAccountKey :exec
-- Serialises signups / code issues on one email or mobile until the tx ends.
SELECT pg_advisory_xact_lock(hashtext(sqlc.arg(key)::text));

-- name: CodeSendStats :one
-- How many codes went to (email, purpose) in the last hour, and how many seconds
-- ago the newest was sent (-1 when none ever).
SELECT
    count(*) FILTER (WHERE created_at > now() - interval '1 hour')::int AS last_hour,
    COALESCE(EXTRACT(EPOCH FROM now() - max(created_at)), -1)::float8 AS secs_since_last
FROM verification_codes
WHERE email = $1 AND purpose = $2;

-- name: InsertVerificationCode :one
INSERT INTO verification_codes (email, purpose, code_hash, expires_at)
VALUES ($1, $2, $3, now() + make_interval(secs => sqlc.arg(ttl_secs)::float8))
RETURNING *;

-- name: CountCodeAttempt :one
-- Counts one attempt against a live code before it is checked; the caller
-- refuses to compare once the returned count is past the limit, so parallel
-- guesses cannot slip under it. No row when the code is used/expired.
UPDATE verification_codes
SET attempts = attempts + 1
WHERE id = $1 AND used_at IS NULL AND expires_at > now()
RETURNING *;

-- name: UseVerificationCodes :exec
-- A successful check consumes every code of (email, purpose).
UPDATE verification_codes SET used_at = now() WHERE email = $1 AND purpose = $2 AND used_at IS NULL;

-- name: TrialClaimExists :one
-- Whether (kind, value) started a trial after sqlc.arg(since).
SELECT EXISTS (
    SELECT 1 FROM trial_claims WHERE kind = $1 AND value = $2 AND claimed_at > sqlc.arg(since)::timestamptz
);

-- name: InsertTrialClaim :exec
INSERT INTO trial_claims (kind, value, restaurant_id) VALUES ($1, $2, $3);

-- name: RestaurantOwnerEmail :one
-- The login email of a restaurant's (first) owner: verification codes go there.
SELECT email::text FROM users
WHERE restaurant_id = $1 AND role = 'OWNER' AND email IS NOT NULL
ORDER BY created_at LIMIT 1;

-- name: MarkRestaurantEmailVerified :exec
UPDATE restaurants SET email_verified = true, verify_by = NULL WHERE id = $1;

-- name: SetUserPassword :exec
UPDATE users SET password_hash = $2, updated_at = now() WHERE id = $1;

-- name: RevokeUserSessions :exec
UPDATE sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL;

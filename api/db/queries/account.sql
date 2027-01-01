-- Signup, verification codes and trial claims (AccountService). Filled in by Task 6.

-- name: LatestVerificationCode :one
SELECT * FROM verification_codes WHERE email = $1 AND purpose = $2 ORDER BY created_at DESC LIMIT 1;

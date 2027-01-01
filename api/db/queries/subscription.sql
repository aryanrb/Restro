-- Subscription and payment reports (SubscriptionService). The restaurant row
-- itself is read with tenancy.sql's GetRestaurant. Every query names its
-- restaurant explicitly (RLS is defence in depth: the console calls these
-- unscoped, where RLS filters nothing).

-- name: GetPendingPaymentReport :one
-- The restaurant's pending payment report (at most one), without the image.
SELECT id, restaurant_id, amount_npr, method, reference, reported_at, status, reason
FROM payment_reports
WHERE restaurant_id = $1 AND status = 'PENDING'
ORDER BY reported_at DESC
LIMIT 1;

-- name: LockRestaurant :one
-- Serialises payment reports of one restaurant (one PENDING report at a time).
SELECT id FROM restaurants WHERE id = $1 FOR UPDATE;

-- name: CreatePaymentReport :one
INSERT INTO payment_reports (restaurant_id, amount_npr, method, reference, image)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, restaurant_id, amount_npr, method, reference, reported_at, status, reason;

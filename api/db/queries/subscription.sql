-- Subscription and payment reports (SubscriptionService). Filled in by Task 5.

-- name: GetPendingPaymentReport :one
-- The restaurant's pending payment report (at most one), if any.
SELECT * FROM payment_reports WHERE status = 'PENDING' ORDER BY reported_at DESC LIMIT 1;

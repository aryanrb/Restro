-- Customer ratings (feedback.proto). Rating links are global tokens: the public
-- lookup runs unscoped to learn the bill's restaurant, then everything else acts
-- for that restaurant.

-- name: FeedbackInvoiceByToken :one
SELECT id, restaurant_id, place, seller_name_en, seller_name_ne
FROM invoices
WHERE feedback_token = $1 AND status = 'ISSUED';

-- name: RatingExistsForInvoice :one
SELECT EXISTS (SELECT 1 FROM ratings WHERE invoice_id = $1)::boolean;

-- One rating per bill: a second insert for the same invoice inserts nothing.
-- name: CreateRating :execrows
INSERT INTO ratings (invoice_id, food, service, speed, comment, phone, language)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (invoice_id) DO NOTHING;

-- Newest first, within [from, to]; waiter = the order's waiter, else who issued the bill.
-- name: ListRatingsBetween :many
SELECT r.id, r.invoice_id, r.food, r.service, r.speed, r.comment, r.phone, r.language, r.created_at,
       inv.display_number, inv.mode, inv.fiscal_year, inv.number, inv.place,
       COALESCE(NULLIF(w.name, ''), inv.issued_by_name)::text AS waiter_name,
       c.id AS customer_id
FROM ratings r
JOIN invoices inv ON inv.id = r.invoice_id
LEFT JOIN orders o ON o.id = inv.order_id
LEFT JOIN users w ON w.id = o.waiter_user_id
LEFT JOIN customers c ON r.phone <> '' AND c.phone = r.phone AND c.restaurant_id = r.restaurant_id
WHERE r.restaurant_id = app_restaurant_id()
  AND r.created_at >= @from_at AND r.created_at <= @to_at
ORDER BY r.created_at DESC, r.id DESC;

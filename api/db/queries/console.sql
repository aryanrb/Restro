-- Restro operator console (ConsoleService). Every query here runs unscoped
-- (tenant.Unscoped) or inside a transaction scoped to the affected restaurant.

-- name: ListRestaurantNotes :many
SELECT * FROM restaurant_notes WHERE restaurant_id = $1 ORDER BY at;

-- name: ConsoleListRestaurants :many
-- Every restaurant matching filter (ILIKE pattern over name, owner email and
-- mobile; '' = all), with its owner's email, billing mode, how many setup
-- checklist steps are done (spec 5.2) and whether another restaurant has the
-- same non-empty PAN.
WITH r AS (
    SELECT r.*,
           COALESCE((SELECT u.email FROM users u
                     WHERE u.restaurant_id = r.id AND u.role = 'OWNER' AND u.email IS NOT NULL
                     ORDER BY u.created_at, u.id LIMIT 1), '')::text AS owner_email
    FROM restaurants r
)
SELECT r.*,
       COALESCE(s.billing_mode, 'ESTIMATE')::text AS billing_mode,
       (btrim(COALESCE(s.pan_number, '')) <> '' AND EXISTS (
           SELECT 1 FROM settings o
           WHERE o.restaurant_id <> r.id AND btrim(o.pan_number) = btrim(s.pan_number)
       ))::bool AS duplicate_pan,
       (
           (COALESCE(btrim(s.name_en) <> '' AND btrim(s.address) <> '' AND btrim(s.phone) <> ''
                     AND (btrim(s.pan_number) <> '' OR r.no_pan), false))::int
         + ((SELECT count(*) FROM menu_items m WHERE m.restaurant_id = r.id AND m.active) >= 5)::int
         + (EXISTS (SELECT 1 FROM dining_tables t WHERE t.restaurant_id = r.id))::int
         + (EXISTS (SELECT 1 FROM users u WHERE u.restaurant_id = r.id AND u.active
                    AND u.role <> 'OWNER' AND COALESCE(u.pin_hash, '') <> ''))::int
         + r.printer_tested::int
         + (COALESCE(btrim(s.qr_fonepay_url) <> '' OR btrim(s.qr_other_url) <> '', false) OR r.cash_only)::int
         + (EXISTS (SELECT 1 FROM invoices i WHERE i.restaurant_id = r.id AND i.status = 'ISSUED'))::int
       )::int AS checklist_done
FROM r
LEFT JOIN settings s ON s.restaurant_id = r.id
WHERE sqlc.arg(filter)::text = ''
   OR r.name ILIKE sqlc.arg(filter)::text
   OR r.owner_email ILIKE sqlc.arg(filter)::text
   OR r.mobile ILIKE sqlc.arg(filter)::text
ORDER BY r.created_at DESC, r.id;

-- name: ConsoleListNotes :many
-- The notes of the given restaurants, oldest first.
SELECT * FROM restaurant_notes WHERE restaurant_id = ANY(sqlc.arg(restaurant_ids)::uuid[]) ORDER BY at, id;

-- name: ConsoleListPaymentReports :many
-- Every payment report, newest first (the screenshot is not listed).
SELECT id, restaurant_id, amount_npr, method, reference, reported_at, status, reason, decided_by, decided_at
FROM payment_reports ORDER BY reported_at DESC, id;

-- name: ConsoleGetPaymentReportForUpdate :one
SELECT id, restaurant_id, amount_npr, method, reference, reported_at, status, reason, decided_by, decided_at
FROM payment_reports WHERE id = $1 FOR UPDATE;

-- name: ConsoleDecidePaymentReport :exec
UPDATE payment_reports
SET status = sqlc.arg(status), reason = sqlc.arg(reason), decided_by = sqlc.arg(decided_by), decided_at = now()
WHERE id = sqlc.arg(id);

-- name: ConsoleGetRestaurantForUpdate :one
SELECT * FROM restaurants WHERE id = $1 FOR UPDATE;

-- name: ConsoleSetPaidUntil :one
-- A confirmed payment: paid until the given time and no longer paused.
UPDATE restaurants SET paid_until = sqlc.arg(paid_until), paused = false WHERE id = sqlc.arg(id) RETURNING *;

-- name: ConsoleSetTrialEndsAt :one
UPDATE restaurants SET trial_ends_at = sqlc.arg(trial_ends_at) WHERE id = sqlc.arg(id) RETURNING *;

-- name: ConsoleSetPaused :one
UPDATE restaurants SET paused = sqlc.arg(paused) WHERE id = sqlc.arg(id) RETURNING *;

-- name: ConsoleSetFounding :one
UPDATE restaurants SET founding = sqlc.arg(founding) WHERE id = sqlc.arg(id) RETURNING *;

-- name: ConsoleGetBillingMode :one
SELECT billing_mode FROM settings WHERE restaurant_id = $1;

-- name: ConsoleSetBillingMode :exec
-- The operator's switch between ESTIMATE and TAX_INVOICE (spec 5.8). Bumps the
-- settings version so an open settings form reloads.
UPDATE settings SET billing_mode = sqlc.arg(billing_mode), version = version + 1, updated_at = now()
WHERE restaurant_id = sqlc.arg(restaurant_id);

-- name: ConsoleAddNote :one
INSERT INTO restaurant_notes (restaurant_id, by_name, text) VALUES ($1, $2, $3) RETURNING *;

-- name: ConsoleOwnerEmail :one
-- The restaurant's first owner with a login email.
SELECT email::text FROM users
WHERE restaurant_id = $1 AND role = 'OWNER' AND active AND email IS NOT NULL
ORDER BY created_at, id LIMIT 1;

-- name: CountOperators :one
SELECT count(*) FROM users WHERE role = 'OPERATOR';

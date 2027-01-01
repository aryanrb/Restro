-- Organisation / restaurant hierarchy and staff memberships (multi-tenancy).
-- Ported from Aryan's Stage 4 chunk 1 (backend-alignment @ 2793a3a).

-- name: FirstRestaurant :one
-- The oldest restaurant: the pre-existing deployment folded in by migration 021.
SELECT * FROM restaurants ORDER BY created_at, id LIMIT 1;

-- name: GetRestaurant :one
SELECT * FROM restaurants WHERE id = $1;

-- name: CreateOrganisation :one
INSERT INTO organisations (name) VALUES ($1) RETURNING *;

-- name: CreateRestaurant :one
INSERT INTO restaurants (organisation_id, name, trial_ends_at, email_verified, verify_by, mobile)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: ListRestaurantsForUser :many
-- Restaurants a user may work at, via their memberships.
SELECT r.* FROM restaurants r
JOIN restaurant_staff rs ON rs.restaurant_id = r.id
WHERE rs.user_id = $1
ORDER BY r.name;

-- name: GetStaffGrant :one
SELECT * FROM restaurant_staff WHERE user_id = $1 AND restaurant_id = $2;

-- name: UpsertStaffGrant :exec
INSERT INTO restaurant_staff (user_id, restaurant_id, role)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, restaurant_id) DO UPDATE SET role = EXCLUDED.role;

-- name: ListRestaurantIDs :many
-- Every restaurant, for background jobs that run once per restaurant.
SELECT id FROM restaurants ORDER BY created_at, id;

-- name: SetRestaurantScope :exec
-- Acts for a restaurant (and only it: no longer unscoped) until the end of the
-- current transaction.
SELECT set_config('app.restaurant_id', sqlc.arg(restaurant_id)::text, true), set_config('app.bypass', '', true);

-- name: SeedRestaurantRows :exec
-- The per-restaurant singleton and counter rows of a new restaurant. Runs inside
-- the creating transaction, after SetRestaurantScope (restaurant_id defaults from it).
WITH s AS (
    INSERT INTO settings (name_en, billing_mode) VALUES (sqlc.arg(name)::text, 'ESTIMATE')
), a AS (
    INSERT INTO alert_config DEFAULT VALUES
), an AS (
    INSERT INTO analytics_settings DEFAULT VALUES
), r AS (
    INSERT INTO reservation_settings DEFAULT VALUES
), l AS (
    INSERT INTO loyalty_settings DEFAULT VALUES
), c AS (
    INSERT INTO purchase_counters (kind, next_number) VALUES ('PURCHASE', 1), ('PAYMENT', 1)
)
INSERT INTO calendar_events (key, name_en, name_ne, from_date, to_date, kind, built_in, approximate)
SELECT key, name_en, name_ne, from_date, to_date, kind, true, approximate
FROM calendar_event_templates;

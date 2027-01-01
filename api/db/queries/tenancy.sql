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

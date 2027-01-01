-- Restro operator console (ConsoleService). Filled in by Task 8.

-- name: ListRestaurantNotes :many
SELECT * FROM restaurant_notes WHERE restaurant_id = $1 ORDER BY at;

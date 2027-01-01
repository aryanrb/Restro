-- name: GetSettings :one
SELECT * FROM settings WHERE restaurant_id = app_restaurant_id();

-- name: UpdateSettings :one
UPDATE settings SET
    version = version + 1,
    name_en = $2, name_ne = $3, address = $4, phone = $5, pan_number = $6,
    vat_registered = $7, prices_include_vat = $8, vat_rate_bp = $9,
    service_charge_enabled = $10, service_charge_rate_bp = $11,
    receipt_width = $12, round_total_to_rupee = $13, default_language = $14,
    kds_yellow_minutes = $15, kds_red_minutes = $16, guest_ordering = $17, hold_and_fire = $18,
    wait_no_order_min = $19, wait_no_food_min = $20, wait_no_food_factor = $21, wait_no_bill_min = $22, updated_at = now()
WHERE restaurant_id = app_restaurant_id() AND version = $1
RETURNING *;

-- Images are not part of the settings form, so they do not bump version.

-- name: SetSettingsLogo :one
UPDATE settings SET logo_url = $1, updated_at = now() WHERE restaurant_id = app_restaurant_id() RETURNING *;

-- name: SetSettingsQrFonepay :one
UPDATE settings SET qr_fonepay_url = $1, updated_at = now() WHERE restaurant_id = app_restaurant_id() RETURNING *;

-- name: SetSettingsQrOther :one
UPDATE settings SET qr_other_url = $1, updated_at = now() WHERE restaurant_id = app_restaurant_id() RETURNING *;

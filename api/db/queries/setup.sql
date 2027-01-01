-- Owner setup checklist (SetupService, spec 5.2). RLS already limits every
-- table to the request's restaurant; the restaurant_id predicates are defence in depth.

-- name: GetChecklistData :one
SELECT
    r.printer_tested,
    r.cash_only,
    r.no_pan,
    r.checklist_dismissed,
    (btrim(s.name_en) <> '' AND btrim(s.address) <> '' AND btrim(s.phone) <> '')::boolean AS has_business_details,
    (btrim(s.pan_number) <> '')::boolean AS has_pan,
    (btrim(s.qr_fonepay_url) <> '' OR btrim(s.qr_other_url) <> '')::boolean AS has_qr,
    (SELECT count(*) FROM menu_items m WHERE m.restaurant_id = r.id AND m.active)::bigint AS active_menu_items,
    EXISTS (SELECT 1 FROM dining_tables t WHERE t.restaurant_id = r.id) AS has_table,
    EXISTS (SELECT 1 FROM users u
            WHERE u.restaurant_id = r.id AND u.active AND u.role <> 'OWNER'
              AND COALESCE(u.pin_hash, '') <> '') AS has_pin_staff,
    EXISTS (SELECT 1 FROM invoices i WHERE i.restaurant_id = r.id AND i.status = 'ISSUED') AS has_issued_invoice
FROM restaurants r
JOIN settings s ON s.restaurant_id = r.id
WHERE r.id = app_restaurant_id();

-- name: MarkPrinterTested :exec
UPDATE restaurants SET printer_tested = true WHERE id = app_restaurant_id();

-- name: MarkCashOnly :exec
UPDATE restaurants SET cash_only = true WHERE id = app_restaurant_id();

-- name: MarkNoPan :exec
UPDATE restaurants SET no_pan = true WHERE id = app_restaurant_id();

-- name: DismissChecklist :exec
UPDATE restaurants SET checklist_dismissed = true WHERE id = app_restaurant_id();

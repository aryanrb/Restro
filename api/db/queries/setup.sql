-- Owner setup checklist (SetupService). Filled in by Task 7.

-- name: GetChecklistFlags :one
SELECT printer_tested, cash_only, no_pan, checklist_dismissed FROM restaurants WHERE id = app_restaurant_id();

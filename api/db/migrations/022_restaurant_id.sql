-- 022: restaurant_id on every per-restaurant table.
--
-- Every tenant row gets restaurant_id NOT NULL DEFAULT app_restaurant_id(), so the
-- existing INSERTs need no change: the column is filled from the connection's
-- app.restaurant_id setting (stamped per request from migration 023 on).
-- Existing rows belong to the oldest restaurant (the one 021 folded the
-- deployment into). Singletons keep their `id` column (so `id = 1` style code
-- still reads) but are keyed by restaurant_id; counters and per-restaurant
-- unique keys gain a restaurant_id prefix.

-- The restaurant this connection acts for. Until 023 stamps the setting on every
-- request, an unset setting falls back to the oldest restaurant; 023 replaces this
-- function and removes the fallback (unset => NULL => no rows, no inserts).
CREATE FUNCTION app_restaurant_id() RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT COALESCE(NULLIF(current_setting('app.restaurant_id', true), '')::uuid,
                    (SELECT id FROM restaurants ORDER BY created_at, id LIMIT 1))
$$;

-- Add the column to every tenant table. app_restaurant_id() is STABLE, so ADD
-- COLUMN evaluates it once (no setting here => the oldest restaurant) and stores it
-- for the existing rows without rewriting them or firing any trigger (the
-- immutability and analytics triggers stay untouched). Written out per table
-- (not a loop) so sqlc sees the columns.
ALTER TABLE alert_config ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX alert_config_restaurant_idx ON alert_config (restaurant_id);
ALTER TABLE alert_pushes ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX alert_pushes_restaurant_idx ON alert_pushes (restaurant_id);
ALTER TABLE alerts ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX alerts_restaurant_idx ON alerts (restaurant_id);
ALTER TABLE analytics_days ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX analytics_days_restaurant_idx ON analytics_days (restaurant_id);
ALTER TABLE analytics_dirty_days ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX analytics_dirty_days_restaurant_idx ON analytics_dirty_days (restaurant_id);
ALTER TABLE analytics_settings ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX analytics_settings_restaurant_idx ON analytics_settings (restaurant_id);
ALTER TABLE areas ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX areas_restaurant_idx ON areas (restaurant_id);
ALTER TABLE audit_log ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX audit_log_restaurant_idx ON audit_log (restaurant_id);
ALTER TABLE calendar_events ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX calendar_events_restaurant_idx ON calendar_events (restaurant_id);
ALTER TABLE cbms_outbox ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX cbms_outbox_restaurant_idx ON cbms_outbox (restaurant_id);
ALTER TABLE count_lists ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX count_lists_restaurant_idx ON count_lists (restaurant_id);
ALTER TABLE customers ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX customers_restaurant_idx ON customers (restaurant_id);
ALTER TABLE dining_tables ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX dining_tables_restaurant_idx ON dining_tables (restaurant_id);
ALTER TABLE guest_requests ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX guest_requests_restaurant_idx ON guest_requests (restaurant_id);
ALTER TABLE inventory_items ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX inventory_items_restaurant_idx ON inventory_items (restaurant_id);
ALTER TABLE invoice_counters ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX invoice_counters_restaurant_idx ON invoice_counters (restaurant_id);
ALTER TABLE invoice_lines ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX invoice_lines_restaurant_idx ON invoice_lines (restaurant_id);
ALTER TABLE invoice_prints ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX invoice_prints_restaurant_idx ON invoice_prints (restaurant_id);
ALTER TABLE invoices ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX invoices_restaurant_idx ON invoices (restaurant_id);
ALTER TABLE item_modifier_groups ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX item_modifier_groups_restaurant_idx ON item_modifier_groups (restaurant_id);
ALTER TABLE item_purchase_settings ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX item_purchase_settings_restaurant_idx ON item_purchase_settings (restaurant_id);
ALTER TABLE item_variants ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX item_variants_restaurant_idx ON item_variants (restaurant_id);
ALTER TABLE loyalty_entries ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX loyalty_entries_restaurant_idx ON loyalty_entries (restaurant_id);
ALTER TABLE loyalty_settings ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX loyalty_settings_restaurant_idx ON loyalty_settings (restaurant_id);
ALTER TABLE menu_categories ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX menu_categories_restaurant_idx ON menu_categories (restaurant_id);
ALTER TABLE menu_item_recipe_lines ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX menu_item_recipe_lines_restaurant_idx ON menu_item_recipe_lines (restaurant_id);
ALTER TABLE menu_items ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX menu_items_restaurant_idx ON menu_items (restaurant_id);
ALTER TABLE modifier_groups ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX modifier_groups_restaurant_idx ON modifier_groups (restaurant_id);
ALTER TABLE modifier_recipe_lines ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX modifier_recipe_lines_restaurant_idx ON modifier_recipe_lines (restaurant_id);
ALTER TABLE modifiers ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX modifiers_restaurant_idx ON modifiers (restaurant_id);
ALTER TABLE order_item_modifiers ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX order_item_modifiers_restaurant_idx ON order_item_modifiers (restaurant_id);
ALTER TABLE order_items ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX order_items_restaurant_idx ON order_items (restaurant_id);
ALTER TABLE orders ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX orders_restaurant_idx ON orders (restaurant_id);
ALTER TABLE payments ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX payments_restaurant_idx ON payments (restaurant_id);
ALTER TABLE processed_commands ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX processed_commands_restaurant_idx ON processed_commands (restaurant_id);
ALTER TABLE purchase_counters ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX purchase_counters_restaurant_idx ON purchase_counters (restaurant_id);
ALTER TABLE purchase_lines ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX purchase_lines_restaurant_idx ON purchase_lines (restaurant_id);
ALTER TABLE purchase_return_lines ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX purchase_return_lines_restaurant_idx ON purchase_return_lines (restaurant_id);
ALTER TABLE purchase_returns ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX purchase_returns_restaurant_idx ON purchase_returns (restaurant_id);
ALTER TABLE purchases ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX purchases_restaurant_idx ON purchases (restaurant_id);
ALTER TABLE push_subscriptions ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX push_subscriptions_restaurant_idx ON push_subscriptions (restaurant_id);
ALTER TABLE repayment_counters ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX repayment_counters_restaurant_idx ON repayment_counters (restaurant_id);
ALTER TABLE repayments ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX repayments_restaurant_idx ON repayments (restaurant_id);
ALTER TABLE reservation_settings ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX reservation_settings_restaurant_idx ON reservation_settings (restaurant_id);
ALTER TABLE reservations ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX reservations_restaurant_idx ON reservations (restaurant_id);
ALTER TABLE settings ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX settings_restaurant_idx ON settings (restaurant_id);
ALTER TABLE shift_adjustments ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX shift_adjustments_restaurant_idx ON shift_adjustments (restaurant_id);
ALTER TABLE shifts ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX shifts_restaurant_idx ON shifts (restaurant_id);
ALTER TABLE stations ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX stations_restaurant_idx ON stations (restaurant_id);
ALTER TABLE stock_count_lines ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX stock_count_lines_restaurant_idx ON stock_count_lines (restaurant_id);
ALTER TABLE stock_counts ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX stock_counts_restaurant_idx ON stock_counts (restaurant_id);
ALTER TABLE stock_movements ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX stock_movements_restaurant_idx ON stock_movements (restaurant_id);
ALTER TABLE supplier_payments ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX supplier_payments_restaurant_idx ON supplier_payments (restaurant_id);
ALTER TABLE suppliers ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX suppliers_restaurant_idx ON suppliers (restaurant_id);
ALTER TABLE variant_recipe_lines ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX variant_recipe_lines_restaurant_idx ON variant_recipe_lines (restaurant_id);
ALTER TABLE variant_recipes ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX variant_recipes_restaurant_idx ON variant_recipes (restaurant_id);
ALTER TABLE waste_entries ADD COLUMN restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id);
CREATE INDEX waste_entries_restaurant_idx ON waste_entries (restaurant_id);

-- Singletons: one row per restaurant.
ALTER TABLE settings DROP CONSTRAINT settings_pkey, DROP CONSTRAINT settings_id_check, ADD PRIMARY KEY (restaurant_id);
ALTER TABLE alert_config DROP CONSTRAINT alert_config_pkey, DROP CONSTRAINT alert_config_id_check, ADD PRIMARY KEY (restaurant_id);
ALTER TABLE analytics_settings DROP CONSTRAINT analytics_settings_pkey, DROP CONSTRAINT analytics_settings_id_check, ADD PRIMARY KEY (restaurant_id);
ALTER TABLE reservation_settings DROP CONSTRAINT reservation_settings_pkey, DROP CONSTRAINT reservation_settings_id_check, ADD PRIMARY KEY (restaurant_id);
ALTER TABLE loyalty_settings DROP CONSTRAINT loyalty_settings_pkey, DROP CONSTRAINT loyalty_settings_id_check, ADD PRIMARY KEY (restaurant_id);
ALTER TABLE repayment_counters DROP CONSTRAINT repayment_counters_pkey, DROP CONSTRAINT repayment_counters_id_check, ADD PRIMARY KEY (restaurant_id);

-- Counters and per-day tables.
ALTER TABLE invoice_counters DROP CONSTRAINT invoice_counters_pkey, ADD PRIMARY KEY (restaurant_id, fiscal_year, mode);
ALTER TABLE purchase_counters DROP CONSTRAINT purchase_counters_pkey, ADD PRIMARY KEY (restaurant_id, kind);
ALTER TABLE analytics_days DROP CONSTRAINT analytics_days_pkey, ADD PRIMARY KEY (restaurant_id, day);
ALTER TABLE analytics_dirty_days DROP CONSTRAINT analytics_dirty_days_pkey, ADD PRIMARY KEY (restaurant_id, day);

-- Per-restaurant unique keys (IRD: invoice numbers are gapless per restaurant,
-- fiscal year and mode).
ALTER TABLE invoices DROP CONSTRAINT invoices_fiscal_year_mode_number_key,
    ADD CONSTRAINT invoices_restaurant_fiscal_year_mode_number_key UNIQUE (restaurant_id, fiscal_year, mode, number);
ALTER TABLE repayments DROP CONSTRAINT repayments_number_key,
    ADD CONSTRAINT repayments_restaurant_number_key UNIQUE (restaurant_id, number);
ALTER TABLE purchases DROP CONSTRAINT purchases_number_key,
    ADD CONSTRAINT purchases_restaurant_number_key UNIQUE (restaurant_id, number);
ALTER TABLE supplier_payments DROP CONSTRAINT supplier_payments_number_key,
    ADD CONSTRAINT supplier_payments_restaurant_number_key UNIQUE (restaurant_id, number);
DROP INDEX customers_phone_key;
CREATE UNIQUE INDEX customers_phone_key ON customers (restaurant_id, phone) WHERE phone <> '';
DROP INDEX suppliers_name_key;
CREATE UNIQUE INDEX suppliers_name_key ON suppliers (restaurant_id, lower(name));
DROP INDEX alerts_open_group_idx;
CREATE UNIQUE INDEX alerts_open_group_idx ON alerts (restaurant_id, rule, group_key) WHERE status = 'OPEN';
DROP INDEX alerts_dedup_idx;
CREATE UNIQUE INDEX alerts_dedup_idx ON alerts (restaurant_id, rule, dedup_key) WHERE dedup_key IS NOT NULL;
DROP INDEX alert_pushes_once_idx;
CREATE UNIQUE INDEX alert_pushes_once_idx ON alert_pushes (restaurant_id, business_date, kind) WHERE kind IN ('MORE', 'SUMMARY');
-- stock_counts.number, stock_movements.seq and loyalty_entries.seq stay global
-- identities (unique everywhere; see the plan's rulings log).

-- Built-in calendar events: each restaurant owns (and may move) its own copies, so
-- the shipped list is kept as a template that new restaurants copy.
CREATE TABLE calendar_event_templates (
    id          integer PRIMARY KEY GENERATED ALWAYS AS IDENTITY,
    key         text NOT NULL,
    name_en     text NOT NULL,
    name_ne     text NOT NULL DEFAULT '',
    from_date   date NOT NULL,
    to_date     date NOT NULL,
    kind        text NOT NULL CHECK (kind IN ('FESTIVAL', 'CLOSED', 'OTHER')),
    approximate boolean NOT NULL DEFAULT false
);
-- The list shipped in 014 (a copy, so it does not depend on what rows exist now).
INSERT INTO calendar_event_templates (key, name_en, name_ne, from_date, to_date, kind, approximate) VALUES
    -- FY 2082/83
    ('teej', 'Teej', 'तीज', '2025-08-26', '2025-08-26', 'FESTIVAL', true),
    ('dashain', 'Dashain', 'दशैँ', '2025-09-22', '2025-10-06', 'FESTIVAL', true),
    ('tihar', 'Tihar', 'तिहार', '2025-10-19', '2025-10-23', 'FESTIVAL', true),
    ('chhath', 'Chhath', 'छठ', '2025-10-27', '2025-10-28', 'FESTIVAL', true),
    ('sonam-lhosar', 'Sonam Lhosar', 'सोनाम ल्होसार', '2026-01-19', '2026-01-19', 'FESTIVAL', true),
    ('shivaratri', 'Maha Shivaratri', 'महाशिवरात्रि', '2026-02-15', '2026-02-15', 'FESTIVAL', true),
    ('gyalpo-lhosar', 'Gyalpo Lhosar', 'ग्याल्पो ल्होसार', '2026-02-18', '2026-02-18', 'FESTIVAL', true),
    ('holi', 'Holi', 'होली', '2026-03-02', '2026-03-03', 'FESTIVAL', true),
    -- FY 2083/84
    ('teej', 'Teej', 'तीज', '2026-09-14', '2026-09-14', 'FESTIVAL', true),
    ('dashain', 'Dashain', 'दशैँ', '2026-10-11', '2026-10-25', 'FESTIVAL', true),
    ('tihar', 'Tihar', 'तिहार', '2026-11-06', '2026-11-11', 'FESTIVAL', true),
    ('chhath', 'Chhath', 'छठ', '2026-11-15', '2026-11-16', 'FESTIVAL', true),
    ('sonam-lhosar', 'Sonam Lhosar', 'सोनाम ल्होसार', '2027-01-08', '2027-01-08', 'FESTIVAL', true),
    ('gyalpo-lhosar', 'Gyalpo Lhosar', 'ग्याल्पो ल्होसार', '2027-02-07', '2027-02-07', 'FESTIVAL', true),
    ('shivaratri', 'Maha Shivaratri', 'महाशिवरात्रि', '2027-03-06', '2027-03-06', 'FESTIVAL', true),
    ('holi', 'Holi', 'होली', '2027-03-21', '2027-03-22', 'FESTIVAL', true),
    -- FY 2084/85
    ('teej', 'Teej', 'तीज', '2027-09-03', '2027-09-03', 'FESTIVAL', true),
    ('dashain', 'Dashain', 'दशैँ', '2027-09-30', '2027-10-14', 'FESTIVAL', true),
    ('tihar', 'Tihar', 'तिहार', '2027-10-27', '2027-10-31', 'FESTIVAL', true),
    ('chhath', 'Chhath', 'छठ', '2027-11-04', '2027-11-05', 'FESTIVAL', true),
    ('sonam-lhosar', 'Sonam Lhosar', 'सोनाम ल्होसार', '2028-01-28', '2028-01-28', 'FESTIVAL', true),
    ('shivaratri', 'Maha Shivaratri', 'महाशिवरात्रि', '2028-02-23', '2028-02-23', 'FESTIVAL', true),
    ('gyalpo-lhosar', 'Gyalpo Lhosar', 'ग्याल्पो ल्होसार', '2028-02-26', '2028-02-26', 'FESTIVAL', true),
    ('holi', 'Holi', 'होली', '2028-03-10', '2028-03-11', 'FESTIVAL', true),
    -- Exact (fixed BS dates)
    ('tamu-lhosar', 'Tamu Lhosar', 'तमु ल्होसार', '2025-12-30', '2025-12-30', 'FESTIVAL', false),
    ('bs-new-year', 'New Year 2083', 'नयाँ वर्ष 2083', '2026-04-14', '2026-04-14', 'FESTIVAL', false),
    ('tamu-lhosar', 'Tamu Lhosar', 'तमु ल्होसार', '2026-12-30', '2026-12-30', 'FESTIVAL', false),
    ('bs-new-year', 'New Year 2084', 'नयाँ वर्ष 2084', '2027-04-14', '2027-04-14', 'FESTIVAL', false),
    ('tamu-lhosar', 'Tamu Lhosar', 'तमु ल्होसार', '2027-12-30', '2027-12-30', 'FESTIVAL', false),
    ('bs-new-year', 'New Year 2085', 'नयाँ वर्ष 2085', '2028-04-13', '2028-04-13', 'FESTIVAL', false);

-- Issued invoices may not move to another restaurant either.
CREATE OR REPLACE FUNCTION invoices_immutable() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'invoices cannot be deleted';
    END IF;
    IF NEW.number <> OLD.number OR NEW.fiscal_year <> OLD.fiscal_year OR NEW.mode <> OLD.mode
        OR NEW.subtotal_paisa <> OLD.subtotal_paisa OR NEW.taxable_paisa <> OLD.taxable_paisa
        OR NEW.vat_paisa <> OLD.vat_paisa OR NEW.total_paisa <> OLD.total_paisa
        OR NEW.bs_date <> OLD.bs_date OR NEW.ad_datetime <> OLD.ad_datetime
        OR NEW.reward_paisa <> OLD.reward_paisa
        OR NEW.restaurant_id <> OLD.restaurant_id THEN
        RAISE EXCEPTION 'issued invoice identity/financial fields are immutable';
    END IF;
    IF NEW.display_number IS DISTINCT FROM OLD.display_number
        OR NEW.seller_name_en IS DISTINCT FROM OLD.seller_name_en OR NEW.seller_name_ne IS DISTINCT FROM OLD.seller_name_ne
        OR NEW.seller_address IS DISTINCT FROM OLD.seller_address OR NEW.seller_pan_number IS DISTINCT FROM OLD.seller_pan_number
        OR NEW.seller_vat_rate_bp IS DISTINCT FROM OLD.seller_vat_rate_bp OR NEW.seller_vat_registered IS DISTINCT FROM OLD.seller_vat_registered
        OR NEW.seller_logo_url IS DISTINCT FROM OLD.seller_logo_url
        OR NEW.issued_by_name IS DISTINCT FROM OLD.issued_by_name OR NEW.place IS DISTINCT FROM OLD.place
        OR NEW.order_client_id IS DISTINCT FROM OLD.order_client_id
        OR NEW.discount_reason IS DISTINCT FROM OLD.discount_reason
        OR NEW.created_by_user_id IS DISTINCT FROM OLD.created_by_user_id
        OR NEW.loyalty_customer_id IS DISTINCT FROM OLD.loyalty_customer_id
        OR NEW.loyalty_snapshot::text IS DISTINCT FROM OLD.loyalty_snapshot::text THEN
        RAISE EXCEPTION 'issued invoice snapshot fields are immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Dirty analytics days are per restaurant (the restaurant the write acts for).
CREATE OR REPLACE FUNCTION analytics_mark_dirty(ts timestamptz) RETURNS void AS $$
DECLARE
    d date;
BEGIN
    IF ts IS NULL THEN
        RETURN;
    END IF;
    d := (ts AT TIME ZONE 'Asia/Kathmandu')::date;
    IF d < (now() AT TIME ZONE 'Asia/Kathmandu')::date THEN
        INSERT INTO analytics_dirty_days (restaurant_id, day) VALUES (app_restaurant_id(), d)
        ON CONFLICT (restaurant_id, day) DO NOTHING;
    END IF;
END;
$$ LANGUAGE plpgsql;

---- create above / drop below ----

CREATE OR REPLACE FUNCTION analytics_mark_dirty(ts timestamptz) RETURNS void AS $$
DECLARE
    d date;
BEGIN
    IF ts IS NULL THEN
        RETURN;
    END IF;
    d := (ts AT TIME ZONE 'Asia/Kathmandu')::date;
    IF d < (now() AT TIME ZONE 'Asia/Kathmandu')::date THEN
        INSERT INTO analytics_dirty_days (day) VALUES (d) ON CONFLICT (day) DO NOTHING;
    END IF;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION invoices_immutable() RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'invoices cannot be deleted';
    END IF;
    IF NEW.number <> OLD.number OR NEW.fiscal_year <> OLD.fiscal_year OR NEW.mode <> OLD.mode
        OR NEW.subtotal_paisa <> OLD.subtotal_paisa OR NEW.taxable_paisa <> OLD.taxable_paisa
        OR NEW.vat_paisa <> OLD.vat_paisa OR NEW.total_paisa <> OLD.total_paisa
        OR NEW.bs_date <> OLD.bs_date OR NEW.ad_datetime <> OLD.ad_datetime
        OR NEW.reward_paisa <> OLD.reward_paisa THEN
        RAISE EXCEPTION 'issued invoice identity/financial fields are immutable';
    END IF;
    IF NEW.display_number IS DISTINCT FROM OLD.display_number
        OR NEW.seller_name_en IS DISTINCT FROM OLD.seller_name_en OR NEW.seller_name_ne IS DISTINCT FROM OLD.seller_name_ne
        OR NEW.seller_address IS DISTINCT FROM OLD.seller_address OR NEW.seller_pan_number IS DISTINCT FROM OLD.seller_pan_number
        OR NEW.seller_vat_rate_bp IS DISTINCT FROM OLD.seller_vat_rate_bp OR NEW.seller_vat_registered IS DISTINCT FROM OLD.seller_vat_registered
        OR NEW.seller_logo_url IS DISTINCT FROM OLD.seller_logo_url
        OR NEW.issued_by_name IS DISTINCT FROM OLD.issued_by_name OR NEW.place IS DISTINCT FROM OLD.place
        OR NEW.order_client_id IS DISTINCT FROM OLD.order_client_id
        OR NEW.discount_reason IS DISTINCT FROM OLD.discount_reason
        OR NEW.created_by_user_id IS DISTINCT FROM OLD.created_by_user_id
        OR NEW.loyalty_customer_id IS DISTINCT FROM OLD.loyalty_customer_id
        OR NEW.loyalty_snapshot::text IS DISTINCT FROM OLD.loyalty_snapshot::text THEN
        RAISE EXCEPTION 'issued invoice snapshot fields are immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TABLE IF EXISTS calendar_event_templates;

-- Going back to one restaurant: keep only the oldest restaurant's rows. Rows of
-- other restaurants are deleted (immutable-row triggers lifted for that).
DO $$
DECLARE
    def uuid := (SELECT id FROM restaurants ORDER BY created_at, id LIMIT 1);
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY[
        'invoice_prints', 'invoice_lines', 'payments', 'cbms_outbox', 'shift_adjustments',
        'loyalty_entries', 'repayments', 'stock_movements', 'stock_count_lines', 'stock_counts',
        'waste_entries', 'count_lists', 'purchase_return_lines', 'purchase_returns',
        'supplier_payments', 'purchase_lines', 'purchases', 'item_purchase_settings',
        'guest_requests', 'reservations', 'invoices', 'order_item_modifiers', 'order_items',
        'orders', 'shifts', 'alert_pushes', 'alerts', 'push_subscriptions', 'customers',
        'suppliers', 'variant_recipe_lines', 'variant_recipes', 'modifier_recipe_lines',
        'menu_item_recipe_lines', 'inventory_items', 'item_modifier_groups', 'modifiers',
        'modifier_groups', 'item_variants', 'menu_items', 'menu_categories', 'dining_tables',
        'areas', 'stations', 'calendar_events', 'analytics_days', 'analytics_dirty_days',
        'audit_log', 'processed_commands', 'invoice_counters', 'purchase_counters',
        'repayment_counters', 'settings', 'alert_config', 'analytics_settings',
        'reservation_settings', 'loyalty_settings'
    ] LOOP
        EXECUTE format('ALTER TABLE %I DISABLE TRIGGER USER', t);
        EXECUTE format('DELETE FROM %I WHERE restaurant_id <> %L', t, def);
        EXECUTE format('ALTER TABLE %I ENABLE TRIGGER USER', t);
    END LOOP;
END;
$$;

DROP INDEX alert_pushes_once_idx;
CREATE UNIQUE INDEX alert_pushes_once_idx ON alert_pushes (business_date, kind) WHERE kind IN ('MORE', 'SUMMARY');
DROP INDEX alerts_dedup_idx;
CREATE UNIQUE INDEX alerts_dedup_idx ON alerts (rule, dedup_key) WHERE dedup_key IS NOT NULL;
DROP INDEX alerts_open_group_idx;
CREATE UNIQUE INDEX alerts_open_group_idx ON alerts (rule, group_key) WHERE status = 'OPEN';
DROP INDEX suppliers_name_key;
CREATE UNIQUE INDEX suppliers_name_key ON suppliers (lower(name));
DROP INDEX customers_phone_key;
CREATE UNIQUE INDEX customers_phone_key ON customers (phone) WHERE phone <> '';
ALTER TABLE supplier_payments DROP CONSTRAINT supplier_payments_restaurant_number_key, ADD CONSTRAINT supplier_payments_number_key UNIQUE (number);
ALTER TABLE purchases DROP CONSTRAINT purchases_restaurant_number_key, ADD CONSTRAINT purchases_number_key UNIQUE (number);
ALTER TABLE repayments DROP CONSTRAINT repayments_restaurant_number_key, ADD CONSTRAINT repayments_number_key UNIQUE (number);
ALTER TABLE invoices DROP CONSTRAINT invoices_restaurant_fiscal_year_mode_number_key,
    ADD CONSTRAINT invoices_fiscal_year_mode_number_key UNIQUE (fiscal_year, mode, number);

ALTER TABLE analytics_dirty_days DROP CONSTRAINT analytics_dirty_days_pkey, ADD PRIMARY KEY (day);
ALTER TABLE analytics_days DROP CONSTRAINT analytics_days_pkey, ADD PRIMARY KEY (day);
ALTER TABLE purchase_counters DROP CONSTRAINT purchase_counters_pkey, ADD PRIMARY KEY (kind);
ALTER TABLE invoice_counters DROP CONSTRAINT invoice_counters_pkey, ADD PRIMARY KEY (fiscal_year, mode);

ALTER TABLE repayment_counters DROP CONSTRAINT repayment_counters_pkey, ADD PRIMARY KEY (id), ADD CONSTRAINT repayment_counters_id_check CHECK (id);
ALTER TABLE loyalty_settings DROP CONSTRAINT loyalty_settings_pkey, ADD PRIMARY KEY (id), ADD CONSTRAINT loyalty_settings_id_check CHECK (id);
ALTER TABLE reservation_settings DROP CONSTRAINT reservation_settings_pkey, ADD PRIMARY KEY (id), ADD CONSTRAINT reservation_settings_id_check CHECK (id);
ALTER TABLE analytics_settings DROP CONSTRAINT analytics_settings_pkey, ADD PRIMARY KEY (id), ADD CONSTRAINT analytics_settings_id_check CHECK (id);
ALTER TABLE alert_config DROP CONSTRAINT alert_config_pkey, ADD PRIMARY KEY (id), ADD CONSTRAINT alert_config_id_check CHECK (id = 1);
ALTER TABLE settings DROP CONSTRAINT settings_pkey, ADD PRIMARY KEY (id), ADD CONSTRAINT settings_id_check CHECK (id = 1);

DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY[
        'alert_config', 'alert_pushes', 'alerts', 'analytics_days', 'analytics_dirty_days',
        'analytics_settings', 'areas', 'audit_log', 'calendar_events', 'cbms_outbox',
        'count_lists', 'customers', 'dining_tables', 'guest_requests', 'inventory_items',
        'invoice_counters', 'invoice_lines', 'invoice_prints', 'invoices', 'item_modifier_groups',
        'item_purchase_settings', 'item_variants', 'loyalty_entries', 'loyalty_settings',
        'menu_categories', 'menu_item_recipe_lines', 'menu_items', 'modifier_groups',
        'modifier_recipe_lines', 'modifiers', 'order_item_modifiers', 'order_items', 'orders',
        'payments', 'processed_commands', 'purchase_counters', 'purchase_lines',
        'purchase_return_lines', 'purchase_returns', 'purchases', 'push_subscriptions',
        'repayment_counters', 'repayments', 'reservation_settings', 'reservations', 'settings',
        'shift_adjustments', 'shifts', 'stations', 'stock_count_lines', 'stock_counts',
        'stock_movements', 'supplier_payments', 'suppliers', 'variant_recipe_lines',
        'variant_recipes', 'waste_entries'
    ] LOOP
        EXECUTE format('ALTER TABLE %I DROP COLUMN restaurant_id', t);
    END LOOP;
END;
$$;

DROP FUNCTION IF EXISTS app_restaurant_id();

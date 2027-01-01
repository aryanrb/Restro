-- 023: row-level security. Every per-restaurant row is visible to, and writable
-- by, only the restaurant the connection acts for (app.restaurant_id, stamped by
-- the pool on every acquire from the request context), unless the connection is
-- explicitly unscoped (app.bypass = 'on': auth lookups, public guest/loyalty
-- lookups, background job fan-out, the Restro console). A connection with
-- neither sees no tenant rows and cannot insert any.
--
-- The app runs as restro_app (the pool does SET ROLE after connecting), a
-- non-owner without BYPASSRLS, so the policies apply even though it connects
-- with the owner's credentials. Migrations run as the owner.

-- No more fallback: an unset setting acts for no restaurant.
CREATE OR REPLACE FUNCTION app_restaurant_id() RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT NULLIF(current_setting('app.restaurant_id', true), '')::uuid
$$;

CREATE FUNCTION app_bypass() RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT COALESCE(current_setting('app.bypass', true), '') = 'on'
$$;

DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'restro_app') THEN
        CREATE ROLE restro_app NOLOGIN;
    END IF;
END;
$$;
GRANT restro_app TO CURRENT_USER;
GRANT USAGE ON SCHEMA public TO restro_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO restro_app;
GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA public TO restro_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO restro_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO restro_app;

ALTER TABLE alert_config ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON alert_config FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE alert_pushes ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON alert_pushes FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE alerts ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON alerts FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE analytics_days ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON analytics_days FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE analytics_dirty_days ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON analytics_dirty_days FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE analytics_settings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON analytics_settings FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE areas ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON areas FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON audit_log FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE calendar_events ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON calendar_events FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE cbms_outbox ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON cbms_outbox FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE count_lists ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON count_lists FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE customers ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON customers FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE dining_tables ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON dining_tables FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE guest_requests ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON guest_requests FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE inventory_items ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON inventory_items FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE invoice_counters ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invoice_counters FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE invoice_lines ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invoice_lines FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE invoice_prints ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invoice_prints FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE invoices ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invoices FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE item_modifier_groups ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON item_modifier_groups FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE item_purchase_settings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON item_purchase_settings FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE item_variants ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON item_variants FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE loyalty_entries ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON loyalty_entries FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE loyalty_settings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON loyalty_settings FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE menu_categories ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON menu_categories FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE menu_item_recipe_lines ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON menu_item_recipe_lines FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE menu_items ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON menu_items FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE modifier_groups ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON modifier_groups FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE modifier_recipe_lines ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON modifier_recipe_lines FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE modifiers ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON modifiers FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE order_item_modifiers ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON order_item_modifiers FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE order_items ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON order_items FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE orders ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON orders FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE payments ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON payments FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE processed_commands ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON processed_commands FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE purchase_counters ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON purchase_counters FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE purchase_lines ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON purchase_lines FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE purchase_return_lines ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON purchase_return_lines FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE purchase_returns ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON purchase_returns FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE purchases ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON purchases FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE push_subscriptions ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON push_subscriptions FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE repayment_counters ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON repayment_counters FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE repayments ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON repayments FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE reservation_settings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON reservation_settings FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE reservations ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON reservations FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE settings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON settings FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE shift_adjustments ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON shift_adjustments FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE shifts ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON shifts FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE stations ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON stations FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE stock_count_lines ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON stock_count_lines FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE stock_counts ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON stock_counts FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE stock_movements ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON stock_movements FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE supplier_payments ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON supplier_payments FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE suppliers ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON suppliers FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE variant_recipe_lines ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON variant_recipe_lines FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE variant_recipes ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON variant_recipes FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE waste_entries ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON waste_entries FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE users ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON users FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE sessions ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON sessions FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE devices ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON devices FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());
ALTER TABLE restaurant_staff ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON restaurant_staff FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());

-- A restaurant sees its own row; an organisation is visible through its restaurants.
ALTER TABLE restaurants ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON restaurants FOR ALL
    USING (app_bypass() OR id = app_restaurant_id())
    WITH CHECK (app_bypass() OR id = app_restaurant_id());
ALTER TABLE organisations ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON organisations FOR ALL
    USING (app_bypass() OR EXISTS (SELECT 1 FROM restaurants r WHERE r.organisation_id = organisations.id))
    WITH CHECK (app_bypass());

---- create above / drop below ----

DROP POLICY IF EXISTS tenant_isolation ON organisations;
ALTER TABLE organisations DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON restaurants;
ALTER TABLE restaurants DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON alert_config;
ALTER TABLE alert_config DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON alert_pushes;
ALTER TABLE alert_pushes DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON alerts;
ALTER TABLE alerts DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON analytics_days;
ALTER TABLE analytics_days DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON analytics_dirty_days;
ALTER TABLE analytics_dirty_days DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON analytics_settings;
ALTER TABLE analytics_settings DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON areas;
ALTER TABLE areas DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON audit_log;
ALTER TABLE audit_log DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON calendar_events;
ALTER TABLE calendar_events DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON cbms_outbox;
ALTER TABLE cbms_outbox DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON count_lists;
ALTER TABLE count_lists DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON customers;
ALTER TABLE customers DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON dining_tables;
ALTER TABLE dining_tables DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON guest_requests;
ALTER TABLE guest_requests DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON inventory_items;
ALTER TABLE inventory_items DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON invoice_counters;
ALTER TABLE invoice_counters DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON invoice_lines;
ALTER TABLE invoice_lines DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON invoice_prints;
ALTER TABLE invoice_prints DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON invoices;
ALTER TABLE invoices DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON item_modifier_groups;
ALTER TABLE item_modifier_groups DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON item_purchase_settings;
ALTER TABLE item_purchase_settings DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON item_variants;
ALTER TABLE item_variants DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON loyalty_entries;
ALTER TABLE loyalty_entries DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON loyalty_settings;
ALTER TABLE loyalty_settings DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON menu_categories;
ALTER TABLE menu_categories DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON menu_item_recipe_lines;
ALTER TABLE menu_item_recipe_lines DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON menu_items;
ALTER TABLE menu_items DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON modifier_groups;
ALTER TABLE modifier_groups DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON modifier_recipe_lines;
ALTER TABLE modifier_recipe_lines DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON modifiers;
ALTER TABLE modifiers DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON order_item_modifiers;
ALTER TABLE order_item_modifiers DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON order_items;
ALTER TABLE order_items DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON orders;
ALTER TABLE orders DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON payments;
ALTER TABLE payments DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON processed_commands;
ALTER TABLE processed_commands DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON purchase_counters;
ALTER TABLE purchase_counters DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON purchase_lines;
ALTER TABLE purchase_lines DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON purchase_return_lines;
ALTER TABLE purchase_return_lines DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON purchase_returns;
ALTER TABLE purchase_returns DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON purchases;
ALTER TABLE purchases DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON push_subscriptions;
ALTER TABLE push_subscriptions DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON repayment_counters;
ALTER TABLE repayment_counters DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON repayments;
ALTER TABLE repayments DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON reservation_settings;
ALTER TABLE reservation_settings DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON reservations;
ALTER TABLE reservations DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON settings;
ALTER TABLE settings DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON shift_adjustments;
ALTER TABLE shift_adjustments DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON shifts;
ALTER TABLE shifts DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON stations;
ALTER TABLE stations DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON stock_count_lines;
ALTER TABLE stock_count_lines DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON stock_counts;
ALTER TABLE stock_counts DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON stock_movements;
ALTER TABLE stock_movements DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON supplier_payments;
ALTER TABLE supplier_payments DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON suppliers;
ALTER TABLE suppliers DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON variant_recipe_lines;
ALTER TABLE variant_recipe_lines DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON variant_recipes;
ALTER TABLE variant_recipes DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON waste_entries;
ALTER TABLE waste_entries DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON users;
ALTER TABLE users DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON sessions;
ALTER TABLE sessions DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON devices;
ALTER TABLE devices DISABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON restaurant_staff;
ALTER TABLE restaurant_staff DISABLE ROW LEVEL SECURITY;

ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE SELECT, INSERT, UPDATE, DELETE ON TABLES FROM restro_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE USAGE, SELECT, UPDATE ON SEQUENCES FROM restro_app;
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM restro_app;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM restro_app;
REVOKE USAGE ON SCHEMA public FROM restro_app;
-- The role itself is left in place (roles are cluster-wide; other databases may use it).

DROP FUNCTION IF EXISTS app_bypass();
CREATE OR REPLACE FUNCTION app_restaurant_id() RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT COALESCE(NULLIF(current_setting('app.restaurant_id', true), '')::uuid,
                    (SELECT id FROM restaurants ORDER BY created_at, id LIMIT 1))
$$;

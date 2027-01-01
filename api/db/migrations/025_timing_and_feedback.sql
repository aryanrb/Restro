-- 025: table timing and customer ratings (redesign Task 9).
--
-- Timing: order_items.ready_at / served_at are stamped the first time a line
-- reaches READY / SERVED (kept if it moves on); orders.closed_at when the close
-- rule closes the order. Older rows keep NULL ("not recorded").
--
-- Ratings: every bill issued from now on gets an unguessable feedback_token (the
-- receipt's QR opens /rate/?i=<token>); bills issued before keep NULL (no QR).
-- One rating per bill (ratings.invoice_id UNIQUE). Ratings are per restaurant
-- with row-level security like every tenant table.
--
-- Wait limits (spec §4.2) live in settings.

ALTER TABLE order_items ADD COLUMN ready_at timestamptz, ADD COLUMN served_at timestamptz;
ALTER TABLE orders ADD COLUMN closed_at timestamptz;

-- Added without a default first, so existing bills stay NULL; new bills get one.
ALTER TABLE invoices ADD COLUMN feedback_token text UNIQUE;
ALTER TABLE invoices ALTER COLUMN feedback_token SET DEFAULT replace(gen_random_uuid()::text, '-', '');

ALTER TABLE settings
    ADD COLUMN wait_no_order_min integer NOT NULL DEFAULT 8 CHECK (wait_no_order_min BETWEEN 1 AND 120),
    ADD COLUMN wait_no_food_min integer NOT NULL DEFAULT 20 CHECK (wait_no_food_min BETWEEN 1 AND 120),
    ADD COLUMN wait_no_food_factor double precision NOT NULL DEFAULT 1.5 CHECK (wait_no_food_factor BETWEEN 1 AND 5),
    ADD COLUMN wait_no_bill_min integer NOT NULL DEFAULT 5 CHECK (wait_no_bill_min BETWEEN 1 AND 120);

CREATE TABLE ratings (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id),
    invoice_id    uuid NOT NULL UNIQUE REFERENCES invoices (id),
    food          smallint NOT NULL CHECK (food BETWEEN 1 AND 5),
    service       smallint NOT NULL CHECK (service BETWEEN 1 AND 5),
    speed         smallint NOT NULL CHECK (speed BETWEEN 1 AND 5),
    comment       text NOT NULL DEFAULT '' CHECK (length(comment) <= 500),
    phone         text NOT NULL DEFAULT '',
    language      text NOT NULL DEFAULT 'en' CHECK (language IN ('en', 'ne')),
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ratings_restaurant_created_idx ON ratings (restaurant_id, created_at DESC);
ALTER TABLE ratings ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON ratings FOR ALL
    USING (app_bypass() OR restaurant_id = app_restaurant_id())
    WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());

-- The rating link of an issued bill never changes either.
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
        OR NEW.loyalty_snapshot::text IS DISTINCT FROM OLD.loyalty_snapshot::text
        OR NEW.feedback_token IS DISTINCT FROM OLD.feedback_token THEN
        RAISE EXCEPTION 'issued invoice snapshot fields are immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

---- create above / drop below ----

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

DROP TABLE IF EXISTS ratings;
ALTER TABLE settings
    DROP COLUMN IF EXISTS wait_no_order_min,
    DROP COLUMN IF EXISTS wait_no_food_min,
    DROP COLUMN IF EXISTS wait_no_food_factor,
    DROP COLUMN IF EXISTS wait_no_bill_min;
ALTER TABLE invoices DROP COLUMN IF EXISTS feedback_token;
ALTER TABLE orders DROP COLUMN IF EXISTS closed_at;
ALTER TABLE order_items DROP COLUMN IF EXISTS ready_at, DROP COLUMN IF EXISTS served_at;

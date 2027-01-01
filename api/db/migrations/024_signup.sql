-- 024: self-serve signup and the free trial (spec 2026-11-30 sections 5.1-5.5).
--   payment_reports    a restaurant's "I paid" reports, confirmed/rejected by an operator
--   verification_codes email verification and password-reset codes (hashed)
--   trial_claims       which email / mobile / Google account already had a trial
--   restaurant_notes   operator notes on a restaurant (console)
-- verification_codes and trial_claims are global (no restaurant; only the unscoped
-- signup/console paths touch them), so they have no row-level security.

CREATE TABLE payment_reports (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id),
    amount_npr    bigint NOT NULL CHECK (amount_npr > 0),
    method        text NOT NULL CHECK (method IN ('QR', 'BANK')),
    reference     text NOT NULL,
    image         bytea,
    reported_at   timestamptz NOT NULL DEFAULT now(),
    status        text NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'CONFIRMED', 'REJECTED')),
    reason        text NOT NULL DEFAULT '',
    decided_by    uuid REFERENCES users (id),
    decided_at    timestamptz
);
CREATE INDEX payment_reports_restaurant_idx ON payment_reports (restaurant_id, reported_at DESC);
CREATE INDEX payment_reports_pending_idx ON payment_reports (reported_at) WHERE status = 'PENDING';
ALTER TABLE payment_reports ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON payment_reports FOR ALL
    USING (app_bypass() OR restaurant_id = app_restaurant_id())
    WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());

CREATE TABLE verification_codes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email      text NOT NULL, -- lowercased, trimmed
    purpose    text NOT NULL CHECK (purpose IN ('VERIFY', 'RESET')),
    code_hash  text NOT NULL,
    expires_at timestamptz NOT NULL,
    attempts   integer NOT NULL DEFAULT 0,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX verification_codes_email_idx ON verification_codes (email, purpose, created_at DESC);

CREATE TABLE trial_claims (
    kind          text NOT NULL CHECK (kind IN ('EMAIL', 'MOBILE', 'GOOGLE')),
    value         text NOT NULL,
    restaurant_id uuid NOT NULL REFERENCES restaurants (id),
    claimed_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, value, claimed_at)
);

CREATE TABLE restaurant_notes (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants (id),
    at            timestamptz NOT NULL DEFAULT now(),
    by_name       text NOT NULL,
    text          text NOT NULL
);
CREATE INDEX restaurant_notes_restaurant_idx ON restaurant_notes (restaurant_id, at);
ALTER TABLE restaurant_notes ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON restaurant_notes FOR ALL
    USING (app_bypass() OR restaurant_id = app_restaurant_id())
    WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id());

---- create above / drop below ----

DROP TABLE IF EXISTS restaurant_notes;
DROP TABLE IF EXISTS trial_claims;
DROP TABLE IF EXISTS verification_codes;
DROP TABLE IF EXISTS payment_reports;

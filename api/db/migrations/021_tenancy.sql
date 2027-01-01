-- 021: multi-tenancy foundation. Ported from Aryan's Stage 4 chunk 1
-- (backend-alignment @ 2793a3a, migration 015) and adjusted for the signup spec:
--   * restaurants carry the trial/subscription and setup-checklist columns;
--   * email is the one global password-login identity (unique, case-insensitive);
--   * users carry their home restaurant (restaurant_id) instead of organisation_id;
--     Restro operators are the only users without one;
--   * usernames are unique within a restaurant;
--   * sessions and devices belong to a restaurant (NULL only for operators).
-- The existing single-restaurant data folds into one seeded org + restaurant.

CREATE TABLE organisations (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE restaurants (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organisation_id     uuid NOT NULL REFERENCES organisations (id),
    name                text NOT NULL,
    created_at          timestamptz NOT NULL DEFAULT now(),
    -- subscription (spec 5.3): state is derived from these, never stored
    trial_ends_at       timestamptz NOT NULL,
    paid_until          timestamptz,
    paused              boolean NOT NULL DEFAULT false, -- manual pause by an operator
    founding            boolean NOT NULL DEFAULT false,
    email_verified      boolean NOT NULL DEFAULT true,
    verify_by           timestamptz,                    -- unverified signups pause after this
    price_npr           bigint NOT NULL DEFAULT 12000,
    mobile              text NOT NULL DEFAULT '',
    city                text NOT NULL DEFAULT '',
    -- setup checklist flags (spec 5.2)
    printer_tested      boolean NOT NULL DEFAULT false,
    cash_only           boolean NOT NULL DEFAULT false,
    no_pan              boolean NOT NULL DEFAULT false,
    checklist_dismissed boolean NOT NULL DEFAULT false
);
CREATE INDEX restaurants_org_idx ON restaurants (organisation_id);

-- Which restaurants a login may work at, and in what role. The user's grant at
-- their home restaurant is kept in step with users.role by a trigger below.
CREATE TABLE restaurant_staff (
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    restaurant_id uuid NOT NULL REFERENCES restaurants (id) ON DELETE CASCADE,
    role          text NOT NULL CHECK (role IN ('OWNER', 'MANAGER', 'CASHIER', 'WAITER', 'KITCHEN')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, restaurant_id)
);
CREATE INDEX restaurant_staff_restaurant_idx ON restaurant_staff (restaurant_id);

-- Fold the existing deployment into one org + restaurant named from settings. It
-- is a paying on-prem customer: verified, and the trial never ends.
-- Its id is fixed so every deployment's folded-in restaurant is the same
-- well-known row (test fixtures scope to it; production code never relies on it).
INSERT INTO organisations (id, name)
    VALUES ('00000000-0000-0000-0000-000000000001',
            COALESCE((SELECT NULLIF(name_en, '') FROM settings WHERE id = 1), 'Restaurant'));
INSERT INTO restaurants (id, organisation_id, name, trial_ends_at, email_verified)
    VALUES ('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001',
            COALESCE((SELECT NULLIF(name_en, '') FROM settings WHERE id = 1), 'Restaurant'),
            now() + interval '100 years', true);

-- users: OPERATOR role, email identity, home restaurant.
ALTER TABLE users DROP CONSTRAINT users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check
    CHECK (role IN ('OWNER', 'MANAGER', 'CASHIER', 'WAITER', 'KITCHEN', 'OPERATOR'));
ALTER TABLE users ADD COLUMN email text;
CREATE UNIQUE INDEX users_email_key ON users (lower(email)) WHERE email IS NOT NULL;
ALTER TABLE users ADD COLUMN restaurant_id uuid REFERENCES restaurants (id);
UPDATE users SET restaurant_id = (SELECT id FROM restaurants LIMIT 1);
ALTER TABLE users ADD CONSTRAINT users_operator_has_no_restaurant
    CHECK ((role = 'OPERATOR') = (restaurant_id IS NULL));
CREATE INDEX users_restaurant_idx ON users (restaurant_id);

-- Username is unique within a restaurant now (not globally).
ALTER TABLE users DROP CONSTRAINT users_username_key;
CREATE UNIQUE INDEX users_restaurant_username_key ON users (restaurant_id, username)
    WHERE username IS NOT NULL AND username <> '';

-- sessions / devices belong to a restaurant (NULL only for operator sessions).
ALTER TABLE sessions ADD COLUMN restaurant_id uuid REFERENCES restaurants (id);
UPDATE sessions SET restaurant_id = (SELECT id FROM restaurants LIMIT 1);
ALTER TABLE devices ADD COLUMN restaurant_id uuid REFERENCES restaurants (id);
UPDATE devices SET restaurant_id = (SELECT id FROM restaurants LIMIT 1);
CREATE INDEX devices_restaurant_idx ON devices (restaurant_id);

-- Grant every existing user their current role at the seeded restaurant.
INSERT INTO restaurant_staff (user_id, restaurant_id, role)
    SELECT u.id, u.restaurant_id, u.role FROM users u WHERE u.restaurant_id IS NOT NULL;

-- Keep the home-restaurant grant in step with users.role / users.restaurant_id,
-- in the same statement (so the same transaction) as the user write.
CREATE FUNCTION users_sync_home_grant() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.restaurant_id IS DISTINCT FROM NEW.restaurant_id AND OLD.restaurant_id IS NOT NULL THEN
        DELETE FROM restaurant_staff WHERE user_id = NEW.id AND restaurant_id = OLD.restaurant_id;
    END IF;
    IF NEW.restaurant_id IS NOT NULL THEN
        INSERT INTO restaurant_staff (user_id, restaurant_id, role)
        VALUES (NEW.id, NEW.restaurant_id, NEW.role)
        ON CONFLICT (user_id, restaurant_id) DO UPDATE SET role = EXCLUDED.role;
    END IF;
    RETURN NULL;
END;
$$;
CREATE TRIGGER users_sync_home_grant
    AFTER INSERT OR UPDATE OF role, restaurant_id ON users
    FOR EACH ROW EXECUTE FUNCTION users_sync_home_grant();

---- create above / drop below ----

DROP TRIGGER IF EXISTS users_sync_home_grant ON users;
DROP FUNCTION IF EXISTS users_sync_home_grant();
DROP TABLE IF EXISTS restaurant_staff;
DROP INDEX IF EXISTS devices_restaurant_idx;
ALTER TABLE devices DROP COLUMN IF EXISTS restaurant_id;
ALTER TABLE sessions DROP COLUMN IF EXISTS restaurant_id;
DROP INDEX IF EXISTS users_restaurant_username_key;
ALTER TABLE users ADD CONSTRAINT users_username_key UNIQUE (username);
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_operator_has_no_restaurant;
DROP INDEX IF EXISTS users_restaurant_idx;
ALTER TABLE users DROP COLUMN IF EXISTS restaurant_id;
DROP INDEX IF EXISTS users_email_key;
ALTER TABLE users DROP COLUMN IF EXISTS email;
DELETE FROM users WHERE role = 'OPERATOR';
ALTER TABLE users DROP CONSTRAINT users_role_check;
ALTER TABLE users ADD CONSTRAINT users_role_check
    CHECK (role IN ('OWNER', 'MANAGER', 'CASHIER', 'WAITER', 'KITCHEN'));
DROP TABLE IF EXISTS restaurants;
DROP TABLE IF EXISTS organisations;

-- 026: row-level security hardening (review findings).
--
-- 1. customer_balances / supplier_balances ran with their owner's rights, which
--    skip RLS, so totals over them added up every restaurant. security_invoker
--    makes them check RLS as the caller (Postgres 15+).
-- 2. FORCE ROW LEVEL SECURITY on every table that has RLS, so even the table
--    owner is filtered. If a connection ever runs without `SET ROLE restro_app`
--    (e.g. behind a transaction pooler), it sees nothing instead of everything.
--    Later migrations that change tenant rows must `SET LOCAL app.bypass = 'on'`.

ALTER VIEW customer_balances SET (security_invoker = true);
ALTER VIEW supplier_balances SET (security_invoker = true);

DO $$
DECLARE t record;
BEGIN
    FOR t IN
        SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = current_schema() AND c.relkind = 'r' AND c.relrowsecurity
    LOOP
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t.relname);
    END LOOP;
END $$;

---- create above / drop below ----

DO $$
DECLARE t record;
BEGIN
    FOR t IN
        SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = current_schema() AND c.relkind = 'r' AND c.relforcerowsecurity
    LOOP
        EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY', t.relname);
    END LOOP;
END $$;

ALTER VIEW supplier_balances RESET (security_invoker);
ALTER VIEW customer_balances RESET (security_invoker);

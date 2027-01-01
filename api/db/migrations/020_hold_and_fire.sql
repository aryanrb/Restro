-- 020: Hold and fire (courses) restaurant switch. Lines are held as DRAFT and
-- sent with SendItems; this flag only says whether waiters are offered Hold.

ALTER TABLE settings ADD COLUMN hold_and_fire boolean NOT NULL DEFAULT false;

---- create above / drop below ----

ALTER TABLE settings DROP COLUMN IF EXISTS hold_and_fire;

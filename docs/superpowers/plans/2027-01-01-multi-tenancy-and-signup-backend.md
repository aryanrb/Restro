# Multi-tenancy and Self-Signup Backend — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One shared `restro-api` deployment serves many restaurants, each isolated by `restaurant_id` and Postgres row-level security, plus the four signup services (Account, Subscription, Setup, Console) the web app already calls in demo mode.

**Architecture:** Every per-restaurant row gets a `restaurant_id` whose column default is read from a per-connection setting (`app.restaurant_id`), so existing INSERTs need no change. The pool stamps that setting from the request context on every connection acquire; RLS policies filter every tenant table by it. The app runs as a non-owner role (`SET ROLE restro_app` after connect), so policies apply even with the owner's credentials. Auth lookups, public guest/loyalty lookups, background jobs and the Restro console run "unscoped" through an explicit context flag.

**Tech Stack:** Go 1.x, ConnectRPC, pgx v5.13 / pgxpool, sqlc, Tern migrations (embedded), buf + protovalidate, Postgres 16. Web: Next 16 + TanStack Query (restaurant-management repo).

**Spec:** `restaurant-management/docs/superpowers/specs/2026-11-30-signup-and-free-trial-design.md` (GitHub: BsalRbh/POS, `docs/superpowers/specs/`). Contract drafts: `restaurant-management/docs/handoff/proto/{account,subscription,setup,console}.proto`. Behavioural reference for every signup RPC: the web app's fake backend, `restaurant-management/web/src/lib/api/mock/mock-{account,subscription,setup,console}-api.ts` and `web/src/lib/subscription/state.ts` — the Go services must behave the same.

Builds on Aryan's unmerged Stage 4 chunk 1 (`origin/backend-alignment` @ 2793a3a: organisations / restaurants / restaurant_staff) and his Stage 4 plan (`docs/superpowers/plans/2026-11-25-stage-4-multi-tenancy-plan.md` on that branch). Where the signup spec (newer, approved) differs, the spec wins. After Task 1 that branch is no longer needed.

---

## Progress (update this block in the same commit as each task)

Resume rule: a task is done only when its box is ticked here **and** its commit is on `feat/multi-tenancy`. Start at the first unticked task. Tasks 5–8 may run in parallel once Task 4 is ticked.

- [x] Task 1 — Tenancy foundation (orgs, restaurants, memberships, email identity)
- [x] Task 2 — `restaurant_id` on every per-restaurant table
- [x] Task 3 — Request scoping + row-level security + realtime/background scoping
- [x] Task 4 — Contracts and schema for the four signup services (skeletons)
- [x] Task 5 — SubscriptionService + pause enforcement
- [x] Task 6 — AccountService (signup, verify, reset, Google)
- [x] Task 7 — SetupService (checklist)
- [x] Task 8 — ConsoleService (Restro operators)
- [x] Task 9 — Web app: real adapters, switch signup on in real mode, real-server e2e
- [x] Task 10 — Ops and docs (CLAUDE.md header, .env.example, handoff, deploy notes)

Decisions taken while executing go in **Rulings log** at the bottom of this file, one line each: `Task N: Ruling: <what> — <why> — <cost if wrong>`.

---

## Global Constraints

- Repo rules (`restro-api/CLAUDE.md`): handler → service → sqlc; only sqlc runs SQL; audit rows in the same tx as the change; **never edit a merged migration** (add new ones, next free number is 021); every new env var goes in `api/.env.example`; tests run with `go test -p 1 ./...`.
- Tests use a local Postgres only (`TEST_DATABASE_URL`, e.g. Docker `postgres://postgres:postgres@localhost:5433/restro_test?sslmode=disable`). **Never** point tests at the Neon URL in `api/.env`.
- Times: trial `30 days`, grace `7 days` (`GRACE_DAYS = 7`), unverified email works `3 days` then PAUSED, resend after `60 s`, at most `5` codes per hour per email, codes are `6` digits, password minimum `8` characters, mobile pattern `^9[78][0-9]{8}$`, confirmed payment adds `365 days` from `max(now, paidUntil)`, trial extension adds 7 or 30 days from `max(now, trialEndsAt)`, a mobile may start one trial per `12 months`.
- Subscription state rules (copy exactly from `web/src/lib/subscription/state.ts`): manual pause → PAUSED; unverified and `now > verifyBy` → PAUSED; `end = paidUntil ?? trialEndsAt`; `now < end` → ACTIVE if paidUntil else TRIAL; `now < end + 7d` → GRACE (graceEndsAt set); else PAUSED.
- PAUSED blocks **new orders and bills only** (server error `SUBSCRIPTION_PAUSED`); reads, settings, kitchen status changes, reports and the subscription/payment RPCs keep working (spec §5.3).
- Emails are lowercased and trimmed everywhere they are stored or looked up. Email is one global identity; usernames are unique **within a restaurant** (spec §5.1 "Staff logins").
- IRD: invoice numbers stay gapless and per restaurant, per fiscal year, per mode. The `invoices_immutable` trigger must also protect `restaurant_id`.
- Enum additions (common.proto): `ROLE_OPERATOR = 6`; `ERROR_REASON_ALREADY_USED_TRIAL = 42`, `ERROR_REASON_SUBSCRIPTION_PAUSED = 43`, `ERROR_REASON_TOO_SOON = 44`, `ERROR_REASON_TOO_MANY = 45`.
- New env vars: `DB_APP_ROLE` (default `restro_app`), `MAIL_FROM`, `SMTP_URL` (empty → log-only mailer), `GOOGLE_CLIENT_ID` (empty → Google RPCs return `failed_precondition`), `SEED_OPERATOR_EMAIL`, `SEED_OPERATOR_PASSWORD`, `SIGNUP_ENABLED` (default `true`).

## Review Focus

- A request whose context carries no restaurant (plumbing bug, new code path) must see **zero** tenant rows and be unable to insert, never all rows. → Task 3 test `TestNoTenantSeesNothing`.
- Two restaurants billing in the same fiscal year each get their own gapless sequence starting at 1, including under concurrent IssueBill. → Task 2 test `TestInvoiceNumbersPerRestaurant`.
- Realtime: an event from restaurant A must never reach a socket of restaurant B (staff ws and guest ws). → Task 3 test `TestHubScopesEventsByRestaurant`.
- Signup with `" Owner@Example.COM "` then login with `owner@example.com` works; a second signup with either spelling is `ALREADY_USED_TRIAL`. → Task 6 test `TestSignupEmailNormalised`.
- A paused restaurant's kitchen can still bump items and the owner can still read reports and report a payment; only order/bill mutations fail. → Task 5 test `TestPausedBlocksOnlyOrdersAndBills`.

---

## File Structure

New packages under `api/internal/`:
- `tenant/` — context helpers and the pool hook (`WithRestaurant`, `RestaurantID`, `Unscoped`, `IsUnscoped`, `PrepareConn`). One responsibility: which restaurant a DB connection acts for.
- `tenancy/` — creating a restaurant with all its per-restaurant rows (`CreateRestaurant`), listing restaurants for background jobs.
- `subscription/` — `StateAt` (pure), SubscriptionService, pause interceptor.
- `account/` — AccountService, verification codes, trial claims.
- `mail/` — `Sender` interface, `LogSender`, `SMTPSender`.
- `googleauth/` — `Verifier` interface for Google ID tokens.
- `setup/` — SetupService (checklist).
- `console/` — ConsoleService.

Migrations: `021_tenancy.sql` (Task 1), `022_restaurant_id.sql` (Task 2), `023_rls.sql` (Task 3), `024_signup.sql` (Task 4). Queries: `db/queries/{tenancy,subscription,account,setup,console}.sql`.

Protos: copy the four drafts into `proto/restaurant/v1/` (Task 4), edit `common.proto`, `auth.proto` (Session gains `restaurant_id`, `restaurant_name`).

---

### Task 1: Tenancy foundation

**Files:**
- Create: `api/db/migrations/021_tenancy.sql`, `api/db/queries/tenancy.sql`
- Modify: `api/db/queries/users.sql`, `api/db/queries/auth.sql`, `api/internal/auth/{context.go,service.go,handler.go,middleware.go}`, `proto/restaurant/v1/{common.proto,auth.proto}`, `cmd/api/main.go` (SeedOwner)
- Test: `api/internal/auth/tenancy_test.go`

**Interfaces:**
- Produces: tables `organisations(id uuid pk, name, created_at)`, `restaurants(id uuid pk, organisation_id fk, name, created_at, trial_ends_at timestamptz not null, paid_until timestamptz null, paused bool not null default false, founding bool not null default false, email_verified bool not null default true, verify_by timestamptz null, price_npr bigint not null default 12000, mobile text not null default '', city text not null default '', printer_tested bool, cash_only bool, no_pan bool, checklist_dismissed bool — all default false)`, `restaurant_staff(user_id, restaurant_id, role, created_at, pk(user_id, restaurant_id))`.
- `users`: `email text null` with unique index on `lower(email)` where not null; `restaurant_id uuid null` (home restaurant; null only for OPERATOR, `CHECK ((role = 'OPERATOR') = (restaurant_id IS NULL))`); username unique on `(restaurant_id, username)` where username <> '' (drop `users_username_key`).
- `sessions.restaurant_id uuid null`, `devices.restaurant_id uuid null` (null only for operator sessions).
- `auth.Actor` gains `RestaurantID uuid.UUID` and `Restaurant *sqlc.Restaurant`; `Actor.User.Role` is set from the membership role at `ResolveActor`.
- sqlc: `GetUserByEmail(ctx, email)`, `GetUsersByUsername(ctx, username) []User` (all restaurants), `GetStaffGrant`, `UpsertStaffGrant`, `CreateOrganisation`, `CreateRestaurant`, `GetRestaurant`, `FirstRestaurant`.
- proto: `ROLE_OPERATOR = 6`, the four error reasons; `Session.restaurant_id = 3`, `Session.restaurant_name = 4`.

- [ ] **Step 1: Write the failing tests** in `tenancy_test.go` using the existing fixture pattern (`db.New` → `RunMigrations` → TRUNCATE):

```go
func TestExistingDataFoldsIntoDefaultRestaurant(t *testing.T)   // after migrations: exactly 1 restaurant; every user has restaurant_id = it and a restaurant_staff row with its role
func TestPasswordLoginByEmailCaseInsensitive(t *testing.T)      // user email "owner@x.com": PasswordLogin(" Owner@X.com ", pw) ok; Session.RestaurantId == that restaurant
func TestUsernameUniquePerRestaurant(t *testing.T)              // "ram" in A and "ram" in B both insert; second "ram" in A → DUPLICATE
func TestUsernameLoginUsesDeviceRestaurant(t *testing.T)        // "ram" in A and B; PasswordLogin("ram") with rm_device of B logs into B's ram; without device and 2 matches → UNAUTHENTICATED (no hint which)
func TestOperatorHasNoRestaurant(t *testing.T)                 // inserting OPERATOR with restaurant_id → check violation; OWNER without → violation
```

- [ ] **Step 2: Run** `cd api && go test -p 1 ./internal/auth -run 'Tenancy|Email|PerRestaurant|DeviceRestaurant|Operator' -v` — Expected: FAIL (tables/columns missing).
- [ ] **Step 3: Write `021_tenancy.sql`.** Port chunk 1 (`git show 2793a3a:api/db/migrations/015_tenancy_foundation.sql`) with these changes: number 021; the restaurants columns above; seed org + restaurant from `settings.name_en` (id=1), `trial_ends_at = now() + interval '100 years'` and `email_verified = true` for the pre-existing restaurant (it is a paying on-prem customer, never paused by the trial); users gain `email`/`restaurant_id` (backfilled) instead of `organisation_id`; username index per restaurant; sessions/devices backfilled; grants for every user; full `-- ---- create above / drop below ----` down section. `ALTER TYPE`/CHECK for role: add `'OPERATOR'` to the users role check if one exists.
- [ ] **Step 4: Queries + auth.** `PasswordLogin(identifier, password)`: contains `@` → `GetUserByEmail(lower(trim))`; else `GetUsersByUsername` filtered to the rm_device's restaurant when a device cookie resolves, else only if exactly one match. `issueSession` stores `restaurant_id` (user's home restaurant; devices enrolled later inherit the session's restaurant). `ResolveActor` loads restaurant + grant; sets `actor.User.Role = grant.Role` (OPERATOR: role stays, restaurant nil). `EnrollDevice` stores the actor's restaurant. `SaveStaff` creates users in the actor's restaurant and upserts the grant in the same tx. `SeedOwner` attaches to `FirstRestaurant`. `GetSession` fills `restaurant_id`/`restaurant_name`. Update `proto`, run `buf generate` and `sqlc generate` (see Makefile targets).
- [ ] **Step 5: Run** the Step 2 command, then the full suite `go test -p 1 ./...` — Expected: all PASS (existing fixtures keep working because the default restaurant exists after migration).
- [ ] **Step 6: Commit** `feat(tenancy): organisations, restaurants, memberships; email login identity` (tick Task 1 in Progress in the same commit; credit Aryan's chunk 1 in the message).

---

### Task 2: `restaurant_id` on every per-restaurant table

**Files:**
- Create: `api/db/migrations/022_restaurant_id.sql`, `api/internal/tenancy/tenancy.go`, `api/internal/tenancy/tenancy_test.go`
- Modify: every `api/db/queries/*.sql` that uses `ON CONFLICT` on a changed key (billing.sql invoice counter, credit.sql repayment counter, purchases.sql counters, analytics.sql dirty days, alerts.sql dedup/pushes, settings/alert/analytics/reservation/loyalty singletons' upserts); `api/internal/billing/issuebill_test.go` (new test)

**Interfaces:**
- Consumes: `restaurants` (Task 1).
- Produces: SQL function `app_restaurant_id() RETURNS uuid` = `NULLIF(current_setting('app.restaurant_id', true), '')::uuid` (STABLE). Every table in class (a) of the backend map — all business tables, `audit_log`, `alerts`, `alert_pushes`, `analytics_days`, `analytics_dirty_days`, `calendar_events` (null = built-in, visible to all), `push_subscriptions`, the singletons (`settings`, `alert_config`, `analytics_settings`, `reservation_settings`, `loyalty_settings`) and counters (`invoice_counters`, `repayment_counters`, `purchase_counters`) — has `restaurant_id uuid NOT NULL DEFAULT app_restaurant_id() REFERENCES restaurants(id)` (calendar_events nullable), plus an index leading with it.
- `tenancy.CreateRestaurant(ctx, q *sqlc.Queries, in tenancy.NewRestaurant) (sqlc.Restaurant, error)` with `NewRestaurant{OrganisationName, Name string; TrialEndsAt time.Time; EmailVerified bool; VerifyBy *time.Time; Mobile string}` — inserts org, restaurant, and that restaurant's singleton rows (settings `billing_mode = 'ESTIMATE'`, name_en = Name; alert_config; analytics_settings; reservation_settings; loyalty_settings) and counter rows, all in the caller's tx. Must run with `app.restaurant_id` set to the new id (it calls `set_config(..., true)` inside the tx).
- `tenancy.ListRestaurantIDs(ctx, q) ([]uuid.UUID, error)` for background jobs.

- [ ] **Step 1: Write the failing tests:**

```go
func TestCreateRestaurantSeedsItsRows(t *testing.T)          // new restaurant B: GetSettings (scoped to B) returns name B, ESTIMATE; alert/analytics/reservation/loyalty settings exist for B; A's settings unchanged
func TestInvoiceNumbersPerRestaurant(t *testing.T)           // A and B each issue 3 bills concurrently (goroutines) in the same fiscal year: A gets 1..3, B gets 1..3, no gaps, no duplicates
func TestSamePhoneAndSupplierInTwoRestaurants(t *testing.T)  // customer phone 98XXXXXXXX and supplier "Bhatbhateni" exist in both A and B; second in A → DUPLICATE
func TestInvoiceRestaurantImmutable(t *testing.T)            // UPDATE invoices SET restaurant_id = B → trigger error
```
(Until Task 3 lands, tests set scope with a test helper `scoped(ctx, id)` that runs `set_config('app.restaurant_id', id, false)` on a dedicated conn; Task 3 replaces it with `tenant.WithRestaurant`.)

- [ ] **Step 2: Run** `go test -p 1 ./internal/tenancy ./internal/billing -run 'CreateRestaurant|PerRestaurant|TwoRestaurants|Immutable' -v` — Expected: FAIL.
- [ ] **Step 3: Write `022_restaurant_id.sql`.** For each table: add column nullable → backfill with the default restaurant (`SELECT id FROM restaurants ORDER BY created_at LIMIT 1`) → `SET NOT NULL` → `SET DEFAULT app_restaurant_id()` → FK + index. Disable/enable the immutable triggers around backfills of `invoices`, `invoice_lines`, `invoice_prints`, `stock_movements` (precedent: 007:46-52). Singletons: drop the `CHECK (id = 1)` / `CHECK (id)` and the PK on `id`, make `restaurant_id` the PK; **keep the `id` column** so existing `WHERE id = 1` queries still work (RLS leaves one row visible). Counters: PK becomes `(restaurant_id, <old key>)`. Re-create with a `restaurant_id` prefix every unique index listed in the backend map §4 (invoices `(restaurant_id, fiscal_year, mode, number)`, customers phone, repayments number, stock_counts number, alerts open/dedup, alert_pushes once, analytics_days/dirty_days PK, suppliers name, purchases number, supplier_payments number, `shifts_one_open_per_cashier` stays per user). Replace `invoices_immutable()` adding `restaurant_id` to the protected set. `analytics_mark_dirty(ts)` inserts `(restaurant_id, day)` using `app_restaurant_id()` and `ON CONFLICT (restaurant_id, day)`. Identity/serial numbers (`stock_movements.seq`, `loyalty_entries.seq`) stay global (ordering only, never shown as a per-restaurant number) — ledger a ruling if you find one shown to users.
- [ ] **Step 4: Update queries** whose `ON CONFLICT` targets changed; `sqlc generate`; implement `tenancy` package.
- [ ] **Step 5: Run** Step 2 command, then `go test -p 1 ./...` — Expected: all PASS.
- [ ] **Step 6: Commit** `feat(tenancy): restaurant_id on every per-restaurant table, per-restaurant counters and unique keys`.

---

### Task 3: Request scoping, row-level security, realtime and background scoping

**Files:**
- Create: `api/internal/tenant/tenant.go`, `api/internal/tenant/tenant_test.go`, `api/db/migrations/023_rls.sql`, `api/internal/server/isolation_test.go`
- Modify: `internal/db/db.go` (pool config), `internal/config/config.go` (`DB_APP_ROLE`), `internal/auth/middleware.go` + `service.go` (unscoped lookups, put restaurant into ctx), `internal/realtime/hub.go` + its 14 `Broadcast` call sites, `internal/guest/{public.go,ws.go}`, `internal/loyalty/service.go` (`GetCardStatus`), `internal/alerts/{summary.go,push.go}`, every test fixture that builds a ctx (use `tenant.WithRestaurant`)

**Interfaces:**
- Consumes: `app_restaurant_id()`, `tenancy.ListRestaurantIDs` (Task 2).
- Produces:
  - `tenant.WithRestaurant(ctx, id uuid.UUID) context.Context`, `tenant.RestaurantID(ctx) (uuid.UUID, bool)`, `tenant.Unscoped(ctx) context.Context`, `tenant.IsUnscoped(ctx) bool`.
  - `tenant.PrepareConn(ctx, conn *pgx.Conn) (bool, error)` installed as `pgxpool.Config.PrepareConn` (BeforeAcquire is deprecated in v5.13): runs one `SELECT set_config('app.restaurant_id', $1, false), set_config('app.bypass', $2, false)` with the ctx's restaurant (or '') and `'on'`/`''`.
  - `pgxpool.Config.AfterConnect` runs `SET ROLE <DB_APP_ROLE>` so the app is never the table owner.
  - SQL `app_bypass() RETURNS bool` = `current_setting('app.bypass', true) = 'on'`.
  - `realtime.Hub.Broadcast(ctx context.Context, ev Event)` — delivers only to clients registered with the ctx's restaurant; `Hub.Register(restaurantID, client)`.
- Migration 023: `CREATE ROLE restro_app NOLOGIN` if missing; `GRANT restro_app TO CURRENT_USER`; grant SELECT/INSERT/UPDATE/DELETE on all tables and USAGE on all sequences in `public` plus default privileges for future tables; for every tenant table from Task 2: `ENABLE ROW LEVEL SECURITY` and one policy `tenant_isolation FOR ALL USING (app_bypass() OR restaurant_id = app_restaurant_id()) WITH CHECK (app_bypass() OR restaurant_id = app_restaurant_id())`; `calendar_events` SELECT policy also allows `restaurant_id IS NULL`. Auth tables (`users`, `sessions`, `devices`, `restaurant_staff`, `restaurants`, `organisations`, `processed_commands`) get the same policy keyed on their restaurant column (`restaurants.id`) so only unscoped code reads across restaurants.

- [ ] **Step 1: Write the failing tests:**

```go
func TestNoTenantSeesNothing(t *testing.T)            // plain ctx (no WithRestaurant, not Unscoped): SELECT count(*) FROM orders, menu_items, invoices = 0 although rows exist; INSERT into menu_items fails (NOT NULL / policy)
func TestRestaurantBSeesNoneOfA(t *testing.T)         // isolation_test: A creates menu, table, order, bill, customer; an OWNER of B logged in via the real interceptor calls ListMenu, ListOpen, ListInvoices, ListCustomers, live view, reports → all empty/zero
func TestLoginAndSessionWorkAcrossRestaurants(t *testing.T) // owners of A and B both PasswordLogin and GetSession correctly (unscoped lookups work under RLS)
func TestHubScopesEventsByRestaurant(t *testing.T)   // ws client of B receives nothing when A sends an order; A's client receives it; guest ws of A's table gets A's events only
func TestSummaryTimerRunsPerRestaurant(t *testing.T) // two restaurants with open shifts: SendDueSummaries inserts one push row per restaurant, each with its own restaurant_id
func TestGuestAndLoyaltyPublicLookups(t *testing.T)  // guest Menu by A's table code returns A's menu; loyalty card token of B returns B's status
```

- [ ] **Step 2: Run** `go test -p 1 ./internal/tenant ./internal/server ./internal/alerts ./internal/guest ./internal/loyalty -v` — Expected: FAIL.
- [ ] **Step 3: Implement** `tenant` package and pool hooks. In the auth interceptor: run `ResolveActor` with `tenant.Unscoped(ctx)`, then pass `tenant.WithRestaurant(ctx, actor.RestaurantID)` to the handler (OPERATOR: `tenant.Unscoped`). Password/PIN login, device lookup, `checkPin`/`ReservePinAttempt`, `auditPinLocked`: unscoped for the lookup, scoped for writes that carry restaurant rows (audit). Public guest/loyalty: unscoped lookup by global code → then `WithRestaurant(table.RestaurantID)`. Guest rate limiter key gains the restaurant id. Background: `RunSummaryTimer` loops `tenancy.ListRestaurantIDs` (unscoped) and calls `SendDueSummaries(tenant.WithRestaurant(ctx, id))`; push goroutines capture the restaurant from the spawning ctx instead of `context.Background()`. Hub: clients registered under the connecting actor's restaurant (ws auth) or the guest table's restaurant.
- [ ] **Step 4: Run** Step 2 command, then `go test -p 1 ./...` — Expected: all PASS. If any existing test fails with zero rows, its fixture is missing `tenant.WithRestaurant` — fix the fixture, not the policy.
- [ ] **Step 5: Verify manually** with the local DB: start the API against `restro` on 5433, run the web real-server suite (`restaurant-management/web`, `pnpm test:live` or the command in `web/src/lib/api/real/live.e2e.test.ts` header) — Expected: 17/17 still pass.
- [ ] **Step 6: Commit** `feat(tenancy): per-request restaurant scope, row-level security, scoped realtime and background jobs`.

---

### Task 4: Contracts and schema for the four signup services

**Files:**
- Create: `proto/restaurant/v1/{account,subscription,setup,console}.proto` (from the handoff drafts; remove the "PROPOSAL" header), `api/db/migrations/024_signup.sql`, `api/db/queries/{subscription,account,setup,console}.sql` (one placeholder query each so sqlc emits the files), `api/internal/{subscription,account,setup,console}/service.go` (every RPC returns `connect.CodeUnimplemented`), `api/internal/mail/mail.go`, `api/internal/googleauth/googleauth.go`
- Modify: `internal/server/server.go` (mount the four handlers: Account on the **public** chain except VerifyEmail/ResendCode which need the actor — mount Account on the authed chain and let the interceptor pass anonymous requests, as it already never rejects), `internal/config/config.go`, `api/.env.example`

**Interfaces:**
- Produces tables (024): `payment_reports(id uuid pk, restaurant_id fk default app_restaurant_id(), amount_npr bigint, method text check in ('QR','BANK'), reference text, image bytea null, reported_at timestamptz default now(), status text check in ('PENDING','CONFIRMED','REJECTED') default 'PENDING', reason text default '', decided_by uuid null, decided_at timestamptz null)` with RLS policy as Task 3; `verification_codes(id uuid pk, email text, purpose text check in ('VERIFY','RESET'), code_hash text, expires_at timestamptz, attempts int default 0, used_at timestamptz null, created_at timestamptz default now())` index `(email, purpose, created_at desc)` — no RLS (global, unscoped access only); `trial_claims(kind text check in ('EMAIL','MOBILE','GOOGLE'), value text, restaurant_id uuid, claimed_at timestamptz default now(), primary key (kind, value, claimed_at))`; `restaurant_notes(id uuid pk, restaurant_id fk, at timestamptz default now(), by_name text, text text)`.
- `mail.Sender` interface `Send(ctx, to, subject, body string) error`; `mail.LogSender` (logs, and in `RUNTIME_ENV=dev` keeps the last code per email for `mail.LastCode(email) string`); `mail.New(cfg) Sender` returns SMTP when `SMTP_URL` set.
- `googleauth.Verifier` interface `Verify(ctx, idToken string) (googleauth.Identity{Sub, Email, Name string}, error)`; `googleauth.New(clientID)` returns nil when empty.
- Dev-only route `GET /api/dev/last-code?email=` (mounted only when `RUNTIME_ENV=dev`) returning `mail.LastCode` — used by Task 9 e2e.
- Service struct constructors: `subscription.New(pool, q)`, `account.New(pool, q, authSvc, mailer, google, cfg)`, `setup.New(pool, q)`, `console.New(pool, q, authSvc, mailer)`.

- [ ] **Step 1: Write the failing test** `server/signup_mount_test.go`: `TestSignupServicesMounted` — a Connect client calls each of the 4 services' first RPC and gets `CodeUnimplemented` (not 404).
- [ ] **Step 2: Run** `go test -p 1 ./internal/server -run SignupServicesMounted -v` — Expected: FAIL (404).
- [ ] **Step 3: Implement** the files above; `buf generate`; `sqlc generate`.
- [ ] **Step 4: Run** Step 2 then full suite — Expected: PASS.
- [ ] **Step 5: Commit** `feat(signup): contracts, schema and service skeletons for account, subscription, setup, console`.

---

### Task 5: SubscriptionService and pause enforcement

**Files:** `api/internal/subscription/{state.go,state_test.go,service.go,service_test.go,interceptor.go}`, `api/db/queries/subscription.sql`, `internal/server/server.go` (add interceptor to the authed chain after auth)

**Interfaces:**
- Consumes: restaurants columns (Task 1), `payment_reports` (Task 4), `tenant` (Task 3).
- Produces: `subscription.StateAt(r sqlc.Restaurant, now time.Time) (State, *time.Time /*graceEndsAt*/)`; `subscription.Load(ctx, q) (*restaurantv1.Subscription, error)` (reused by Console); `subscription.PauseInterceptor(q) connect.Interceptor` blocking these procedures when state is PAUSED: every `OrderService` mutation, `BillingService` IssueBill / PayBill / CounterSale, `GuestService.SubmitOrder` (needs the table's restaurant — check inside the handler instead), `GuestDeskService` accept — error `failed_precondition` + `SUBSCRIPTION_PAUSED`.

- [ ] **Step 1: Failing tests:**

```go
func TestStateAt(t *testing.T) // table-driven, same cases as web/src/lib/subscription/state.test.ts: trial day 1 → TRIAL; trial ended 3d ago → GRACE, graceEndsAt = end+7d; ended 8d → PAUSED; paidUntil future → ACTIVE; manual pause → PAUSED; unverified past verifyBy → PAUSED; unverified before verifyBy → TRIAL
func TestGetSubscriptionIncludesPendingPayment(t *testing.T)
func TestReportPaymentValidation(t *testing.T)      // amount 0 → INVALID; method unspecified → INVALID; image > 5 MB → INVALID; OK → PENDING, visible in GetSubscription.pending_payment
func TestPausedBlocksOnlyOrdersAndBills(t *testing.T) // paused restaurant: order command → SUBSCRIPTION_PAUSED; IssueBill → SUBSCRIPTION_PAUSED; kitchen SetItemStatus OK; reports OK; ReportPayment OK; another restaurant unaffected
```
- [ ] **Step 2: Run** `go test -p 1 ./internal/subscription -v` — Expected: FAIL.
- [ ] **Step 3: Implement.** Any authenticated role may GetSubscription; ReportPayment requires OWNER or MANAGER; one PENDING report at a time (second → `INVALID` field `id`, same as mock).
- [ ] **Step 4: Run** Step 2 then full suite — Expected: PASS.
- [ ] **Step 5: Commit** `feat(subscription): trial/grace/paused state, payment reports, server-side pause`.

---

### Task 6: AccountService

**Files:** `api/internal/account/{account.go,codes.go,account_test.go}`, `api/db/queries/account.sql`

**Interfaces:**
- Consumes: `tenancy.CreateRestaurant` (Task 2), `auth.Service` session issue (expose `auth.(*Service).IssueSessionFor(ctx, q, user, device *sqlc.Device) (token string, session *restaurantv1.Session, error)` and `EnrollDeviceFor(ctx, q, restaurantID, label string, shared bool)` from Task 1 code if not already public), `mail.Sender`, `googleauth.Verifier` (Task 4).
- Produces RPC behaviour identical to `web/src/lib/api/mock/mock-account-api.ts`.

- [ ] **Step 1: Failing tests:**

```go
func TestSignupCreatesTrialRestaurant(t *testing.T)   // Signup → restaurant name, TRIAL ends now+30d, email_verified=false, verify_by=now+3d; OWNER with login email; session cookie set; shared device "Owner's device" enrolled; code mailed (LogSender)
func TestSignupEmailNormalised(t *testing.T)          // " Owner@Example.COM " → stored owner@example.com; login with lower works; second signup either spelling → ALREADY_USED_TRIAL
func TestSignupMobileOncePer12Months(t *testing.T)    // same mobile, different email → ALREADY_USED_TRIAL; claim older than 12 months → allowed
func TestVerifyEmail(t *testing.T)                    // wrong code → INVALID field "code"; 5 wrong → TOO_MANY; right code → email_verified, verify_by cleared; expired code → INVALID
func TestResendCodeLimits(t *testing.T)               // within 60 s → TOO_SOON; 6th in an hour → TOO_MANY
func TestPasswordResetNoEnumeration(t *testing.T)     // unknown email → OK and nothing mailed; known → code mailed; ResetPassword with code → new password works, old fails, all sessions revoked
func TestGoogleDisabledWithoutClientID(t *testing.T)  // GoogleSignup/GoogleLogin → failed_precondition
func TestGoogleSignupWithFakeVerifier(t *testing.T)   // fake Verifier → restaurant created, email_verified=true (Google verified it), GOOGLE claim recorded
func TestSignupDisabled(t *testing.T)                 // SIGNUP_ENABLED=false → Signup failed_precondition
```
- [ ] **Step 2: Run** `go test -p 1 ./internal/account -v` — Expected: FAIL.
- [ ] **Step 3: Implement.** Codes: 6 random digits (`crypto/rand`), stored as argon2/sha256-hmac hash, 15-minute expiry (match mock's expiry constant), newest code only is valid. Signup runs in one tx (unscoped for the global uniqueness check, then scoped to the new restaurant for its rows). Mail bodies EN or NE by request language (two short templates in `account/mail_templates.go`). Errors: DUPLICATE is not used for email — an existing email is `ALREADY_USED_TRIAL` (spec §5.1).
- [ ] **Step 4: Run** Step 2 then full suite — Expected: PASS.
- [ ] **Step 5: Commit** `feat(account): self-serve signup, email verification, password reset, Google sign-in`.

---

### Task 7: SetupService

**Files:** `api/internal/setup/{setup.go,setup_test.go}`, `api/db/queries/setup.sql`

**Interfaces:**
- Consumes: restaurants flags (Task 1), tenant scope (Task 3).
- Produces: checklist exactly per spec §5.2: BUSINESS = settings name_en, address, phone non-empty AND (pan_number non-empty OR no_pan); MENU = ≥ 5 active menu items; TABLES = ≥ 1 table; STAFF = ≥ 1 non-owner user of this restaurant with a PIN; PRINTER = printer_tested; PAYMENT_QR = qr_fonepay_url or qr_other_url non-empty OR cash_only; FIRST_ORDER = ≥ 1 issued (non-cancelled) invoice. `Dismiss` only when FIRST_ORDER done (else `failed_precondition`); OWNER only for Dismiss/Mark*; GetChecklist for OWNER/MANAGER.

- [ ] **Step 1: Failing tests:** `TestChecklistFromData` (fresh restaurant: 0/7; add 5 items, 1 table, 1 waiter with PIN, business details, QR → 5/7; MarkPrinterTested → 6/7; issue a bill → 7/7), `TestMarkNoPanAndCashOnly`, `TestDismissNeedsFirstOrder`, `TestChecklistIsPerRestaurant` (A's menu doesn't tick B's MENU).
- [ ] **Step 2: Run** `go test -p 1 ./internal/setup -v` — Expected: FAIL.
- [ ] **Step 3: Implement** (one SQL query returning all counts).
- [ ] **Step 4: Run** Step 2 then full suite — Expected: PASS.
- [ ] **Step 5: Commit** `feat(setup): owner setup checklist computed from data`.

---

### Task 8: ConsoleService

**Files:** `api/internal/console/{console.go,console_test.go}`, `api/db/queries/console.sql`, `cmd/api/main.go` (seed operator)

**Interfaces:**
- Consumes: `subscription.Load`/`StateAt` (Task 5 — if running in parallel, import the package and rely on its Interfaces signature), `tenant.Unscoped`, `mail.Sender`, account reset-code helper `account.IssueCode(ctx, q, email, purpose)` (Task 6 — if parallel, Task 8 may implement `ResetOwnerPassword` last).
- Produces: every RPC requires role OPERATOR (else `permission_denied` + `NOT_ALLOWED`) and runs unscoped. Rules copied from `mock-console-api.ts`: ConfirmPayment → `paid_until = max(now, paid_until) + 365d`, `paused = false`, status CONFIRMED (non-PENDING → INVALID field `id`); RejectPayment needs a non-blank reason; ExtendTrial → `trial_ends_at = max(now, trial_ends_at) + days`; SetPaused, SetFounding, SetBillingMode (writes that restaurant's settings row), AddNote (by = operator name), ResetOwnerPassword (emails the owner a RESET code). ListRestaurants: filter over name, owner email, mobile (ILIKE), each with its Subscription, checklist done count, `duplicate_pan` = another restaurant has the same non-empty PAN. Every mutation writes an `audit_log` row for the affected restaurant. `SeedOperator` from `SEED_OPERATOR_EMAIL/PASSWORD` when no operator exists.

- [ ] **Step 1: Failing tests:** `TestConsoleRequiresOperator` (OWNER → NOT_ALLOWED), `TestConfirmPaymentExtendsAndUnpauses`, `TestRejectNeedsReason`, `TestExtendTrial`, `TestListFilterAndDuplicatePan`, `TestSetBillingModeWritesThatRestaurant`, `TestOperatorLoginLandsWithoutRestaurant` (Session has no restaurant_id, role OPERATOR).
- [ ] **Step 2: Run** `go test -p 1 ./internal/console -v` — Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** Step 2 then full suite — Expected: PASS.
- [ ] **Step 5: Commit** `feat(console): Restro operator console`.

---

### Task 9: Web app — real adapters and switch-on

Repo: `restaurant-management` (branch `feat/signup-backend`), dir `web/`.

**Files:**
- Create: `web/src/lib/api/real/real-{account,subscription,setup,console}-api.ts` + `.test.ts` (same style as `real-alerts-api.ts` and its test), mappers in the same files
- Modify: `web/src/lib/api/real/index.ts` (wire them), `web/src/app/providers.tsx` (remove them from `notWiredServices`), `web/src/lib/subscription/use-subscription.ts` (`subscriptionsLive()` → true in real mode too, unless `NEXT_PUBLIC_SIGNUP_LIVE === "false"`), `web/src/components/auth/google-button.tsx` (real mode: shown only when `NEXT_PUBLIC_GOOGLE_CLIENT_ID` is set; uses Google Identity Services to get the ID token), regenerate TS from the new protos (`pnpm gen` or the repo's buf script), `web/src/lib/api/real/live.e2e.test.ts` (new step), `web/src/lib/auth` login label stays "Email or username"
- Test: the adapter tests + live e2e

- [x] **Step 1: Failing tests:** adapter tests map each RPC both ways (enum ↔ string, Timestamp ↔ ISO, errors ALREADY_USED_TRIAL/TOO_SOON/TOO_MANY/SUBSCRIPTION_PAUSED ↔ `ApiError.reason`); `subscription.test.tsx` gains "real mode shows the trial banner when the server says TRIAL".
- [x] **Step 2: Run** `cd web && npx vitest run src/lib/api/real src/components/subscription` — Expected: FAIL.
- [x] **Step 3: Implement.**
- [x] **Step 4: Live e2e step** in `live.e2e.test.ts`: signup a new restaurant → read the code from `GET /api/dev/last-code` → verify → checklist 0/7 → create 5 items/table/waiter → operator (seeded) confirms a reported payment → subscription ACTIVE; restaurant B cannot see restaurant A's menu. Run against a local API on the 5433 DB. Expected: all live steps pass.
- [x] **Step 5: Run** full web suite `npx vitest run`, `pnpm typecheck`, `pnpm lint`, `pnpm e2e` — Expected: all pass.
- [x] **Step 6: Commit** `feat(web): real signup, subscription, setup and console adapters`.

---

### Task 10: Ops and docs

**Files:** `restro-api/CLAUDE.md` (header: "one shared deployment, restaurant_id + RLS"; how to scope a new query; never use `tenant.Unscoped` outside auth/public/console/background), `api/.env.example` (all new vars), `docs/handoff/` (what changed, how to deploy: run migrations as the owner, the app `SET ROLE`s to `restro_app`; Neon note: the owner role must be allowed to `CREATE ROLE` or an admin creates `restro_app` once), `restaurant-management/docs/superpowers/specs/2026-11-30-signup-and-free-trial-design.md` §8 launch gates (tick Stage 4 services; remaining: SMTP, Google client ID, platform payment details, site `/go/trial/` → signup URL).

- [x] **Step 1:** Write the docs. **Step 2:** `go test -p 1 ./...` and the web suite once more — Expected: all pass. **Step 3: Commit** `docs: multi-tenant deployment and signup launch gates`.

---

## Rulings log

(append here while executing)

- Task 1: Ruling: password login by **username** is kept alongside email (resolved within the enrolled device's restaurant, or only when exactly one restaurant has that username), although spec §5.9 says "no password login by username" — the pre-existing restaurant's owner/managers have no email yet, and every Go fixture plus the web real-server suite log in by username — cost if wrong: drop the username branch of `findPasswordUser` once owners have emails (one function).
- Task 1: Ruling: operators stay rows in `users` (role OPERATOR, `restaurant_id IS NULL`, no membership, session without restaurant) as the plan says, not a separate table as spec §5.9 suggests — same isolation (no restaurant, reachable only unscoped once RLS lands) with far less code — cost if wrong: move operator rows to their own table in Task 8 and adjust `ResolveActor`.
- Task 1: Ruling: the home-restaurant membership (`restaurant_staff`) is kept in step with `users.role`/`users.restaurant_id` by an AFTER INSERT/UPDATE trigger (`users_sync_home_grant`) rather than explicit `UpsertStaffGrant` calls in SaveStaff/SeedOwner — same statement so same tx, and every existing fixture that inserts users directly gets a membership for free — cost if wrong: replace the trigger with explicit calls (3 call sites).
- Task 1: Ruling: `TestExistingDataFoldsIntoDefaultRestaurant` checks "the oldest restaurant is the folded-in default (verified, trial ~100 years) and its users have memberships", not "exactly 1 restaurant" — fixtures never truncate `restaurants` and tests create extra restaurants, so the count is not stable on a shared test DB — cost if wrong: none for production.
- Task 1: Ruling: a logged-out request from an enrolled device acts for the device's restaurant (Actor.RestaurantID), and a device cookie from a different restaurant than the session's is ignored — needed so PIN-login screens (ListPinUsers/PinLogin) scope by device, and so a manager logging in by email on another restaurant's device never mixes restaurants — cost if wrong: small, in `ResolveActor`.
- Task 1: Ruling: an email field in the staff editor (spec §5.1 "asks for an email when a manager needs remote access") is not added yet — no proto field in this plan's Task 1 interfaces; emails are set by signup/seed — cost if wrong: a follow-up adds `email` to StaffInput/SaveStaff.
- Task 2: Ruling: `app_restaurant_id()` in 022 falls back to the oldest restaurant when `app.restaurant_id` is unset; migration 023 replaces it without the fallback — nothing stamps the setting until Task 3, and the plan requires the full suite green after Task 2 — cost if wrong: none once 023 is applied (Task 3's `TestNoTenantSeesNothing` guards it).
- Task 2: Ruling: singleton reads/updates now say `WHERE restaurant_id = app_restaurant_id()` instead of `WHERE id = 1` / `WHERE id` (the `id` column is kept) — without RLS (until Task 3) `id = 1` matches every restaurant's row, and after RLS the extra predicate is harmless defence in depth — cost if wrong: none.
- Task 2: Ruling: `calendar_events` is a normal NOT NULL tenant table; each restaurant gets its own copy of the built-in festivals (from a new global `calendar_event_templates` table, filled from 014's list) instead of shared `restaurant_id IS NULL` rows — owners move built-in dates (`UpdateCalendarEvent` on a built-in), which would change them for every restaurant — cost if wrong: template edits reach only restaurants created afterwards.
- Task 2: Ruling: `stock_counts.number` (shown as "Count #N") stays a global identity, like `stock_movements.seq`/`loyalty_entries.seq` — it is not a legal document number (unlike invoices/repayments/purchases, which are now per restaurant); making it per-restaurant needs a new counter — cost if wrong: a new restaurant's first count may be "#37"; fix with a per-restaurant counter later.
- Task 2: Ruling: `TestInvoiceNumbersPerRestaurant` exercises `AllocateInvoiceNumber` concurrently on scoped transactions (3 per restaurant, interleaved) rather than full `IssueBill` calls — services cannot be scoped per request until Task 3's `tenant` package exists; the counter row lock is what guarantees gaplessness — cost if wrong: small; Task 3's isolation test issues real bills per restaurant.
- Task 2: Ruling: `processed_commands` is a tenant table too (restaurant_id + index), so Task 3 can cover it with the same policy — cost if wrong: none.
- Task 3: Ruling: the auth interceptor gives an OPERATOR a context with **no** restaurant (sees nothing), not `tenant.Unscoped` as the plan says; ConsoleService will unscope explicitly inside its own methods (Task 8) — otherwise any RequireActor-only RPC called by an operator would read every restaurant's rows — cost if wrong: Task 8 adds `tenant.Unscoped(ctx)` at the top of each console method (it must anyway).
- Task 3: Ruling: operator login/logout are not written to `audit_log` (a restaurant's log; `restaurant_id` is NOT NULL) but logged with zap — cost if wrong: add a global operator audit table later (Task 8 writes per-restaurant audit rows for operator mutations).
- Task 3: Ruling: migration 021 (unmerged, this branch only) now gives the folded-in org/restaurant a fixed id `00000000-0000-0000-0000-000000000001`, so test fixtures can scope with `dbtest.Ctx()` without a DB lookup; production code never references it — cost if wrong: none (any DB that ran the earlier 021 on this branch must be recreated; no such DB outside dev).
- Task 3: Ruling: fixture chores the app role must not be able to do (TRUNCATE, `session_replication_role`) go through `dbtest.Admin()` (owner connection, test-only package); `restro_app` gets SELECT/INSERT/UPDATE/DELETE only, no TRUNCATE (TRUNCATE ignores RLS) — cost if wrong: none.
- Task 3: Ruling: `db.New` checks connectivity with a plain connection and `RunMigrations` uses its own owner connection (not the pool), because the pool's AfterConnect `SET ROLE restro_app` cannot succeed before migration 023 has created the role — cost if wrong: none.
- Task 3: Ruling: realtime scoping is `Hub.Broadcast(ctx, ev)` stamping `Event.RestaurantID` (never serialised) plus sockets registered under the request context's restaurant (wsAuth puts the session's restaurant in the request context), instead of a separate `Hub.Register(restaurantID, client)`; in-process subscribers (guest ws) filter on `Event.RestaurantID`; a context without a restaurant reaches no socket — cost if wrong: none.
- Task 3: Ruling: auth service methods scope themselves from the actor/device (PinLogin/ListPinUsers by the device's restaurant; EnrollDevice/SaveStaff/ResetPin/ListStaff/SetLanguage by the actor's), and ResolveActor/password lookup unscope themselves, rather than relying only on the interceptor — they are called directly by tests and by other services — cost if wrong: none.
- Task 3: Ruling: `SetRestaurantScope` (used by `tenancy.CreateRestaurant`) also clears `app.bypass` for the rest of the transaction, so signup's unscoped tx becomes strictly scoped to the new restaurant after it is created — cost if wrong: none.
- Task 3: Ruling: Step 5 (web real-server suite) was not run by the implementing agent (left to the coordinator, as allowed) — cost if wrong: a regression only that suite would catch surfaces later.
- Task 4: Ruling: subscription.proto uses `enum SubscriptionPaymentMethod { SUBSCRIPTION_PAYMENT_METHOD_UNSPECIFIED/QR/BANK }` (for `PaymentReport.method` and `ReportPaymentRequest.method`) instead of the original draft's `PaymentMethod`, which clashes with billing.proto's — copied from the web repo's updated draft so the generated TS matches (coordinator's instruction) — cost if wrong: none; DB keeps 'QR'/'BANK' strings.
- Task 4: Ruling: the four protos are copied verbatim from `restaurant-management/docs/handoff/proto/` except the 3-line "PROPOSAL" header, replaced by a source note; account.proto's "ENUM ADDITIONS" comment block stays (already done in common.proto) to keep the files identical — cost if wrong: a stale comment.
- Task 4: Ruling: skeleton handlers embed the generated `Unimplemented*ServiceHandler` (so every RPC returns `connect.CodeUnimplemented`) with the service/handler split already in place (`service.go` + `handler.go` per package) — cost if wrong: none.
- Task 4: Ruling: `restaurant_notes` also gets `DEFAULT app_restaurant_id()` and the tenant RLS policy (plan was silent); the console reaches it unscoped — cost if wrong: none.
- Task 4: Ruling: `googleauth` verifies ID tokens through Google's tokeninfo endpoint (checks aud = GOOGLE_CLIENT_ID, issuer, email_verified) instead of local JWKS signature checks — no new dependency; one HTTPS call per Google sign-in, which is rare — cost if wrong: swap in a JWKS verifier behind the same `Verifier` interface.
- Task 4: Ruling: `mail.New(mail.Config{SMTPURL, From, Env}, log)` takes a small config struct rather than `*config.Config` (no mail→config import); the dev route answers JSON `{"code": "<6 digits or empty>"}` — Task 9's e2e reads `.code` — cost if wrong: trivial.
- Task 5: Ruling: `GetPendingPaymentReport` now takes the restaurant id (and omits the image column) instead of relying on RLS alone — the console calls subscription queries unscoped, where RLS filters nothing and the old query would return any restaurant's report — cost if wrong: a parallel caller of the old no-arg query fails to compile at merge (trivial fix).
- Task 5: Ruling: one PENDING report at a time is enforced by `LockRestaurant` (`SELECT … FOR UPDATE` on the restaurant row) inside the ReportPayment tx, not a partial unique index — a new migration number would collide with parallel Tasks 6–8 — cost if wrong: add a partial unique index in a later migration.
- Task 5: Ruling: `PauseInterceptor()` takes no `q` (plan said `PauseInterceptor(q)`) — the session interceptor already loads the request's restaurant row into `Actor.Restaurant` every request, so no extra query; it sits after `connecterr.Interceptor()` so its `*connecterr.Error` is rendered — cost if wrong: none.
- Task 5: Ruling: blocked procedures are every OrderService mutation (CreateOrder, AddItems, SendItems, VoidItem, MarkServed, TransferTable, MergeTables, SetGuestCount), BillingService IssueBill/IssueFullBill/SplitByItem/RecordPayment/CounterSale (there is no "PayBill"), GuestDeskService AcceptGuestOrder; CancelInvoice, MarkPrinted, previews and all reads stay open; public `SubmitGuestOrder` checks in `guest.SubmitOrder` right after `enter` — cost if wrong: edit the `blocked` map.
- Task 5: Ruling: `subscription.Load(ctx, q)` reads the restaurant from `tenant.RestaurantID(ctx)` (console: `tenant.WithRestaurant(ctx, id)` then Load); `grace_ends_at` is sent only while GRACE and `verify_by` only while unverified; exported helpers `IsPaused(r)` and `PausedError()` for other packages — cost if wrong: none.
- Task 5: Ruling: `TestSignupServicesMounted` no longer expects 501 from SubscriptionService; it checks GetSubscription answers 401 logged out (still proves it is mounted) — merge note: Tasks 6–8 edit the same map — cost if wrong: trivial merge conflict.
- Task 6: Ruling: verification codes expire after **30 minutes** (mock's `CODE_TTL_MS`), not the 15 the plan text guessed — the plan says "match mock's expiry constant" — cost if wrong: one constant.
- Task 6: Ruling: an email that is already registered is `ALREADY_USED_TRIAL` (field `email`), following the plan/spec §5.1, although the mock answers `DUPLICATE` — cost if wrong: one error constructor; the web must accept both until the mock is aligned.
- Task 6: Ruling: a password-reset request that hits the rate limit (60 s / 5 per hour) succeeds silently without sending, so the limit cannot reveal whether an account exists — cost if wrong: none.
- Task 6: Ruling: the 5th wrong code answers `TOO_MANY` (the first four `INVALID` field `code`), and every later attempt on that code — even the right one — is `TOO_MANY` until a new code is issued (ResendCode / a new reset request); the attempt is counted and committed before the comparison — cost if wrong: one comparison in `checkCode`.
- Task 6: Ruling: VerifyEmail/ResendCode work for any logged-in member of the restaurant (RequireActor) and use the restaurant's first OWNER's email, not only the owner's session — cost if wrong: swap to RequireRole(OWNER).
- Task 6: Ruling: GoogleLogin and password reset accept any **active** user with that email (operators and emailed managers included), not only restaurant owners as the mock does; unknown/inactive → NOT_FOUND (Google) / silent OK (reset request) / INVALID `code` (ResetPassword) — cost if wrong: add a role filter.
- Task 6: Ruling: an email or mobile claim is checked over the last 12 months, and an existing user with the email is ALREADY_USED_TRIAL forever; a Google signup also claims `GOOGLE:<sub>` (second signup → ALREADY_USED_TRIAL field `id_token`); a Google signup's owner name is the Google profile name, else the email's local part — cost if wrong: small.
- Task 6: Ruling: password reset, email verification and Google login write no `audit_log` row (Google login gets the normal login audit with `via = "google"`, signup `via = "signup"`/`"google signup"`) — they are account events, not restaurant mutations — cost if wrong: add audit inserts in the same tx.
- Task 6: Ruling: code mail is sent after commit and a send failure is logged, not returned (the user can resend); `account.New` gained a `*zap.Logger` and `account.NewHandler(svc, secure, crossSite)` the cookie flags — cost if wrong: none.
- Task 6: Ruling: tests were written after the implementation in the resumed session (not seen failing first) — cost if wrong: none observed; all nine target the plan's behaviours.
- Task 7: Ruling: step rules follow the mock where it is more specific than the spec: trimmed text fields, STAFF counts only active users, TABLES counts any table including inactive ones. Dismiss needs the first order and Mark*/Dismiss are OWNER-only, as the plan and spec §5.2 say, although the mock lets MANAGER do them and allows Dismiss at any time. The web shows the checklist only to the owner and offers Dismiss only after the first order, so users see no difference. Cost if wrong: small role or condition changes in `setup/service.go`.
- Task 7: Ruling: one query `GetChecklistData` returns the raw facts (flags, text checks, active item count, EXISTS for tables/PIN staff/issued invoice) and the Go side combines them into the seven steps (`setup.checklist`), so the step rules live in one small function — every subquery also filters `restaurant_id = r.id` on top of RLS — cost if wrong: none.
- Task 7: Ruling: Dismiss re-reads the checklist data inside its own transaction and writes `setup.dismissed`; Mark* are idempotent (a second call just sets the flag again and writes another audit row) — cost if wrong: duplicate audit rows on double-clicks, harmless.
- Task 7: Ruling: audit rows use `entity = 'restaurant'`, `entity_id = <restaurant id>`, actions `setup.printer_tested|cash_only|no_pan|dismissed` — cost if wrong: trivial rename.
- Task 7: Ruling: `server/signup_mount_test.go` no longer expects SetupService to answer 501; new `TestSetupServiceMounted` expects a logged-out GetChecklist to answer 401. Tasks 5/6/8 will make the same edit for their services — cost if wrong: a trivial merge conflict in that map.
- Task 8: Ruling: the checklist done count in `ConsoleListRestaurants` is computed in console.sql (same 7 rules as spec §5.2 / web `checklist.ts`; tables = active dining_tables) rather than calling Task 7's setup package, which did not exist in this worktree — cost if wrong: swap for setup's query after merge if the rules drift.
- Task 8: Ruling: console queries are prefixed `Console*` to avoid sqlc name clashes with Tasks 5–7 on merge; mutations start unscoped, then `SetRestaurantScope` to the affected restaurant inside the tx so the writes and the audit row (restaurant_id from `app_restaurant_id()`) are strictly scoped to it — cost if wrong: none.
- Task 8: Ruling: the Task 5 subscription reader and the Task 6 reset-code issuer are injected as `console.SubscriptionReader` (`For(ctx, q, restaurant, now)`) and `console.CodeIssuer` (`IssueCode(ctx, q, email, purpose)`); `server.go` wires `TODO(merge)` stubs that return an error, so in this branch alone ListRestaurants and ResetOwnerPassword fail at runtime — cost if wrong: on merge, adapt Task 5/6's real functions to these two interfaces (a few lines in server.go).
- Task 8: Ruling: every mutation locks the restaurant row, validates (`restaurant_id`/`id` parse → INVALID, missing → NOT_FOUND, ExtendTrial days ∉ {7,30} → INVALID `days`) and writes its audit row in a tx scoped to that restaurant; ResetOwnerPassword issues the code + audit in the tx and mails after commit (a mail failure leaves a valid unused code) — cost if wrong: none beyond one resend.
- Task 8: Ruling: the seeded operator is named "Restro operator" (notes show it as `by`); the service file is `console.go` (per this plan's Files list) rather than the `service.go` convention — cost if wrong: rename.
- Task 9: Ruling: the adapters, switch-on and Google button were already on the web's `feat/redesign` (from `feat/signup-backend`); this task verified them, regenerated the TS from the merged protos (comment-only diff) and added the live steps on web branch `feat/mt-t9-web` — cost if wrong: none.
- Task 9: Ruling: the web signup form now treats `ALREADY_USED_TRIAL` with field `email` (the server's answer for a registered email) like the mock's `DUPLICATE` (taken-email message on the email field + "Log in instead"); other `ALREADY_USED_TRIAL` stays on mobile — the mock was not changed — cost if wrong: one line in `problemFor`.
- Task 9: Ruling: the proto's `string.email` rule rejects an email with surrounding spaces before the service can normalise it (the Go `TestSignupEmailNormalised` calls the service directly, so it never sees protovalidate); the web real adapter now trims the email before sending (browsers' email inputs also strip it), rather than relaxing the contract — cost if wrong: a non-web client sending padded emails gets INVALID `email`.
- Task 9: Ruling: the live signup block uses the operator `ops@restro.test` / `ops-pass-123` by default (override with `RESTRO_LIVE_OPERATOR_EMAIL`/`_PASSWORD`) and also checks the 5th wrong code is `TOO_MANY` and that an operator-paused restaurant gets `SUBSCRIPTION_PAUSED` on CreateOrder but still reads its menu — no server bugs were found — cost if wrong: none.
- Task 10: Ruling: `api/.env.example` already listed every new var (added by Tasks 3–6), so Task 10 changed only CLAUDE.md, the new handoff note `docs/handoff/2027-01-01-multi-tenancy-and-signup.md` and the web spec's §8 tick (web branch `feat/mt-t9-web`) — cost if wrong: none.

# CLAUDE.md — Restaurant POS backend

Context for AI agents working in this repo. Go API for a restaurant POS (Nepal).
**One shared deployment serves many restaurants**, each isolated by a `restaurant_id`
column on every per-restaurant table plus Postgres row-level security (RLS). Owners
self-sign up (AccountService), get a 30-day trial (SubscriptionService), follow a setup
checklist (SetupService); Restro operators run the console (ConsoleService).

## Multi-tenancy (read before touching queries)
- The request context says which restaurant it acts for (`internal/tenant`:
  `WithRestaurant`, set by the auth interceptor from the session/device). The pool's
  `PrepareConn` hook stamps it on every acquired connection as `app.restaurant_id`;
  the app runs as the non-owner role `restro_app` (`SET ROLE` after connect), so the
  `tenant_isolation` RLS policies apply even with the owner's credentials.
- **A new query needs no `restaurant_id` plumbing**: INSERTs get the column from its
  default `app_restaurant_id()`, and RLS filters reads/updates. Singleton rows
  (settings, counters) are read `WHERE restaurant_id = app_restaurant_id()`, never
  `WHERE id = 1`. A context with no restaurant sees zero rows and cannot insert (fails closed).
- **A new per-restaurant table** gets `restaurant_id uuid NOT NULL DEFAULT app_restaurant_id()
  REFERENCES restaurants`, an index on it, `ENABLE ROW LEVEL SECURITY` and the same
  `tenant_isolation` policy as in `023_rls.sql` (copy it). Per-restaurant unique keys
  include `restaurant_id` (usernames, invoice numbers per restaurant/fiscal year/mode).
- **Never use `tenant.Unscoped(ctx)` outside** auth lookups (sessions, login identity,
  devices), public guest/loyalty lookups by a global code, background jobs that fan
  out over restaurants (then `tenant.WithRestaurant` per restaurant), signup, and the
  console. Unscoped code that writes must switch to the restaurant first
  (the sqlc query `SetRestaurantScope` inside the tx, as `console` does) so the audit row lands in the right restaurant.
- Realtime events carry the restaurant from the context (`Hub.Broadcast(ctx, ev)`);
  a socket only gets its own restaurant's events.
- PAUSED restaurants (trial/grace over, or paused by an operator) get
  `SUBSCRIPTION_PAUSED` on new orders and bills only (`subscription.PauseInterceptor`).
- Migrations run as the owner role; migration 023 creates `restro_app` (the owner must
  be allowed to `CREATE ROLE`, or an admin creates it once). Since 026 every RLS table
  is `FORCE ROW LEVEL SECURITY` (the owner is filtered too): a later migration that
  changes tenant rows must `SET LOCAL app.bypass = 'on'` first. A new view over tenant
  tables needs `WITH (security_invoker = true)`, or it reads every restaurant.
- Connect **directly** to Postgres, never through a transaction-mode pooler (Neon
  `-pooler` hosts are refused at boot): the scope lives on the connection.
- `RUNTIME_ENV` defaults to `prod`; set `RUNTIME_ENV=dev` locally for the dev-only
  `/api/dev/last-code` route and non-Secure cookies. Tests: fixtures that need
  owner powers (TRUNCATE) use `dbtest.Admin()`.

## Stack
Go 1.26 · **ConnectRPC** (connect-go) over **Echo** · PostgreSQL 17 · pgx/v5 ·
**sqlc** · **Tern** migrations (embedded, auto-applied on boot) · **buf** +
**protovalidate** · zap · argon2id · coder/websocket.

This follows the One Accord boilerplate (handler→service→db split, sqlc, Tern, zap,
typed errors, graceful shutdown) with ConnectRPC as the transport instead of REST:
the `proto/` contract is the source of truth for both frontends (web + mobile).

## Layout (do not flatten)
```
proto/                         # buf module: the API contract (.proto) + websocket-events.md
  restaurant/v1/*.proto
buf.gen.yaml                   # proto -> api/gen (Go), web generates its own TS
api/
  cmd/api/main.go              # wiring + graceful shutdown; seeds first owner from env
  internal/
    config/                    # env-loaded Config
    db/                        # pgx pool + Tern runner; db/sqlc/ is GENERATED
    connecterr/                # service errors -> connect.Error + machine-readable ErrorInfo
    realtime/                  # in-process websocket hub (server->client pokes only)
    server/                    # Echo bootstrap, middleware, mounts Connect services under /api
    tenant/ tenancy/           # request → restaurant scope; orgs/restaurants/memberships
    <domain>/                  # auth, account, subscription, setup, console, menu, orders, billing, ...
      service.go               #   business logic: owns rules, DB access, errors, audit
      handler.go               #   thin Connect impl: proto <-> service, cookies
      middleware.go            #   (auth) session-loading interceptor
  db/migrations/*.sql          # Tern (up ---- create above / drop below ---- down)
  db/queries/*.sql             # sqlc source
  gen/                         # buf-generated Go (committed)
  sqlc.yaml
deploy/                        # docker-compose, Caddy (later)
```

## Conventions
1. **Contract first.** New feature → write/agree the `.proto` in `proto/restaurant/v1/`,
   `make gen`, then implement. The generated Go service interface drives the handler.
2. **Handler/service/db split.** Handlers parse the proto request, call the service,
   convert the result back to proto, set cookies. No business logic or DB in handlers.
   Services own rules, DB access and errors. No SQL in Go — only via sqlc.
3. **sqlc only.** Add queries to `db/queries/*.sql`, run `make gen`. Never edit `internal/db/sqlc/`.
4. **Money is integer paisa; rates are basis points.** Totals/VAT/service-charge are
   computed server-side only. Round half-up once, at invoice level.
5. **Errors.** Services return `*connecterr.Error` (constructors in `internal/connecterr`),
   which the interceptor renders as a `connect.Error` + a machine-readable `ErrorReason`
   detail. Clients branch on the reason (`STALE_VERSION`, `ITEM_86D`, `MANAGER_APPROVAL_REQUIRED`…),
   never on message text. A bare `Unauthenticated` carries no reason (→ web redirects to login).
6. **Audit in the same transaction.** Any void/discount/cancel/reprint/menu-or-price
   change/86/login/settings change writes an `audit_log` row inside the same tx (use
   `pool.Begin` + `q.WithTx(tx)`). Never a second connection.
7. **Optimistic locking.** Mutable aggregates have a `version`; destructive/structural
   commands carry `base_version` and are rejected with `STALE_VERSION` on mismatch.
8. **Idempotency.** Order commands carry a client UUID recorded in `processed_commands`;
   retries return the original result.
9. **Immutability.** Issued invoices never UPDATE/DELETE except status→CANCELLED and
   print_count — enforced by a DB trigger, not only app code.
10. **Logging.** Structured zap only. Log at boundaries (service error paths), not hot loops.
11. **Migrations.** One concern per file; always write a working `down`; never edit a
    merged migration — add a new one. sqlc reads the up DDL (it ignores the down section).
12. **Config.** New env var → add to `api/.env.example` in the same change.

## Add an RPC
1. Add the message/method to the relevant `proto/restaurant/v1/*.proto`; `make gen`.
2. Add logic to `internal/<domain>/service.go`.
3. Implement the generated handler method in `internal/<domain>/handler.go`.
4. Mount the service in `internal/server/server.go` (once per service).
5. Add a test.

## Add a table
1. `make new name=add_<entity>_table`, edit up + down.
2. Add queries to `db/queries/<entity>.sql`; `make gen`.
3. `make dev` (or a test) applies it — migrations also auto-apply on boot.

## Testing
`make test` (= `go test -p 1 ./...`). Pure logic (money/VAT/BS-date, hashing) → fast
table-driven unit tests. DB-backed behaviour → integration tests gated by
`TEST_DATABASE_URL` (they `t.Skip` without it); `-p 1` serializes them so packages
don't race on the shared database. CI runs both against a Postgres service.

## Real-time
One websocket endpoint `/api/ws`, in-process hub, server→client pokes only
(`{"type","id","version"}`). No mutations over the socket — clients refetch via
Connect on every event and on reconnect. Catalogue: `proto/websocket-events.md`.

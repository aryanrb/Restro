# Multi-tenancy and self-signup — handoff (2027-01-01)

Branch `feat/multi-tenancy` (plan: `docs/superpowers/plans/2027-01-01-multi-tenancy-and-signup-backend.md`, decisions in its Rulings log).

## What changed

- **One shared deployment, many restaurants.** Migrations 021–024: orgs, restaurants, memberships and email identity (021); `restaurant_id` on every per-restaurant table, defaulting from `app_restaurant_id()` (022); row-level security with the `tenant_isolation` policy on each tenant table and the non-owner role `restro_app` (023); signup/subscription/setup/console tables (024).
- The existing restaurant's data folds into a default restaurant (fixed id `00000000-0000-0000-0000-000000000001`) on migration; nothing changes for it.
- Request scoping: the auth interceptor puts the session's (or enrolled device's) restaurant in the context; the pool stamps it on every connection (`internal/tenant`). See `CLAUDE.md` → "Multi-tenancy" for the rules on new queries and `tenant.Unscoped`.
- New services: `AccountService` (signup, email verification, password reset, Google sign-in), `SubscriptionService` (trial → grace → paused, payment reports), `SetupService` (7-step checklist), `ConsoleService` (Restro operators: restaurants, payments, trial extension, pause, notes, owner password reset).
- PAUSED restaurants get `SUBSCRIPTION_PAUSED` on new orders and bills only; reads, settings, kitchen and subscription RPCs keep working.
- Login accepts an email (global identity) or a username (resolved within the enrolled device's restaurant).

## New environment variables (all in `api/.env.example`)

| Var | Default | Notes |
|---|---|---|
| `DB_APP_ROLE` | `restro_app` | Role the pool `SET ROLE`s to after connecting |
| `SIGNUP_ENABLED` | `true` | `false` turns off public Signup / GoogleSignup |
| `MAIL_FROM` | `Restro <no-reply@restro.com.np>` | Sender of code emails |
| `SMTP_URL` | empty | Empty → codes only logged (dev: `GET /api/dev/last-code?email=`) |
| `GOOGLE_CLIENT_ID` | empty | Empty → Google RPCs answer failed_precondition |
| `SEED_OPERATOR_EMAIL` / `SEED_OPERATOR_PASSWORD` | empty | First Restro operator, created on boot when none exists |

## How to deploy

1. Take a Neon backup/branch first. Migrations 021–024 run on boot and rewrite every tenant table (add column, backfill, RLS).
2. Migrations run as the **owner** role in `DATABASE_URL`. Migration 023 creates `restro_app NOLOGIN` and grants it to the owner. **Neon:** the owner role must be allowed to `CREATE ROLE` (Neon's default `neondb_owner` normally has CREATEROLE — check). If it cannot, an admin runs `CREATE ROLE restro_app NOLOGIN; GRANT restro_app TO <owner>;` once before deploying.
3. The app then `SET ROLE restro_app` on every pooled connection, so RLS applies although it connects with the owner's credentials. Don't give `restro_app` BYPASSRLS or TRUNCATE.
4. Set `SEED_OPERATOR_EMAIL`/`SEED_OPERATOR_PASSWORD` for the first deploy, then remove the password from the environment.
5. `RUNTIME_ENV` must not be `dev` in production (the dev route serves the last code per email); unset means `prod`.
6. `DATABASE_URL` must be the direct connection, not a pooler (the server refuses `-pooler` hosts): RLS scope is per connection.
6. Deploy the backend before the web app that switches signup on.

## Still needed before launch (spec §8)

SMTP credentials (`SMTP_URL`), a Google OAuth web client id (`GOOGLE_CLIENT_ID` on the API, `NEXT_PUBLIC_GOOGLE_CLIENT_ID` on the web), Restro's own payment details (QR/bank) shown on the subscription page, and the marketing site's `/go/trial/` link pointed at the web app's `/signup/`.

## Testing

- Go: `cd api && TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5433/restro_test?sslmode=disable go test -p 1 ./...` (local Postgres only, never the Neon URL in `api/.env`).
- Live web suite (restaurant-management `web/`): start the API with `RUNTIME_ENV=dev SEED_OWNER_USERNAME=owner SEED_OWNER_PASSWORD=owner123 SEED_OPERATOR_EMAIL=ops@restro.test SEED_OPERATOR_PASSWORD=ops-pass-123` on a fresh local DB, then `RESTRO_LIVE_API=http://localhost:<port>/api npx vitest run src/lib/api/real/live.e2e.test.ts`.

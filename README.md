# Sales System API

Backend API for the **I GEAR GEEK Sales CRM**: powers the [`sales-system`](https://bitbucket.org/i-gear-geek/sales-system) Nuxt 3 frontend, replacing its client-side mock data resource by resource.

Implements the contract defined in [`biz_spec/api-system-spec.md`](biz_spec/api-system-spec.md), which is the source of truth for every route, request/response shape, and role.

## Tech stack

- **Go 1.26** + [Fiber v2](https://gofiber.io/) (HTTP framework)
- **GORM** + `gorm.io/driver/postgres` (ORM)
- **PostgreSQL** (database)
- **golang-jwt/jwt/v5** (auth) + bcrypt (password hashing)

`go.mod`'s `go` directive pins a specific patch version (not just `1.26`) deliberately: Go's `GOTOOLCHAIN=auto` (default since 1.21) then auto-fetches that exact patch for anyone building the repo, local or CI, which is how stdlib security fixes actually reach every environment without each one needing to separately upgrade its installed `go` binary. Bump it whenever `govulncheck` (run in CI, see below) reports a fixed-in version ahead of what's pinned.

## Project layout

```
cmd/api/            entrypoint: config load, DB connect/migrate, admin seed, Fiber app
cmd/rules-contract/ prints the rules contract (contracts/rules.json)
internal/
  marketing/        marketing mode's formulas and rules (pure functions)
  config/           env var loading
  database/         GORM connection + AutoMigrate
  models/           GORM models, one file per resource
  middleware/       JWT auth + RBAC middleware
  handlers/         one file per resource, HTTP handlers
  routes/           route registration (/api/v1/...)
  utils/            response envelopes, pagination, JWT, password hashing, uploads
  testutil/         test harness (isolated test DB + in-process Fiber app)
tests/              integration test suite (black-box, via internal/testutil)
contracts/          rules.json: the rules the frontend mirrors, generated from the code
biz_spec/           api-system-spec.md: the API contract this repo implements
```

## Getting started

### Prerequisites

- Go 1.26+
- PostgreSQL (locally via Homebrew, or `docker-compose up -d` using the provided `docker-compose.yml`)

### Setup

```sh
cp .env.example .env      # adjust DB_* / JWT_SECRET as needed
go run ./cmd/api
```

On first run in development, the demo data includes `dev.admin@igeargeek.com` (an Admin) and other staff accounts, all with password `Password123!`: password sign-in is on by default in development. Set `INITIAL_ADMIN_EMAIL` instead to start from your own Google account.

Migrations run automatically on boot via `database.AutoMigrate`: no separate migration step needed for local dev.

**Demo data**: whenever `APP_ENV=development` (the default) and the `companies` table is empty, the server also seeds a small realistic chain of sample records; 3 Companies, 6 Contacts, 6 Prospects (spanning every status incl. one already Converted), 5 Leads, 6 Deals (one per pipeline stage), 6 Tasks, and 2 Projects, plus 3 staff accounts (Sales Rep/Sales Manager/Marketing, password `Password123!`) so assignee dropdowns aren't just the Admin. This is purely for local visual checking (`seedDemoData` in `cmd/api/main.go`); it never runs outside `development`, and it's idempotent: once any Company exists (including a real one you created by hand), it no-ops on every future boot.

### Environment variables

See [`.env.example`](.env.example). Notable ones:

| Var | Purpose |
|---|---|
| `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME`, `DB_SSLMODE` | Postgres connection |
| `JWT_SECRET` | HMAC secret for signing tokens: **must** be overridden outside local dev; the server refuses to boot with the default value whenever `APP_ENV` is anything other than `development` (deny-by-default, a misspelled/unset `APP_ENV` fails closed instead of silently booting with a guessable secret) |
| `JWT_EXPIRY_HOURS` | How long a sign-in lasts, in hours (default `24`; `0`, negative or malformed falls back to `24`). Kept short because a stolen token bypasses Google's 2-Step Verification; after it expires the user signs in with Google again. |
| `CORS_ORIGINS` | Comma-separated allow-list of origins. Defaults to `*` (any origin) for local dev; the server refuses to boot with `*` whenever `APP_ENV` is anything other than `development`, same deny-by-default reasoning as `JWT_SECRET` above: set an explicit allow-list in every other environment |
| `PORT` | HTTP listen port (default `8080`) |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM` | Outbound mail server for the Task due-date reminder emails. Optional; if `SMTP_HOST` is left unset, email is disabled: the server logs that once at startup and every send silently no-ops (no per-message log lines, no errors), while alerts still reach people in-app (Notification Rules create Tasks, `GET /notification-log`). Set all five in production to actually deliver reminder emails. `internal/utils/mailer.go` requires and verifies TLS (implicit TLS on port 465, STARTTLS otherwise); it refuses to send rather than falling back to a plaintext connection if the server doesn't offer either. |
| `DBD_REGISTRY_URL` | Department of Business Development open data endpoint for the Company registry lookup (`GET /companies/registry-lookup`, `POST /companies/:id/registry/refresh`; `internal/registry`). Defaults to `https://openapi.dbd.go.th/api/v1/juristic_person` (public, no key). Called server-side only, cached 24 h per tax ID and spaced 250 ms apart. Set it empty to switch lookups off; every lookup then answers `503 REGISTRY_UNAVAILABLE` and users fill Company details by hand. |
| `GOOGLE_CLIENT_ID` | OAuth 2.0 **Web application** client ID for "Sign in with Google" (Google Cloud Console → APIs & Services → Credentials; add the frontend's origin, e.g. `https://crm.example.com` and `http://localhost:3000`, under *Authorized JavaScript origins*). Empty (default) switches Google sign-in off, with `PASSWORD_LOGIN_ENABLED` also off nobody can sign in, and the server warns at boot. No client secret is needed: the API only verifies the ID token. |
| `GOOGLE_HOSTED_DOMAIN` | The only Google Workspace domain allowed to sign in with Google (default `igeargeek.com`, checked on the token's `hd` claim). Set empty to allow any Google account; it must still match an existing, active user's email. |
| `TZ` | The server's local time zone (e.g. `Asia/Bangkok`, the Docker image's default). Business-day logic uses it: the Overview Pipeline's "today" and period bounds, and the weekly digest's Monday 08:00 send and week boundaries. The binary embeds the tz database, so any IANA name works on the alpine image. |
| `APP_URL` | The frontend's public base URL (e.g. `https://crm.example.com`), used to link from emails back into the app: currently the weekly Overview Pipeline digest (FR-CRM-124), which goes out every Monday from 08:00 server-local time to active Admins/Sales Managers while the CRM Settings switch is on: always in the notification bell, and by email when SMTP is configured. Optional: the email just omits the link when unset. |
| `STORAGE_BACKEND` | `local` (default) or `s3`, where Quote/Contract/Attachment uploads are stored. See [`biz_spec/s3-migration-plan.md`](biz_spec/s3-migration-plan.md). |
| `S3_BUCKET`, `S3_REGION`, `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY` | Required when `STORAGE_BACKEND=s3`: the app fails fast at boot if any is missing rather than erroring on the first upload. |
| `S3_ENDPOINT`, `S3_FORCE_PATH_STYLE` | Optional: set for an S3-compatible provider other than AWS (Cloudflare R2, Backblaze B2, MinIO); leave both unset/`false` for real AWS S3. |
| `TRUSTED_PROXIES` | Comma-separated IPs/CIDRs of the reverse proxies in front of the app, whose `X-Forwarded-For` the login rate limiter believes (read right to left, skipping trusted hops: `internal/clientip`). Unset: on Railway (detected via its `RAILWAY_ENVIRONMENT*` vars) it defaults to the private ranges `10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7`; anywhere else nothing is trusted and callers are keyed by socket address. `none` trusts nothing explicitly. If the server logs `ignoring X-Forwarded-For from untrusted peer <ip>`, your proxy isn't covered: add that address, or every caller shares one login bucket. |
| `PASSWORD_LOGIN_ENABLED` | `true` turns on email + password sign-in. Defaults to `true` when `APP_ENV=development`, `false` otherwise. When off: `POST /auth/login` and `/auth/change-password` answer `403 PASSWORD_LOGIN_DISABLED`, Admins can't assign passwords, new users get none, and the must-change-password gate is skipped; everyone signs in with Google. Setting it to `true` is the way back in if Google sign-in breaks; users with no password then need one set by an Admin. The server logs a warning on every boot while it is `true` outside development, so turn it off again once Google works. |
| `INITIAL_ADMIN_EMAIL` | The `@igeargeek.com` Google account made the first Admin when the `users` table is empty (first boot only). It has no password: sign in with Google. Unset on an empty database: nobody can sign in, and the server warns at boot. |
| `DB_MAX_OPEN_CONNS`, `DB_MAX_IDLE_CONNS`, `DB_CONN_MAX_LIFETIME`, `DB_CONN_MAX_IDLE_TIME` | Postgres connection-pool limits per instance (defaults `25`, `10`, `30m`, `5m`; durations in Go syntax). Keep replicas × `DB_MAX_OPEN_CONNS` under the server's `max_connections`. |
| `OPEN_API_KEY_FAILURE_LIMIT` | Refused API keys allowed per client IP per 10 minutes before `/open` answers `429` without a database lookup (default `20`, `0` = off). |
| `BACKUP_S3_BUCKET`, `BACKUP_S3_REGION`, `BACKUP_S3_ACCESS_KEY_ID`, `BACKUP_S3_SECRET_ACCESS_KEY` (+ optional `BACKUP_S3_ENDPOINT`, `BACKUP_S3_FORCE_PATH_STYLE`) | Only for `./api storage-backup`: the second bucket uploads are copied to. |
| `WEBHOOK_ALLOW_PRIVATE_URLS` | `true` lets outbound webhooks use plain-http URLs and reach loopback/private addresses (for a local receiver). Defaults to `true` when `APP_ENV=development`, `false` otherwise: leave it off in production so a subscription can't be pointed at internal services. |

### Task due-date reminders

A background goroutine (`internal/notifier`) polls every 15 minutes for pending Tasks whose `due_date` has passed and haven't been notified yet, and emails the assignee (via `SMTP_*` above) with the task title, due date, and related Deal/Contact/Company name when resolvable. Each task is marked with `notified_at` after sending so the reminder only goes out once. A failed send is logged and does not block other tasks' reminders; with SMTP unset, sends no-op silently (logged once at startup, see `SMTP_HOST` above) and tasks are still marked, so turning SMTP on later doesn't email a backlog.

Admin-configurable Notification Rules (`/admin/notification-rules`, `internal/notifier/workflow_rules.go`) run on the same interval and, besides emailing, create a Task for the record's owner (`create_task`, default on), so every alert reaches someone in-app even with SMTP off. Each firing is recorded in `notification_logs` (also listed by `GET /notification-log`), which is what stops it firing twice. The same pass, and the writes that settle an alert, close the Tasks whose reason is gone (`internal/alerts`).

## Testing

```sh
go test ./...
```

Tests run against a separate `sales_system_test` database (created automatically if missing; set `TEST_DB_NAME` to give a second checkout its own) via an in-process Fiber app: no real network listener, and the shared dev database is never touched. Coverage focuses on auth, RBAC/ownership enforcement, and the specific data-integrity behaviors called out in the spec (partial updates not clobbering omitted fields, soft- vs hard-delete semantics, audit logging on sensitive actions). CI (`.github/workflows/ci.yml`, Go 1.26) runs `go build`, `go vet` and `go test ./... -race` against a Postgres 16 service, golangci-lint (v2.12 line), `govulncheck` v1.8.0 (see the note on `go.mod`'s pinned patch version above) and builds the Docker image and boots it against Postgres as a smoke test. To lint locally, install golangci-lint with Go 1.26 (`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2`): a binary built with an older Go refuses a `go 1.26.x` module.

## API overview

All routes are prefixed `/api/v1`. Auth is a Bearer JWT (`Authorization: Bearer <token>`), obtained via `POST /auth/login`.

Resources: Auth & Users, Leads, Prospects, Companies, Contacts, Deals, Activities, Tags, Quotes, Payments, Tasks, Contracts, Products & Customer-Products, Projects, Marketing mode (content board, social results, research), Reports, Audit log, Dashboard aggregate. See `biz_spec/api-system-spec.md` for the full endpoint list, request/response shapes, filters, and per-endpoint status (🟢 required / 🔜 planned).

In development (`APP_ENV=development`), a browsable Swagger UI is also served at `GET /swagger/index.html`, generated from `@`-annotated handler doc comments, which cover most routes (see `docs/embed.go` for the regen command). `biz_spec/api-system-spec.md` remains the complete, authoritative reference.

Updates: `PUT` replaces the whole record; `PATCH /leads|prospects|deals|companies|contacts|tasks/:id` changes only the keys sent (absent keeps, `null` clears) with the same checks as `PUT` (spec §1.6).

**Rules contract.** The rules the frontend mirrors (campaign types, lead scoring metadata, VAT, upload limits, quote transitions, role lists) are generated from the code into `contracts/rules.json` and served at `GET /meta/rules` (spec §1.8). After changing one of them, run `go run ./cmd/rules-contract > contracts/rules.json` and commit the file; `go test ./internal/rulescontract` fails until you do.

`POST /auth/login` is rate-limited to 10 attempts/minute per client IP (resolved from `X-Forwarded-For` behind Railway's proxy, falling back to the raw connection address for local/direct connections); see `internal/routes/routes.go`.

### Open API (external integrations)

A separate `X-API-Key`-authenticated surface under `/open/*` lets the expense system, the marketing system and operations' project tracker work with the CRM without a staff login: Companies, Contacts, Projects, Products, Prospects, Leads, Campaigns, Tasks and Activities (list/create/get/update, plus Prospect/Lead status moves and Prospect convert), read-only Deals with their quotes, contracts, payments and payment schedules, selected reports, external id mapping (`/open/external-refs`) and marketing consent. Each key has **scopes** (presets `expense`, `marketing`, `operations`) and acts as an Admin-designated staff user whose role still applies: a scope never lifts a role gate. Keys issued before scopes existed keep exactly their old access. Admins issue and revoke keys under **Settings → API Keys** or `/admin/api-keys`, and register **outbound webhooks** (signed, retried; `/admin/webhooks`) so those systems hear about changes instead of polling. See [`docs/OPEN_API_GUIDE.md`](docs/OPEN_API_GUIDE.md) for the integrator manual, [`docs/OPEN_API_USE_CASES.md`](docs/OPEN_API_USE_CASES.md) for per-system flows, and `biz_spec/api-system-spec.md` §8.9 for the contract.

### Roles (§1.7 of the spec)

| Role | Access |
|---|---|
| **Admin** | Full access to every resource, including Users and Product Catalog |
| **Sales Rep** | Full CRUD on records assigned to them or unassigned, including Prospects; may assign records only to themselves; read access to teammates' records; read access to `/audit-log` restricted to Deal stage-change history only |
| **Sales Manager** | Same as Sales Rep, plus read access to all reps' data, all `/reports/*`, and deal reassignment; its own `/audit-log` access also includes Deal `reassigned`/`bulk_reassigned` history, not just stage changes. Admin and Sales Manager alone get bulk actions, Trash/Restore, exports, Company/Contact delete and merge (`managerRoles`) |
| **Production** | Write access to *only* `status` and `production_reference` on `Project` records; `403` on Leads, Prospects, Companies, Contacts and Deals, and can't be an `assigned_to` |
| **Marketing** | Full CRUD on Prospects (the pre-Lead marketing funnel: `/prospects`) they're assigned to or unassigned, same ownership model Sales Rep has for Leads. Also the same Lead/Company/Contact/Deal access as Sales Rep (the shared `salesPipelineRoles` gate, which also backs `GET /pipeline/overview`); no `/reports/*`, bulk actions, exports or Trash. |

RBAC is enforced server-side on every route; never rely on the frontend hiding a button (NFR-001).

## Deploying to Railway

The repo builds via the included `Dockerfile` and `railway.toml` (health check at `GET /health`, restart-on-failure). Steps:

1. **Create the Railway project** and add a **PostgreSQL** plugin: Railway injects `DATABASE_URL` automatically, which `internal/config`/`internal/database` prefer over the discrete `DB_*` vars, so no extra DB wiring is needed.
2. **Connect the repo.** Railway's native git auto-deploy only supports GitHub; this repo lives on Bitbucket, so either:
   - Mirror the repo to GitHub and connect that, or
   - Deploy via the [Railway CLI](https://docs.railway.app/guides/cli) (`railway login && railway link && railway up`) run locally or from a Bitbucket Pipeline (`railway up --service <name>` using a `RAILWAY_TOKEN` repo variable) on every push to `main`.
3. **Set environment variables** on the service (Railway dashboard → Variables): `JWT_SECRET` (required, a real secret, not the default), `APP_ENV=production`. Leave `JWT_EXPIRY_HOURS` unset for the 24-hour default. Leave `PORT` unset: Railway injects it and `config.Load()` already reads it.
4. **File uploads** (Quote PDFs, signed Contracts, Attachments) need durable storage: Railway's filesystem is wiped on every redeploy, and the server logs a `WARNING` at boot while uploads would be lost:
   - **S3 (what production uses):** add a bucket (Railway's own buckets, AWS S3, Cloudflare R2, Backblaze B2, anything S3-compatible) and set `STORAGE_BACKEND=s3` plus the `S3_*` vars on the API service. On Railway the bucket's variables can be referenced, e.g. `S3_BUCKET=${{AWS_S3_BUCKET_NAME}}`. The app refuses to boot if one is missing. If uploads fail with a bucket/host error, set `S3_FORCE_PATH_STYLE=true`.
   - **Or a [Railway Volume](https://docs.railway.app/reference/volumes)** mounted at `/app/uploads` with `STORAGE_BACKEND=local`: single instance only. The image runs as the non-root `app` user and Railway mounts volumes root-owned, so confirm an upload works after attaching it (`RAILWAY_RUN_UID=0` is Railway's documented workaround).

   See [Uploaded files](#uploaded-files) below for how downloads, deletes, cleanup and backups work.
5. **First deploy**: the app auto-runs `AutoMigrate`. Set `GOOGLE_CLIENT_ID` and `INITIAL_ADMIN_EMAIL` (your Google Workspace address) first: on an empty `users` table that account becomes the first Admin, and you sign in with Google. Also set `TRUSTED_PROXIES` if the logs show `clientip: ignoring X-Forwarded-For from untrusted peer` (otherwise every caller shares one login rate-limit bucket).
6. **Frontend**: the `sales-system` Nuxt app builds to a static SPA (`ssr: false`); Railway can serve it too (small Dockerfile + static file server, or Nixpacks auto-detection), but S3+CloudFront/Vercel/Netlify are typically simpler/cheaper for a pure static build. Whichever host you pick, set its `API_URL` build-time env var to this service's Railway-issued domain (or custom domain once attached).

## Uploaded files

- **Downloads** (`GET /uploads/:key`) are served only through the record the file belongs to (Attachment, uploaded Quote, signed Contract) and only to users who can see that record: `403` otherwise, `404` for a file no record points to or whose Deal is deleted. They carry the original file name; PNG/JPEG open inline for preview.
- **Deletes:** deleting an Attachment or an uploaded Quote also deletes its file (best-effort; a failure is logged). Files of trashed Deals/Companies/Leads are kept so a restore brings them back.
- **`./api storage-cleanup`** (run in the deployed container, e.g. `railway ssh`): reports files no record points to; `-apply` deletes them, `-v` lists them. Only API-made keys older than 24 h (`-min-age`) are ever touched.
- **`./api storage-backup`**: copies every upload the backup bucket (`BACKUP_S3_*`, a different bucket, ideally another provider or account) doesn't have yet. Run it on a schedule, e.g. a Railway cron service from this repo with start command `./api storage-backup`. It never removes anything from the backup, so deleted files stay recoverable; `-mirror` also removes backup files no longer in storage: run that on your retention schedule (e.g. monthly) so PDPA erasures reach the backup too. Needs no database; back up Postgres as well, since a file is only reachable through its record.
- S3 calls time out (upload 1 min, download 2 min, delete 15 s) instead of hanging a request.

## Notes for contributors

- `AdminUser.role` is `Admin | Sales Rep | Sales Manager | Production | Marketing` in both frontend and backend (`models.ValidRoles`).
- File uploads go through the `utils.Storage` interface (`internal/utils/storage.go`; one file per backend: `storage_local.go`, `storage_s3.go`, `storage_memory.go` for tests). Every backend's `Save` is the shared `saveUpload` (validate, new key, `PutKey`). Handlers and the `/uploads/:key` route (`handlers.FileHandler`) never talk to disk or S3 directly. Accepted extensions are allow-listed (`.pdf .png .jpg .jpeg .doc .docx .xls .xlsx .csv`) and the bytes are sniffed; nothing a browser would execute, since files are served from this API's own origin.
- `AutoMigrate` runs on every boot; fine for dev, but consider gating it behind a flag or a separate migration step before running multiple replicas in production. It also backfills the `companies.domain` column (used for indexed import dedup) for any pre-existing row missing it: idempotent, only touches rows where `domain` is still empty, so it's a no-op after the first boot post-upgrade. A data migration that can't tell from the data whether it has already run (e.g. the Kanban card `position` backfill, since 0 is also a real position) goes through `database.runOnce` instead, which records it in the `data_migrations` table so it never runs again.
- `GET /{resource}/export` (and `GET /payments/export`) streams its CSV response 500 rows at a time (`exportStream` in `internal/handlers/export.go`: `LIMIT`/`OFFSET` over an `ORDER BY` that must end in `id`) rather than buffering the full result set in memory; safe for large tables, but note that once the first batch has been validated and streaming begins, a failure partway through can only be logged server-side and cut the response short (the `200` and any bytes already sent can't be un-sent); this is an inherent limitation of streamed HTTP responses.
- Two handlers cache in an in-process map for correctness/performance (`internal/middleware`'s `must_change_password` cache and `internal/handlers/dashboard.go`'s `GET /dashboard/summary` cache, both with short TTLs and explicit invalidation on writes within the same process). Fine for a single Railway replica; running multiple replicas would need these moved to a shared store (e.g. Redis) since each replica's cache is currently independent and can briefly disagree with the others.
- [`biz_spec/api-system-spec.md`](biz_spec/api-system-spec.md) is the living API contract: keep it in sync with the code in the same PR that changes a request/response shape or adds an endpoint, and add a [`CHANGELOG.md`](CHANGELOG.md) entry alongside it.

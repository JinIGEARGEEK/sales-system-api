# API System Specification: I GEAR GEEK Sales CRM

**Companion document to:** `feature-spec.md` (business requirements), `user-story.md` (role acceptance criteria), `design-system.md` (frontend conventions)
**Purpose:** The contract for this backend API. This document was originally written when the frontend (`sales-system`) was still 100% client-side mock data with no real backend at all; that's no longer the state of either repo (20+ merged PRs, a working Go/Fiber API, and a frontend wired up against it resource by resource). It's kept up to date as a living reference for the current contract rather than as a forward-looking build spec.
**Audience:** Backend/frontend engineers (and AI coding agents) working against this API.
**Version:** 1.8 (Open API, `X-API-Key`-authenticated `/open/companies`/`/open/contacts` for external integrations, `/admin/api-keys` management; see `CHANGELOG.md`)
**Date:** 2026-09-11

> **Status legend** (mirrors `feature-spec.md`'s legend, applied per endpoint):
> 🟢 **Required now**: replaces an existing mock Pinia store; needed to take this frontend off mock data as-is.
> 🔜 **Planned**: supports a `feature-spec.md` requirement that isn't built in the frontend yet either (Quotes CRUD, Contracts, Products/Projects, RBAC enforcement, audit log). Build after the 🟢 set; the frontend will grow into these.

---

## บทบาทผู้ใช้และกรณีการใช้งาน (สรุปภาษาไทย)

> สรุปสั้น ๆ สำหรับทีม Backend ก่อนเข้าสู่รายละเอียดสัญญา API ด้านล่าง: ดูรายละเอียดเต็มที่ `feature-spec.md` และ `user-story.md`

### บทบาทผู้ใช้ (ใช้กำหนดสิทธิ์ระดับ API: ดูรายละเอียดที่ §1.7)

| บทบาท | สิทธิ์การเข้าถึง API โดยสรุป |
|---|---|
| **แอดมิน (Admin)** | เข้าถึงได้ทุก Resource รวมถึง Users, Tags และ (เมื่อสร้างแล้ว) Product Catalog / การตั้งค่า Pipeline |
| **เซลล์ / ผู้ดูแลลูกค้า (Sales Rep / Account Manager)** | CRUD เต็มรูปแบบบน Leads/Companies/Contacts/Deals/Activities/Tasks/Quotes/Payments/Prospects ที่ตนรับผิดชอบหรือยังไม่มีผู้รับผิดชอบ อ่านข้อมูลของเพื่อนร่วมทีมได้ ตั้งแต่ 2026-09-08 อ่าน `/audit-log` ได้เพิ่มเติมแต่ถูกจำกัดเฉพาะประวัติการเปลี่ยน Stage ของ Deal เท่านั้น (§8.5) |
| **หัวหน้าทีมขาย (Sales Manager)** | เหมือนเซลล์ แต่เพิ่มสิทธิ์อ่านข้อมูลของทุกคนในทีมและทุก endpoint ใน `/reports/*` รวมถึงการโยกย้าย Deal และ `/audit-log` ที่ถูกจำกัดเฉพาะประวัติของ Deal เท่านั้น แต่กว้างกว่า Sales Rep เล็กน้อย: เห็นทั้งการเปลี่ยน Stage และประวัติการโยกย้าย (`reassigned`/`bulk_reassigned`) ด้วย (§8.5) |
| **ทีม Production (สิทธิ์จำกัด)** | เขียนได้เฉพาะ `status` และ `production_reference` ของ `Project` เท่านั้น (§8.3): Leads (ยกเว้นการอ่านทีละรายการ)/Prospects/Companies/Contacts/Deals ถูกบล็อกที่ route (`403`) และไม่สามารถเป็นผู้รับผิดชอบ (`assigned_to`) ของ Record ใดได้ |
| **ทีม Operation (สิทธิ์จำกัด)** | ทีมที่ส่งมอบงานที่ขายแล้ว แก้ไข `Project` ได้เฉพาะ `status`/`production_reference` เหมือน Production ปิดงานได้ (`POST /projects/:id/complete`) แนบไฟล์ได้เฉพาะ Project และรับมอบหมาย Task ได้ แต่เป็นผู้รับผิดชอบ Deal/Lead/Prospect ไม่ได้ |
| **ทีม Marketing** | ดูแล Prospect (§3a) เป็นหลัก และมีสิทธิ์เทียบเท่า Sales Rep บน Leads/Companies/Contacts/Deals (FR-CRM-123): ยกเว้น bulk/trash/restore/export/merge และรายงาน ซึ่งเป็นของ Admin/Sales Manager เท่านั้น |

### กรณีการใช้งานที่ผูกกับ Endpoint จริง (ตัวอย่าง)

- **เซลล์ปิด Deal สำเร็จ** → เรียก `PATCH /deals/:id/stage` ด้วย `{ stage: 'Won' }` → ฝั่ง frontend สร้างงานติดตาม (Task) อัตโนมัติผ่าน `POST /tasks` ทันที (ดู §7.6) โดยยังไม่ผูกกับ CustomerProduct เนื่องจาก Product Catalog ยังไม่ถูกสร้าง (§8.2)
- **เซลล์ดูงานติดตามทั้งหมดของตน** → เรียก `GET /tasks?status=pending` (ไม่ระบุ `related_type`/`related_id`) เพื่อรวมงานจากทุก Deal/Contact/Company ในหน้าเดียว (§7.6): endpoint เดียวกันนี้ยังขับเคลื่อนวิดเจ็ต "Upcoming Follow-ups" บน Dashboard (§9)
- **หัวหน้าทีมดูภาพรวมทีม** → เรียก `GET /dashboard/summary` พร้อม query filter ตามช่วงเวลา/Business Unit/Channel (§9) แทนที่จะดึงข้อมูลดิบทั้งหมดมาคำนวณฝั่ง frontend

---

## 1. Conventions

These apply to every endpoint below unless a section says otherwise.

### 1.1 Base URL & versioning

- Base URL comes from a single env var the frontend already reads: `API_URL` (see `nuxtApp.$config.public.API_URL` in `plugins/axios.ts`). No hardcoded host anywhere in the frontend.
- Prefix all routes with `/api/v1` (not yet reflected in the frontend's config value, but assumed by this spec so the backend can version breaking changes later without touching every consumer).
- JSON only. `Content-Type: application/json` for all requests except file uploads (§6), which use `multipart/form-data`.
- **Interactive docs (added 2026-09-10, expanded same day).** `GET /swagger/index.html` (dev-only, `APP_ENV=development`) serves a browsable OpenAPI 2.0 UI generated from `@`-annotated handler doc comments (`swag init -g cmd/api/main.go -o docs --parseDependency --parseInternal`, see `docs/embed.go`). This spec (`api-system-spec.md`) stays the authoritative, hand-curated reference for every endpoint; the Swagger UI covers 105 paths / 151 operations: Leads, Prospects, Deals (+ Quotes/Payments/Contracts), Companies/Contacts (+ CSV import), Users, Tags, Products/Projects, Reports (+ exports), Audit log, Settings, Sales Targets, and the §8.8 admin config-list resources. Not yet annotated: Activities, Attachments, Tasks, Campaigns, Notification rules/log, Lead-scoring criteria (the scoring model and breakdown endpoints are), Auth, `/team-members`, `/uploads/:key`, and Prospect sources; don't assume a route's absence from it means the route doesn't exist.

### 1.2 Authentication

- Bearer JWT in the `Authorization` header: `Authorization: Bearer <access_token>`. The frontend already attaches this on every request via an axios interceptor (`plugins/axios.ts`) reading the token from `localStorage` (`useAuth` composable, `composables/utils/useAuth.ts`).
- The frontend's response interceptor already special-cases three status codes: the backend must return exactly these for the redirect logic in `plugins/axios.ts` to work:

| Status | Frontend behavior | When to return it |
|---|---|---|
| `401` | Redirects to `/login` | Missing/expired/invalid token |
| `403` | Redirects to `/` | Authenticated but not authorized for this resource/action |
| `404` | Redirects to `/error404` | Resource not found |

> **A `401` signs the user out in every open tab**, so it is only for a token that is really missing, expired or revoked. When the database can't answer the sign-in, token or API-key check, the response is `503 SERVICE_UNAVAILABLE`; the frontend keeps the token and offers Try again.

> **Forced password change is a special `403`** (only while password sign-in is on, with `PASSWORD_LOGIN_ENABLED` off the gate is skipped and `must_change_password` reads `false`). Every route except `/auth/me`, `/auth/logout`, and `/auth/change-password` returns `403` with `error.code: "PASSWORD_CHANGE_REQUIRED"` for an account whose `must_change_password` is still `true` (§2.1): set whenever an Admin creates the account or resets its password (§2.2), cleared only by a successful `POST /auth/change-password`. The frontend's blanket "`403` → redirect to `/`" rule (row above) needs a carve-out for this code: otherwise the account bounces to `/`, which immediately 403s again on its own API calls. Check `error.code` in the axios response interceptor and route to a dedicated "set your password" page instead when it's `PASSWORD_CHANGE_REQUIRED`.

- No refresh-token flow exists in the frontend today. Recommend a long-lived access token (or add refresh in the API without requiring a frontend change for v1: `useAuth` would need a follow-up change to consume it).
- Every sign-in attempt on `POST /auth/login` and `POST /auth/google` writes an audit row (§8.5, added 2026-12-04): `entity_type: "user"`, `action: "signed_in"` (`entity_id`/`actor_id` = the user) or `"sign_in_failed"` (`actor_id: 0`; `entity_id` = the matched user, or `0` when the attempt matched no account). `after` holds `method` (`password`/`google`), `ip` (resolved like the rate limit below), `user_agent`, `email` (as typed, or as Google reported it; absent for a token that isn't Google's) and, on failure, `reason`: `unknown_email`, `wrong_password`, `inactive`, `password_login_disabled`, `invalid_google_token`, `domain_not_allowed`, `email_not_verified`, `not_registered`. Passwords are never recorded. The write is best-effort: a failed audit insert is logged and doesn't change the response.
- `POST /auth/login` is rate-limited to 10 attempts/minute per client IP (keyed off `X-Forwarded-For` only when the connecting peer is in `TRUSTED_PROXIES`, read right to left past trusted hops so a client-sent value is ignored; otherwise the connection's own address: updated 2026-09-28); a 429 with the standard error envelope (§1.5, `error.code: "TOO_MANY_REQUESTS"`) once exceeded. Not one of the three special-cased codes above; the frontend's default axios error handling (show the message, don't redirect) already covers it.

#### Endpoints

| Method | Path | Auth | Status | Description |
|---|---|---|---|---|
| `POST` | `/auth/login` | none | 🟢 | Body: `{ email: string, password: string }` (frontend field names, see `pages/login.vue`). Returns `{ access_token: string, user: User }`. Rate-limited; see above. `403 PASSWORD_LOGIN_DISABLED` while password sign-in is off (`PASSWORD_LOGIN_ENABLED`, off by default outside development: added 2026-12-04). |
| `GET` | `/auth/google/config` | none | 🟢 | Returns `{ enabled: boolean, client_id: string, hosted_domain: string, password_login_enabled: boolean }`, whether the login page should show the email + password form (`password_login_enabled`), whether "Sign in with Google" is on (`GOOGLE_CLIENT_ID` set), the OAuth client ID for Google Identity Services, and the allowed Workspace domain (`GOOGLE_HOSTED_DOMAIN`, default `igeargeek.com`). Added 2026-12-04. |
| `POST` | `/auth/google` | none | 🟢 | Body: `{ credential: string }` (the Google ID token). Verified server-side (signature against Google's keys, issuer, audience, expiry, verified email, `hd` domain). Signs in the existing, active user whose email matches (case-insensitive); never creates one. Returns `{ access_token, user }` like `/auth/login`, same rate limit. Errors: `403 GOOGLE_ACCOUNT_NOT_REGISTERED` (no such user, an Admin adds them in Users), `403 GOOGLE_DOMAIN_NOT_ALLOWED`, `403 GOOGLE_EMAIL_NOT_VERIFIED`, `401` (invalid token, inactive account), `503 GOOGLE_SIGNIN_DISABLED`. A user with `must_change_password` still gets the forced password change while password sign-in is on. Added 2026-12-04. |
| `POST` | `/auth/logout` | Bearer | 🟢 | Invalidates the token server-side by bumping `User.token_version`; every token issued to this user before now (not just the one used to call this) fails the next request's auth check. Frontend also clears `localStorage` regardless (`useAuth().removeAccessToken()`). A User being deactivated has the same effect, checked on every request. |
| `GET` | `/auth/me` | Bearer | 🟢 | Returns the current `User` (§2.1). Used to hydrate `stores/user.ts` on load instead of trusting client state alone. |
| `POST` | `/auth/change-password` | Bearer | 🟢 | Body: `{ current_password: string, new_password: string, confirm_password: string }`. Verifies `current_password`, requires `new_password === confirm_password` and at least 8 characters and different from the current password, then clears `must_change_password`. Returns the updated `User` plus `access_token`: since 2026-09-28 a password change revokes every earlier token, including the one used for this call, so the frontend must store the new one. This is the only way to satisfy a `PASSWORD_CHANGE_REQUIRED` block (see the note above the status table), so it stays reachable even while that block is active. `403 PASSWORD_LOGIN_DISABLED` while password sign-in is off. |

### 1.3 Response envelope

Two shapes, matching the frontend's existing `ApiResponse<T>` type (`interfaces/api.d.ts`) and the plain single-record pattern it implies:

**List responses** (paginated):

```json
{
  "data": [ /* T[] */ ],
  "page": 1,
  "per_page": 20,
  "total": 134,
  "total_page": 7,
  "next": 2,
  "prev": null
}
```

`next`/`prev` are `null` when there is no next/previous page (not omitted: the frontend's `TableData`/`TablePagination` components check for presence, not truthiness-only nullability edge cases).

**Single-record responses** (get one / create / update):

```json
{ "data": { /* T */ } }
```

**Delete**: `204 No Content`, empty body.

### 1.4 Pagination & filtering query params

All list endpoints accept:

| Param | Type | Default | Notes |
|---|---|---|---|
| `page` | number | `1` | 1-indexed, matches `TableData`'s `v-model:page` |
| `per_page` | number | `20` | Matches `useTablePagination` composable's default page size |
| `search` | string | - | Free-text match; each resource section below lists which fields it searches |
| `sort` | string | resource-specific | e.g. `sort=-created_at` (leading `-` = descending) |

Resource-specific filter params (status, stage, date range, etc.) are listed per section.

### 1.5 Error response shape

```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "Human-readable summary",
    "fields": { "email": ["Email already in use"] }
  }
}
```

`fields` is present only for `422` validation errors and keys by the same field names used in request bodies (snake_case, matching the TS interfaces below) so the frontend's Vee-Validate error display (`components/Input/FormField.vue`) can map them directly onto the right input.

### 1.6 Field & entity conventions

Every resource shares these unless noted:

- **`id`**: number, server-generated, auto-increment or equivalent. The frontend never generates IDs client-side for real records (mock stores use a local `nextId()` helper purely as a stand-in; see `stores/helpers.ts`: real IDs always come from the API).
- **Timestamps**: ISO 8601 strings in transit (`2026-08-14T09:30:00Z`); the frontend parses them to `Date` at the store boundary. Every entity has `created_at`; most have `updated_at`.
- **Soft delete + audit trail**: the base `User` shape (`interfaces/auth.d.ts`) already models `created_at/updated_at/deleted_at` + `created_by/updated_by/deleted_by` (user IDs). Apply the same pattern to every resource below: "delete" on Company/Contact/Tag/Product is `status: 'archived'` or `deleted_at` being set, never a hard row delete, so history and audit-log (§9) stay intact.
- **Enums**: transmitted as their literal string values (e.g. `"Qualified"`, not an integer code); see each resource's TypeScript type for the exact allowed values, taken verbatim from `interfaces/crm.d.ts`.
- **Update verb: `PUT` vs `PATCH`**: `PUT` is a **full-replace** Update (every field is resent; an omitted field is cleared, apart from the keys each section lists as "kept when omitted", such as `custom_fields`, ad attribution and `line_id`): Lead/Prospect/Company/Contact/Deal/Tag/Quote/Contract/User. `PATCH` is a **partial update** (only the keys present in the body change): Project/Product/Settings, every `/admin/*` config-list resource, and **since 2026-12-12** `PATCH /leads/:id`, `/prospects/:id`, `/deals/:id`, `/companies/:id`, `/contacts/:id` and `/tasks/:id`.
- **Partial updates of the core records (added 2026-12-12)**: on those six `PATCH` routes an absent key keeps the stored value, an explicit `null` clears a nullable field (a required one fails its usual `422`, e.g. `title: null` on a Deal), `custom_fields` merges by key exactly as on `PUT`, and unknown keys are ignored. The body must be a JSON object (`400` otherwise). The server lays the body over the stored record's `PUT` body and runs the `PUT` handler, so permissions (`403`), `404`, validation (`422` with `error.fields`), conflicts (`409`: Company duplicate domain/tax ID, Deal `WON_DEAL_PROTECTED`/`REASON_REQUIRED` with `?reason=`), audit entries (`reassigned` on an owner change, Deal `updated`/`stage_changed`/`won_reversed`), `stage_entered_at` (stamped only when the status/stage actually changes), the Accepted-quote value lock (`422` `synced_from_quote` on a different `value`), ad attribution auto-link, webhooks and the response body are the `PUT`'s. A key omitted from the body is never re-validated against the active option lists (it's resent unchanged). `PATCH /tasks/:id` (there is no Task `PUT`) used to write every field; omitted keys are now kept.

### 1.7 Roles & authorization

> **2026-12-05: Production merged into Operation.** The Production role is retired: Operation does everything it did (a Project's `status`/`production_reference`, closing jobs) plus Tasks and Project attachments. Existing Production users were moved to Operation on startup; the role can no longer be given (`422`). Older text below that says "Production" now means Operation.

Per `feature-spec.md` §2.2 / `user-story.md`. `FR-CRM-080` (RBAC enforcement) is 🔜 **Planned**, not enforced anywhere in the frontend today (`role` is a display-only field), but the API must enforce it from day one; UI-only hiding is explicitly called out as insufficient (`NFR-001`).

| Role | Summary |
|---|---|
| **Admin** | Full access to every resource, including Users, Tags, and (once built) Product Catalog / pipeline config |
| **Sales Rep / Account Manager** | Full CRUD on Leads/Prospects/Companies/Contacts/Deals/Activities/Tasks/Quotes/Payments they're assigned to or that are unassigned; read access to teammates' records. May set `assigned_to` only to themselves or leave it unassigned; handing a record to someone else is `403` (`CanWrite`). `PUT /deals/:id` also forbids a Sales Rep unassigning a Deal (`CanSetAssignee`). Reads `/audit-log` restricted to Deal stage-change history (§8.5). |
| **Sales Manager** | Same as Sales Rep, plus writes on everyone's records, all `/reports/*` endpoints, and Deal reassignment. Its `/audit-log` slice adds Deal `reassigned`/`bulk_reassigned` to Sales Rep's (§8.5). |
| **Production (limited)** | Write access to *only* `status` and `production_reference` on `Project` records (§8.3). Every `salesPipelineRoles` route is `403`: Leads (except the single-record `GET /leads/:id` and its score breakdown), Prospects, Companies, Contacts, Deals and everything nested under a Deal, and the top-level Quote/Payment/installment/Contract routes. `GET /projects` returns `company_name` so the Projects page needs no Company read. A Production user can't be an `assigned_to` (§7.6). |
| **Ownership hand-off (2026-12-05)** | Whoever may write a Deal/Lead/Prospect/Task (`CanWrite` on its current owner) may set `assigned_to` to any valid owner or clear it, on create or update, and campaign tasks may go to any active sales user; before, only Admin/Sales Manager could assign to someone else (`403`). Every owner change writes a `reassigned` audit row (`before`/`after.assigned_to`), including a record created for someone other than its creator; a campaign run's audit row carries `assigned_to`. Bulk reassign routes keep their gates. |
| **Operation (limited)** | **Added 2026-12-05.** The internal team that delivers a sold job. Same Project rights as Production (`status`/`production_reference` only, `models.ProjectFieldLimitedRoles`), may close a job (`POST /projects/:id/complete`) and attach files to a Project only (`POST /attachments` with any other `related_type` is `403`). Unlike Production it may be a Task's `assigned_to` (`models.TaskAssigneeRoles`) and uses the Tasks routes. No `salesPipelineRoles` route, and never an `assigned_to` on a Deal/Lead/Prospect (`422`). |
| **Marketing** | Owns the Prospect funnel (§3a) day-to-day, and has Sales Rep parity everywhere else (FR-CRM-123): Leads, Companies, Contacts, Deals and everything under a Deal, and the Sales Rep slice of `/audit-log`. Not part of the original `feature-spec.md` §2.2 role table; see `internal/models/user.go`'s `RoleMarketing`. |

**Route gates** (`internal/routes/routes.go`):

| Gate | Roles | Covers |
|---|---|---|
| `salesPipelineRoles` | Admin, Sales Rep, Sales Manager, Marketing | `/leads` (except `GET /leads/:id[/score-breakdown]`), `/prospects`, `/companies`, `/contacts`, `/deals`, top-level `/quotes/:id*`, `/payments/:id`, `/payment-installments/:id`, `/contracts/:id*`, `/customer-products/:id`, `/audit-log`, `/reports/prospect-source-conversion*`, and the matching Open API groups |
| `adCampaignRead` / `adCampaignWrite` / `adReportRoles` | Admin, Sales Rep, Sales Manager, Marketing / Admin, Sales Manager, Marketing / Admin, Sales Manager, Marketing | `GET /ad-campaigns*` / ad campaign and spend writes / `/reports/ad-performance*` (registered before the `managerRoles` `/reports` group) |
| `marketingRoles` / `contentRoles` | Admin, Sales Manager, Marketing / the same plus Operation | `/marketing/*` (§7.10) / the content board's reads, `PATCH /marketing/contents/:id` (Operation: its own cards only, checked in the handler) and `GET /marketing/settings` |
| `managerRoles` | Admin, Sales Manager | bulk-reassign/tag/archive, Trash and Restore, CSV exports, Company/Contact `DELETE` and `merge`, `PATCH /deals/:id/reassign`, tag writes, `/reports/*` |
| `adminOnly` | Admin | `/users`, product catalog writes, `/admin/*` config writes |
| none (any authenticated role) | | `/team-members`, `/tasks`, `/campaigns`, `/activities`, `GET /attachments` (checked against its record), `/admin/*` option-list reads; ownership is checked per record (`CanWrite`) |

Suggested enforcement: role on the JWT claims, checked server-side per route, not by trusting a client-sent role header.

### 1.8 Rules contract (`GET /meta/rules`): added 2026-12-12

The rules the frontend mirrors (campaign types, the lead scoring metadata and defaults, VAT, upload limits, the quote status transitions, the role lists) are assembled from the API's own constants by `internal/rulescontract` into one versioned JSON document. It is committed as `contracts/rules.json` (regenerate with `go run ./cmd/rules-contract > contracts/rules.json`; `TestCommittedContractIsCurrent` fails while it is stale) and served read-only to any signed-in user at `GET /api/v1/meta/rules` as `{ data: <document> }` (`Cache-Control: private, max-age=3600`; it only changes with a deploy).

Top-level keys, in order: `version` (`1`; bumped only when a key is removed or changes type), `vat_percent`, `uploads` (`max_file_bytes`, `max_files_per_upload`), `campaigns` (`types` in display order, `retired_types`, `max_targets` `{min, max, default}`), `quotes` (`statuses`, `transitions` stored status → other statuses it may move to, `expired_transitions` for a Sent quote past its validity date, `locked_statuses`), `roles` (`all`, `sales_pipeline`, `task_assignee`, `product_catalog`, `project_close`, `project_field_limited`, `ad_campaign_read`, `ad_campaign_write`, `ad_report`, `attachment_upload`, `marketing`, `marketing_content`), `lead_scoring` (`parts`, `bands.stages`/`bands.grades` lowest first, `defaults` = the seeded model settings with `stage_thresholds`/`grade_thresholds` keyed by band, `fields` = criterion field specs, `event_types`, `tracks`), `lead_disqualify_reasons` (the accepted Lead `disqualified_reason` values in display order, §3; added 2026-12-12), `outcomes` (§7.1a; added 2026-12-14: `reasons` `{won, lost, qualified, disqualified}`, `disqualified` is `lead_disqualify_reasons`, `lost_reason_map` lost reason → `lost_reason`, `competitor_reasons`, `pricing_reasons` `{won, lost}`, `factors`, `ratings`, `decision_criteria`, `note_types`, `max_other_reasons`, `max_text`, `max_name`), `scoping` (§7.11; added 2027-01-02: `work_types`, `platforms`, `change_request_statuses`, `change_request_editable_statuses`, `limits`). The live, Admin-edited scoring model stays `GET /leads/scoring-model`.

---

## 2. Auth & Users

### 2.1 `User` (base) / `AdminUser` (staff account)

Mirrors `interfaces/auth.d.ts` + `interfaces/admin.d.ts`:

```ts
interface User {
  id: number
  first_name: string
  last_name: string
  tel: string
  email: string   // login identifier; must be unique and on the @igeargeek.com domain
  accepted_consent_id: number | null
  is_active: boolean
  must_change_password: boolean   // true until the holder sets their own password via POST /auth/change-password
  latest_login: string | null   // ISO 8601
  created_at: string | null
  updated_at: string | null
  deleted_at: string | null
  created_by: number
  updated_by: number
  deleted_by: number
}

interface AdminUser extends User {
  role: 'Admin' | 'Sales Rep' | 'Sales Manager' | 'Production' | 'Marketing' | 'Operation'
}
```

> `role` is validated against `models.ValidRoles` on create and update (`422` otherwise). Admin, Sales Rep, Sales Manager and Marketing are the sales-pipeline roles (`models.SalesPipelineRoles`): the only roles that pass `salesPipelineRoles` gates and the only users an `assigned_to` may name.

### 2.2 Endpoints

| Method | Path | Auth | Status | Description |
|---|---|---|---|---|
| `GET` | `/users` | Admin | 🟢 | List staff accounts. Filters: `role`, `status` (`active`/`inactive` derived from `is_active`), `search` (name/email). Backs `pages/admin/users/index.vue`. |
| `POST` | `/users` | Admin | 🟢 | Create a staff account. Body per `AdminUserForm` fields: `first_name, last_name, email, tel, role, status, notes` (and optionally `password`, a random one is generated if omitted). `email` doubles as the login identifier and must be a valid address on the company domain (`@igeargeek.com`): enforced server-side, not just a frontend hint. `must_change_password` is always set `true` on the created row (not a client-settable field) so every new account is forced through `POST /auth/change-password` on first use. While password sign-in is off, `password` is refused (`422`, `fields.password`) and the account is created with no password and `must_change_password: false`; it signs in with Google. `role` must be one of the known roles (`422` otherwise); `status: "inactive"` creates an inactive account. |
| `GET` | `/users/:id` | Admin | 🟢 | Single staff record: `pages/admin/users/[id].vue`. |
| `PUT` | `/users/:id` | Admin | 🟢 | Full update. `email` is required and re-validated against the same `@igeargeek.com` rule as create. A non-empty `password` resets it and sets `must_change_password: true` (`422` while password sign-in is off). `role` is validated as on create. A role change, password reset or deactivation revokes the user's existing tokens (`token_version` bump); the server reads the caller's role from the DB on every request, never from the token. The caller can't change their own role or deactivate themselves (`422`), and the last active Admin can't be demoted or deactivated (`409`). When the update deactivates the user or moves them to Production, the response adds `open_records` (their remaining open Deals/Leads/Prospects/pending Tasks), and optional `reassign_to` (an active sales-role user, `422` otherwise) moves those records to that user in the same transaction, reported in `reassigned`. The move writes one `user`/`records_reassigned` audit row with the counts, plus a `deal`/`reassigned` row per moved Deal (before/after `assigned_to`, the shape `PATCH /deals/:id/reassign` writes, batched into one insert). Leads, Prospects and Tasks get no per-record row, since they have no single-record reassign audit elsewhere. Role and `is_active` changes write `role_changed`/`activated`/`deactivated` audit rows. `PATCH /users/bulk-deactivate` follows the same rules (the caller can't be in `ids`) and returns `200 { open_records: [...], reassigned: [...] }`; `PATCH /users/bulk-activate` returns `204`. |
| `DELETE` | `/users/:id` | Admin | 🟢 | Soft-delete (`deleted_at` + `is_active: false`), not a hard delete; see §1.6; revokes the user's tokens. Recoverable via Trash/Restore below. Returns `200 { id, open_records, reassigned? }`. Takes optional `reassign_to` (query `?reassign_to=` or JSON body), with the same self (`422`) and last-Admin (`409`) guards as `PUT`. |
| `GET` | `/users/trash` | Admin | 🟢 | List soft-deleted accounts, paginated like `GET /users`. |
| `POST` | `/users/:id/restore` | Admin | 🟢 | Clears `deleted_at`/`deleted_by`. Does not re-set `is_active: true`: an Admin reactivates separately via `PUT /users/:id`, same as the account's other fields aren't re-derived on restore. |
| `GET` | `/team-members` | any authenticated | 🟢 | Lightweight `{ id, name, email, role }[]` list (active users only) (`TeamMember` in `interfaces/crm.d.ts`) for assignee dropdowns (`CrmTeamMemberSelect`), not Admin-only, every Sales role needs it to assign Leads/Deals/Tasks. `role` lets a picker offer only the sales-pipeline roles that `assigned_to` accepts. |

---

## 3. Leads

`interfaces/crm.d.ts` → `Lead`:

```ts
type LeadStatus = string // the name of an active LeadStage (Admin-configurable, §8.8 `/admin/lead-stages`, added 2026-12-04). Seeded: 'New' | 'Contacted' | 'Qualified' | 'Nurturing' | 'Disqualified'. Behaviour follows the stage's flags (is_qualified_stage / is_disqualified_stage / is_parked_stage), never the literal name
type LeadSource = 'Referral' | 'Website' | 'Event' | 'Ads' | 'Other'
// models.ValidLeadDisqualifyReasons, in display order; also the rules
// contract's lead_disqualify_reasons (§1.8)
type LeadDisqualifyReason = 'no_budget' | 'no_need' | 'no_authority' | 'bad_timing' | 'competitor' | 'unreachable' | 'not_a_fit' | 'duplicate' | 'other'

interface Lead {
  id: number
  name: string
  company_id: number | null   // Company.id: replaces the old free-text company_name (2026-08-24)
  email: string
  phone: string
  source: LeadSource
  status: LeadStatus
  // Why it was disqualified (added 2026-12-12): one of LeadDisqualifyReason,
  // set only while status is the disqualified stage, null otherwise. Optional.
  disqualified_reason: LeadDisqualifyReason | null
  notes: string
  assigned_to: number | null   // User.id
  tags: string[]
  converted_deal_id: number | null   // set once this Lead has been converted; prevents double-conversion
  score: number                       // FR-CRM-006; 0–100 weighted score (see Lead scoring, §8.8); never client-settable
  score_fit: number; score_behavior: number; score_intent: number; score_recency: number   // each part 0–100
  score_band: string                  // cold|warm|mql|sql|hot, or a|b|c|d with the grades band style
  marketing_score: number; sales_score: number
  last_engaged_at: string | null      // what Recency counts from
  sales_ready: boolean                // a rep's manual Sales Ready mark
  job_title: string; is_decision_maker: boolean; location: string; budget_identified: boolean   // Fit inputs; optional on PUT
  classification: 'none' | 'mql' | 'sql'   // FR-CRM-007, from the band, or "sql" while sales_ready
  prospect_id: number | null   // Prospect.id this Lead originated from, if created via POST /prospects/:id/convert (§3a); null for a Lead created directly
  // The Contact this person is at the Lead's Company (added 2026-12-12). Always present, null when unknown.
  // Server-written only (ignored on POST/PUT/PATCH): set by POST /prospects/:id/convert to the Contact it
  // resolved or created, repointed by a Contact merge, reused by POST /leads/:id/convert. Existing converted
  // Leads were backfilled at startup (lowest-id live Contact at the Lead's Company with the same email, else phone).
  contact_id: number | null
  // Mirrors Deal.business_unit/business_unit_item (added 2026-09-03): a
  // lightweight Project/Product tag, same nullable/enum-guarded shape.
  // Carried over to the Deal on conversion (frontend pre-fills the Deal
  // create form from it), same as channel/company_id/assigned_to already are.
  business_unit: 'Project' | 'Product' | null
  business_unit_item: string | null
  created_at: string
}
```

> **`disqualified_reason` (added 2026-12-12).** Accepted on `PUT /leads/:id`, `PATCH /leads/:id` and `PATCH /leads/:id/status` (and `POST /leads`, same rule), applied once the request's final status is known. A non-empty value outside the list is `422` (`fields.disqualified_reason: ["invalid"]`), whatever the status. If the final status isn't the disqualified stage (the `LeadStage` flagged `is_disqualified_stage`, §8.8), the reason is cleared, whatever was sent: leaving Disqualified wipes it. If it is: a sent value is stored, a sent `null` or `""` clears it, and an omitted key keeps the stored value (on `PUT` too, so older clients don't wipe it). Never required: the Kanban drag and the bulk tools don't send it. `POST /leads/:id/convert` moves the Lead to the qualified stage, so it clears the reason too.

> `company_id` is nullable: a Lead can still exist with no Company picked yet, same as the old free-text `company_name` was optional. Existing rows were backfilled from their old `company_name` text at migration time (exact case-insensitive match against Companies, or a newly created Company when no match existed).

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/leads` | 🟢 | `salesPipelineRoles` (Production `403`). Filters: `status`, `source`, `assigned_to` (`unassigned` for `assigned_to IS NULL`), `company_id` (exact match), `exclude_converted=true`, `tag` (case-insensitive) and `score_band` (one band or a comma list, e.g. `hot,sql`), both **added 2026-12-04** for campaign audiences (`tag` also applies to `GET /prospects`), `marketing_consent=true|false|unknown|not_declined` (`not_declined` = agreed or never asked; added 2026-12-04, also on `GET /contacts` and `GET /prospects`), `search` (name/email/**the joined Company's name**), `sort` (including `sort=company_name`, resolved via a join since it isn't a real column, and `sort=-score`: score, then most recent engagement). Backs `pages/crm/leads/index.vue`. |
| `GET` | `/leads/status-counts` | 🟢 | `salesPipelineRoles` (Production `403`). Lead counts per status under the same filters as `GET /leads` (`source`, `assigned_to`, `company_id`, `search`, `exclude_converted`, `only_converted`); `status` itself is ignored, since the counts are for every status at once. Response: `{ data: { "New": 12, "Contacted": 4, ... } }`; a status with no Leads is omitted. One grouped query. Backs the status-pill counts on `pages/crm/leads/index.vue`. |
| `POST` | `/leads` | 🟢 | `salesPipelineRoles`. Create. `email`, if supplied, must be a syntactically valid address (not domain-restricted like staff `User.email`: a Lead's email belongs to an external contact); `422` otherwise. Empty is fine; the field stays optional. `source` must be an active `LeadSourceOption` (§8.8). If `assigned_to` is omitted, the backend auto-assigns to whichever active Sales Rep currently has the fewest open Leads+Deals (round-robin by load). `classification` accepts only an explicit `"sql"` as a manual override: any other value defers to the auto-computed `score`/`classification` result. An explicit `assigned_to` must be an active user in a sales-pipeline role (`422` on `assigned_to`; on `PUT` only when it changes), and a Sales Rep/Marketing caller may only name themselves (`403`). **Duplicates:** an email (case-insensitive) or phone (digits only, `+66` = leading `0`) matching a non-deleted Lead is `409` with `error.fields` (`email`/`phone` → `["duplicate"]`) and `error.duplicate_of` (matching ids); `?allow_duplicate=true` creates it anyway. Same rule on `POST /prospects` and `POST /contacts` against their own tables. |
| `GET` | `/leads/:id` | 🟢 | Single lead. Open to every authenticated role, with `GET /leads/:id/score-breakdown` the only Lead routes outside `salesPipelineRoles`, so Production can follow a direct link. |
| `PUT` | `/leads/:id` | 🟢 | `salesPipelineRoles`. Update (including status transitions). Same `email`/`source` validation as Create. Omitting `classification` leaves an existing manual `"sql"` override in place rather than letting it fall back to the auto-computed value. An unchanged `source` isn't re-checked against the active `LeadSourceOption`s, so a Lead converted from a Prospect (which may carry a Prospect-only source such as `Marketing Campaign`) or one whose source was deactivated stays editable; changing it to an inactive/unknown source is still `422` (`fields.source: ["invalid"]`). |
| `PATCH` | `/leads/:id` | 🟢 | `salesPipelineRoles`. Partial update (§1.6): only the keys sent change; same checks and effects as `PUT`. Added 2026-12-12. |
| `PATCH` | `/leads/:id/status` | 🟢 | `salesPipelineRoles` only. Body: `{ status: LeadStatus, position?: number, disqualified_reason?: LeadDisqualifyReason \| null }` (`disqualified_reason` as described above the table). Narrow Kanban drag-and-drop move: touches only status/position, never the rest of the record. `position` works exactly as on `PATCH /deals/:id/stage` (§7.1). Optional `outcome_review` (added 2026-12-14, §7.1a): on a move INTO the Qualified- or Disqualified-flagged stage it is validated (`422`, field keys prefixed `outcome_review.`) and created in the same transaction (result `qualified`/`disqualified`); into Disqualified with no `disqualified_reason`, the review's `primary_reason` becomes it. Ignored on any other move. |
| `GET` | `/leads/:id/duplicates` | 🟢 | `salesPipelineRoles` (Operation `403`). Possible duplicates of an existing Lead, matched like the `POST /leads` duplicate `409` (email trimmed and case-insensitive, phone digits only with `+66` = leading `0`). Response: `{ data: { leads: { id, name, email, phone, status, converted_deal_id, matched }[], contacts: { id, name, company_id, email, phone, matched }[], prospects: { id, name, email, phone, status, converted_lead_id, matched }[] } }`, where `matched` is `["email"]`, `["phone"]` or `["email","phone"]`. Non-deleted rows only, at most 10 of each, ordered by `id`; every list is always an array. The rule shared by all three duplicates endpoints (`/leads|contacts|prospects/:id/duplicates`): the record itself is left out; records of the same type are always candidates; records of another type are left out when they are this person's linked record or at the same Company (same Company + same email/phone across types = this person's other funnel record), and so is any record marked "Not a duplicate" of it (`POST .../duplicates/dismiss`). For a Lead: Contacts at its Company (`leads.company_id`), its linked Contact (`leads.contact_id`) and its converted Deal's Contact (`deals.contact_id`) are left out, and so are Prospects it came from (`prospect_id`), that converted into it (`converted_lead_id`) or at its Company. A Lead with no email and no phone gets three empty lists. `404` if the Lead doesn't exist. Added 2026-12-12; `prospects` and the linked-record rules added later the same day. |
| `POST` | `/leads/:id/duplicates/dismiss` | 🟢 | `salesPipelineRoles`. "Not a duplicate": body `{ kind: 'lead' \| 'contact' \| 'prospect', id: number }`. Stored once per pair (`duplicate_dismissals`, normalized and unique), so it is symmetric (neither record lists the other again, on any of the three endpoints) and a repeat is fine. `422` `fields.kind: ["invalid"]` / `fields.id: ["required"]`, `422` `fields.id: ["self"]` for the record itself, `404` if either record doesn't exist (or is deleted). Response `200 { data: { dismissed: true } }`. The first dismissal of a pair writes a `duplicate_dismissed` audit row on `:id`'s record (`after: { kind, id }`). Added 2026-12-12. |
| `POST` | `/leads/:id/merge` | 🟢 | Merge duplicate Leads into `:id`. **Admin/Sales Manager only.** A source converted into a Deal is `422` (`fields.source_ids: ["converted"]`); the target may be converted. See "Merging duplicates" in §4. Added 2026-12-12. |
| `DELETE` | `/leads/:id` | 🟢 | `salesPipelineRoles`. Soft-delete (§1.6): recoverable via Trash/Restore below. |
| `GET` | `/leads/trash` | 🟢 | Sales Manager/Admin only. List soft-deleted leads, paginated like `GET /leads`. `?search=` matches against `name`. |
| `POST` | `/leads/:id/restore` | 🟢 | Sales Manager/Admin only. Clears `deleted_at`/`deleted_by`. |
| `PATCH` | `/leads/bulk-reassign` | 🟢 | Sales Manager/Admin only. Body: `{ ids: number[], assigned_to: number \| null }`. |
| `PATCH` | `/leads/bulk-tag` | 🟢 | Sales Manager/Admin only. Body: `{ ids: number[], tags: string[], mode: 'set' \| 'add' }`; `"set"` replaces each Lead's tags outright, `"add"` merges into the existing set. |
| `PATCH` | `/leads/bulk-archive` | 🟢 | Sales Manager/Admin only. Soft-deletes every listed Lead in one transaction (same effect as Delete, batched). |
| `POST` | `/leads/:id/convert` | 🟢 | `salesPipelineRoles`. Converts a Qualified Lead into a Deal (and Company/Contact if new): `FR-CRM-004`. Body: `{ company_id?: number, contact_id?: number, deal: { title, value, stage, channel, ... } }`. Company resolution order: an explicit `company_id` in the request always wins; otherwise the Lead's own `company_id` is reused (falling back to creating a fresh Company only if that Company has since been soft-deleted); otherwise (a Lead with no Company at all) a new Company is created, named by the optional body field `company_name`, else the soft-deleted Company's name, else the Lead's `name` (`422` if all are empty). `contact_id` omitted reuses the Lead's own linked Contact (`leads.contact_id`) when it is live and in the resolved Company, else a Contact in that Company with the same email (case-insensitive), else creates one from the Lead's `name`/`email`/`phone`. Any Attachments on the Lead are carried over to the new Deal. The Lead's `status` becomes the qualified stage (the `LeadStage` flagged `is_qualified_stage`, else `Qualified`), whatever it was before, `converted_deal_id` is set, and `disqualified_reason` is cleared. The `deal` part is validated like `POST /deals` (value/date, stage/channel/business unit, `deal.lost_reason` for a Lost stage, the signed-contract gate for Won, `assigned_to` ownership), and status follows the stage. An explicit `company_id`/`contact_id` that doesn't exist is `404`; a contact from another Company is `422`; a concurrent or repeat convert is `409`. Response: `{ data: { deal: Deal, company: Company, contact: Contact } }`. |

---

## 3a. Prospects (`FR-CRM-105`/`106`)

Added 2026-09-01. The pre-Lead marketing funnel entity: Marketing works a Prospect (an early, often loosely-qualified Company/Contact lead) before it's ready to hand off to Sales via Convert, which mirrors §3's Lead→Deal `Convert` one funnel stage earlier: Prospect → Lead, instead of Lead → Deal. Everything about this section mirrors §3 (Leads) unless called out otherwise, same filters, same bulk-action shapes, same soft-delete/Trash/Restore semantics.

```ts
type ProspectStatus = 'New' | 'Engaging' | 'Nurturing' | 'Disqualified' | 'Converted'
// Prospect.line_id (added 2026-12-03): optional LINE ID; trimmed, blank = null, at most 64 characters (422 line_id: too_long); an update that omits it keeps the saved value.
// Ad attribution (added 2026-12-05) on Prospect, Lead and Deal: ad_campaign_id: number | null, utm_source, utm_medium, utm_campaign, utm_content, utm_term, click_id: string ("" = none, ≤255, trimmed). Optional on create; on PUT an omitted key keeps it, ""/null clears. ad_campaign_id must be a live AdCampaign (422 invalid). No ad_campaign_id + a utm_campaign matching exactly one live campaign (case-insensitive) → linked. content_card_id: number | null (added 2026-12-30), the marketing post it came from, follows the same rules (422 invalid unless a live content card) and is linked by a utm_campaign of "post-<card id>". Both conversions copy all eight (a key in the convert body's lead/deal object wins). List filter ?ad_campaign_id=.
// Lead.line_id / Contact.line_id (added 2026-12-04): the same rules. POST /prospects/:id/convert copies the Prospect's line_id onto the new Lead and Contact; both conversions (Prospect → Lead, Lead → Deal) fill it on a reused Contact that has none, never overwriting one. A Contact merge fills a blank line_id from a source.
type LeadSource = 'Referral' | 'Website' | 'Event' | 'Ads' | 'Other'   // same enum Lead.source uses; see §8.8

interface Prospect {
  id: number
  name: string
  company_id: number | null   // Company.id, same nullable-FK shape as Lead.company_id
  email: string
  phone: string
  source: LeadSource
  status: ProspectStatus
  notes: string
  assigned_to: number | null   // User.id: must be a Marketing/Sales Rep/Sales Manager/Admin account
  tags: string[]
  converted_lead_id: number | null   // set once this Prospect has been converted; prevents double-conversion
  // Mirrors Deal.business_unit/business_unit_item (added 2026-09-03). Carried
  // over to the new Lead automatically, server-side, on Convert: unlike
  // Lead→Deal's own Convert (which takes a Deal-style payload from the
  // frontend form and pre-fills client-side instead), this Convert builds
  // the whole Lead server-side, so the pass-through happens here directly,
  // same treatment `source` already gets.
  business_unit: 'Project' | 'Product' | null
  business_unit_item: string | null
  created_at: string
}
```

> `ProspectStatus`'s *working* values (`New/Engaging/Nurturing/Disqualified`) are Admin-configurable via `ProspectStage` (§8.8, added 2026-09-09: mirrors how `PipelineStage` backs `DealStage`) rather than a fixed Go enum: Create/Update validate `status` against the active `ProspectStage` rows, same as Deal `stage` validates against active `PipelineStage` rows. `"Converted"` stays a hardcoded literal outside that table, though; it's set **only** by `POST /prospects/:id/convert` below, never a stage an Admin can rename/reorder/deactivate. Create/Update reject a client-supplied `status: "Converted"` with `422` unless the Prospect is already Converted and the request is just re-submitting that same value unchanged (so a generic "edit this record" form that resends every field as-is isn't blocked).

| Method | Path | Auth | Status | Description |
|---|---|---|---|---|
| `GET` | `/prospects` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | Filters: `status`, `source`, `assigned_to` (`unassigned` for `assigned_to IS NULL`), `company_id` (exact match), `exclude_converted=true`, `search` (name/email/**the joined Company's name**), `sort` (including `sort=company_name`). Same filter/sort/search shape as `GET /leads`. |
| `POST` | `/prospects` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | Create. `status` defaults to the first active, non-disqualified Prospect stage by `sort_order` (seeded `New`) when omitted. `email`, if supplied, must be a syntactically valid address (same `validateExternalEmail` rule as Lead, not domain-restricted, since it belongs to an external contact). `source` must be an active `LeadSourceOption` (§8.8, same option list Lead uses). A client-supplied `"Converted"` is rejected (`422`); see the note above. No auto-assignment on omitted `assigned_to` (unlike Lead's round-robin): stays unassigned until a Marketing user/Admin/Sales Manager/Sales Rep picks one. `assigned_to` and the duplicate `409`/`?allow_duplicate=true` work as on `POST /leads`. |
| `GET` | `/prospects/:id` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | Single prospect. |
| `GET` | `/prospects/:id/duplicates` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | Possible duplicates, same shape and shared rule as `GET /leads/:id/duplicates` (§3). Left out: the Lead it converted into (`converted_lead_id`), Leads that came from it (`prospect_id`) and Leads at its Company (if it has one); the converted Lead's Contact (`leads.contact_id`) and Contacts at its Company. Other Prospects are always candidates. Added 2026-12-12. |
| `POST` | `/prospects/:id/duplicates/dismiss` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | "Not a duplicate", as `POST /leads/:id/duplicates/dismiss` (§3). Added 2026-12-12. |
| `PUT` | `/prospects/:id` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | Update (including status transitions other than into `"Converted"`; see the note above). Same `email`/`source` validation as Create. |
| `PATCH` | `/prospects/:id` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | Partial update (§1.6): only the keys sent change; same checks and effects as `PUT`. Added 2026-12-12. |
| `PATCH` | `/prospects/:id/status` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | Body: `{ status: ProspectStatus, position?: number }`. Narrow Kanban drag-and-drop move: touches only status/position. Same `"Converted"` guard and active-stage check as `PUT`; `position` works exactly as on `PATCH /deals/:id/stage` (§7.1). |
| `DELETE` | `/prospects/:id` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | Soft-delete (§1.6): recoverable via Trash/Restore below. |
| `GET` | `/prospects/trash` | Sales Manager/Admin only | 🟢 | List soft-deleted prospects, paginated like `GET /prospects`. Trash/Restore/bulk-* are `managerRoles`, narrower than the read/write roles above, the same split as Leads. |
| `POST` | `/prospects/:id/restore` | Sales Manager/Admin only | 🟢 | Clears `deleted_at`/`deleted_by`. |
| `PATCH` | `/prospects/bulk-reassign` | Sales Manager/Admin only | 🟢 | Body: `{ ids: number[], assigned_to: number \| null }`. |
| `PATCH` | `/prospects/bulk-tag` | Sales Manager/Admin only | 🟢 | Body: `{ ids: number[], tags: string[], mode: 'set' \| 'add' }`. |
| `PATCH` | `/prospects/bulk-archive` | Sales Manager/Admin only | 🟢 | Soft-deletes every listed Prospect in one transaction. |
| `POST` | `/prospects/:id/convert` | Admin, Marketing, Sales Manager, Sales Rep | 🟢 | Converts a Prospect into a Lead (and Company/Contact if new): one funnel stage earlier than Lead's own Convert. Body: `{ company_id?: number, contact_id?: number, lead?: { assigned_to?: number } }`. Company resolution order: an explicit `company_id` in the request always wins; otherwise the Prospect's own `company_id` is reused (falling back to creating a fresh Company only if that Company has since been soft-deleted); otherwise (a Prospect with no Company at all) a new Company is created, named as in Lead convert (`company_name`, else the soft-deleted Company's name, else the Prospect's `name`). `contact_id` omitted reuses a same-email Contact in that Company, else creates one from the Prospect's `name`/`email`/`phone`. The new Lead's `assigned_to` is `lead.assigned_to` if supplied, else falls back to the Prospect's own `assigned_to`. The new Lead's `prospect_id` back-references this Prospect (§3), and its `contact_id` is the Contact this convert resolved or created. Any Attachments on the Prospect are carried over to the new Lead. `409` if the Prospect has already been converted (`converted_lead_id` already set), including a concurrent second request (the row is locked). A missing explicit `company_id`/`contact_id` is `404`; a contact from another Company is `422`. Response: `{ data: { lead: Lead, company: Company, contact: Contact } }`. |

---

## 4. Companies

**Access:** every `/companies*` route (including `/companies/:companyId/products|projects`) and `PATCH /customer-products/:id` is `salesPipelineRoles`; Admin/Sales Rep/Sales Manager/Marketing; Production gets `403` (§1.7). Production's Projects page doesn't need them: `GET /projects` rows already carry `company_name`. The same gate covers §5 Contacts and the top-level `/quotes/:id*`, `/payments/:id`, `/payment-installments/:id` and `/contracts/:id*` routes (including both `export-pdf`).

`interfaces/crm.d.ts` → `Company`:

```ts
type ActiveArchivedStatus = 'active' | 'archived'

interface Company {
  id: number
  name: string
  industry: string
  size: string
  revenue_size: string
  website: string
  tags: string[]        // Tag.name values
  notes: string
  status: ActiveArchivedStatus
  legal_name: string | null   // registered legal entity name: used on Contract PDF exports
  address: string | null      // registered address: used on Contract PDF exports
  tax_id: string | null       // on Quote/Contract PDFs; stored without spaces/dashes; exact-match ?tax_id= filter
  branch_code: string | null  // 5 digits ("00000" = head office), for full tax invoices
  postal_code: string | null  // 5 digits, separate from address
  business_category: string | null  // หมวดธุรกิจ, ≤ 255 chars (added 2026-12-03)
  last_activity_at: string | null   // dormant-customer / upsell-targeting feature; see note below
  created_at: string
  updated_at: string
}
```

> `size`/`revenue_size` are validated against the Admin-configurable option lists in §8.8 (`CompanySizeOption`/`RevenueSizeOption`): Create/Update reject a value that isn't an active row. `industry` is free text: the frontend Company form is a free-typed combobox (not a fixed dropdown), and Create/Update auto-register any non-empty value as an active `IndustryOption` row (reactivating it if an Admin had previously deactivated it) rather than rejecting it. `/admin/industries` (§8.8) still lets an Admin curate the list (rename, deactivate); it's just no longer the gate on what a Company can be saved with.

`last_activity_at` (dormant-customer / upsell-targeting feature) is `MAX(activities.created_at)` for Activities logged directly against this Company (`related_type = 'company'`): deliberately **not** rolled up from the Company's Deals/Contacts. `null` when no such Activity exists. Computed at query time (a `LEFT JOIN` subquery), not a stored column, so it needs no backfill and is always current. Returned on both `GET /companies` and `GET /companies/:id`. Since 2026-09-10, a Deal/Lead/Prospect `stage`/`status` change also writes one of these company-scoped Activities automatically (§7.2's `LogCompanyActivity` row), still a real Activity row, not a rollup of the parent Deal/Lead/Prospect's own timestamps, so this stays accurate rather than needing a second code path.

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/companies` | 🟢 | Filters: `status`, `tag`, `industry`, `search` (name, website, or tax ID with the term's spaces/dashes dropped), `tax_id` / `branch_code` (exact match, for accounting integrations that identify a Company by tax ID + branch; `tax_id` is normalized like stored values, and one that normalizes to nothing, such as `-`, matches no Company instead of dropping the filter), `updated_since` (`updated_at >=` an RFC 3339 timestamp or `YYYY-MM-DD` date (a bare date is Asia/Bangkok midnight), `422` if unparseable, for incremental syncs), `stale_days` (int, only companies whose `last_activity_at` is `null` or older than this many days), `has_won_deal` (`true`/`false`, only companies with/without at least one Deal at `status: 'won'`). `sort` accepts `created_at` (default, descending) / `updated_at` / `name` / `industry`. Backs `pages/crm/companies/index.vue`. |
| `POST` | `/companies` | 🟢 | Create. `name` is required (`422`). `409` if another Company's website has the same derived domain (backed by a partial unique index on `domain`, so a concurrent duplicate still gets the `409`). `branch_code`/`postal_code`, if non-blank, must be exactly 5 digits (`422`); they're trimmed, and blank is stored as `null`. `business_category` (หมวดธุรกิจ, added 2026-12-03) is trimmed, blank → `null`, at most 255 characters (`422` `too_long`). `tax_id` is stored with every Unicode space and dash removed (`utils.NormalizeTaxID`; blank after that → `null`), and existing rows are normalized on boot (`database.NormalizeCompanyTaxIDs`, which doesn't touch `updated_at`). `409` if another Company has the same `tax_id` + `branch_code` (a `null` branch only matches another `null`; no `tax_id`, no check). That check is app-level only, with no unique index, because older rows may already share a pair. Every check runs before `industry` auto-registration, so a rejected request never adds an industry option. |
| `GET` | `/companies/:id` | 🟢 | Single company: `pages/crm/companies/[id].vue`'s Overview tab. |
| `PUT` | `/companies/:id` | 🟢 | Update (full replace). Exception: `branch_code`/`postal_code`/`business_category` keep their saved value when the key is absent from the body (explicit `null`/`""` clears), since they're newer than existing clients such as the staff Company form. Same rule as `stale_days` on the stage config resources. The tax ID + branch `409` only runs when the pair changes, so a legacy duplicate can still be edited. |
| `PATCH` | `/companies/:id` | 🟢 | Partial update (§1.6): only the keys sent change; same checks (`422`, `409`) and effects as `PUT`. Added 2026-12-12. |
| `DELETE` | `/companies/:id` | 🟢 | Soft delete (`deleted_at`/`deleted_by`, §1.6; `status` is untouched); never a hard delete, since Deals/Contacts/Payments reference `company_id`. **Admin/Sales Manager only** (`403` otherwise). `409` while the Company has an open or Won (non-deleted) Deal. Delete and `POST /companies/:id/restore` write `company`/`deleted` and `company`/`restored` audit entries (§8.5). Restore is `409` when a live Company has since taken its website domain. |
| `POST` | `/companies/import` | 🟢 | Bulk import; see §6.2. `FR-CRM-014`. |
| `POST` | `/companies/import/rows` | 🟢 | Generic column-mapped import (JSON rows); see §6.2. `FR-CRM-014`. Added 2026-12-02. |
| `GET` | `/companies/registry-lookup` | 🟢 | Look a juristic person up in the official registry by `?tax_id=` (13 digits; spaces/dashes dropped; `422` `tax_id: invalid` unless the mod-11 check digit is right); see "Official company registry" below. Nothing is saved. Also returns `existing_companies`. Added 2026-12-03. |
| `POST` | `/companies/:id/registry/refresh` | 🟢 | Look the Company's own `tax_id` up and save the result as its `registry` snapshot; see "Official company registry" below. Added 2026-12-03. |
| `POST` | `/companies/:id/merge` | 🟢 | Merge duplicate Companies into `:id`. **Admin/Sales Manager only.** See "Merging duplicates" below. |


### Merging duplicates (`POST /companies/:id/merge`, `POST /contacts/:id/merge`, `POST /leads/:id/merge`)

`:id` is the target, which survives. Body `{ "source_ids": [n, ...] }`, 1–20 ids. Admin/Sales Manager only (`403` otherwise).

- `422` with `error.fields.source_ids` when `source_ids` is missing or empty, has more than 20 ids, contains the target, or repeats an id.
- `404` when the target or any source doesn't exist or is soft-deleted. The message lists the missing ids.
- Everything runs in one transaction. The target and sources are locked `FOR UPDATE` in id order, so concurrent merges over the same records wait for each other instead of deadlocking. The loser of two opposite merges gets `404` because its source is already gone.
- **References moved to the target** (soft-deleted rows too, with `updated_at` bumped):
  - Company: `contacts`, `deals`, `leads.company_id`, `prospects`, `projects`, `customer_products`, company `activities`, `attachments` and `tasks` (incl. Campaign tasks), `leads.referred_by` (`lead_referrals`), and dormant-company `notification_logs`. A log for a tier the target already has stays on the source.
  - Contact: `deals.contact_id`, contact `activities` and `tasks`, `leads.referred_by` (`lead_referrals`), `leads.contact_id` (`leads_linked`). A moved Deal keeps its own `company_id`.
  - Lead (added 2026-12-12): lead `activities`, `tasks` (incl. Campaign target tasks) and `attachments`, `lead_events` (score signals), `prospects.converted_lead_id`. The sources' "Not a duplicate" rows are dropped. A source with `converted_deal_id` is `422` (`fields.source_ids: ["converted"]`).
  - Not moved: audit log rows (a source's history stays on it), Open API request logs and idempotency keys. Quotes, contracts and payments follow their Deal.
- **Fields.** The target keeps every non-empty field. An empty one takes the first non-empty value from the sources, in `source_ids` order. Tags are the union, lowercased and deduped (`normalizeTags`). `name` and `status` are always the target's.
  - Company: `website` (with its derived domain), `tax_id` and `branch_code` identify the Company. `tax_id` is filled together with that source's `branch_code`. A source whose website domain, `tax_id`, or `branch_code` (same `tax_id`) differs from the target's is not copied and is listed in `conflicts`. Contacts that move keep at most one Primary: the target's own, else the first source's.
  - Contact: `email` (case-insensitive) and `phone` (`utils.NormalizePhone`) are conflict-checked the same way. `is_primary` is filled only from a source in the target's own Company.
  - Lead: `email`/`phone` conflict-checked like Contact; also filled: `line_id`, `company_id`, `contact_id`, `prospect_id`, `notes`, `job_title`, `location`, `is_decision_maker`/`budget_identified` (on if any source has it), `business_unit` (+ `business_unit_item`), `referred_by` (type + id together). `source`, `assigned_to` and the score stay the target's; the target is re-scored after the move (and the affected Companies' Leads too).
- **Sources are soft-deleted** (`deleted_by` set), so they appear in Trash and drop out of duplicate detection (the 409 `duplicate_of` check skips deleted rows). A Company source's derived domain is cleared, so restoring it can't hit the unique domain index. **Restoring a merged source gives back an empty record**: its fields are still there but all its Deals, Contacts, Activities etc. stay on the target.
- **Project briefs** (§7.11): the target's brief takes the sources' answers where it has none, or the first source's brief when it has none at all.
- **Audit:** one `merged` row on the target (`before`: target snapshot, `after`: `{source_ids, moved, filled, conflicts}`) and one `merged_into` row per source (`before`: source snapshot, `after`: `{target_id}`). `entity_type` is `company`/`contact`/`lead`.

Response `200`:

```ts
{ data: {
  target: Company | Contact | Lead   // Company includes last_activity_at, as on GET /companies/:id
  moved: Record<string, number>      // per-table counts (every key present, 0 if none) + total
  filled: string[]                   // target fields filled from a source, plus 'tags' if any were added
  conflicts: { field: string, source_id: number, value: string }[]
} }
```

Company `moved` keys: `contacts`, `deals`, `leads`, `prospects`, `projects`, `customer_products`, `activities`, `attachments`, `tasks`, `lead_referrals`, `notification_logs`, `total`. Contact `moved` keys: `deals`, `activities`, `tasks`, `lead_referrals`, `leads_linked`, `total`. Lead `moved` keys: `activities`, `tasks`, `attachments`, `prospects`, `lead_events`, `total`.

The dormant-company rule (§8.8) now skips soft-deleted Companies, so a merged source doesn't get alerts.

---

### Official company registry (DBD): added 2026-12-03

A Company can be looked up by tax ID in the Department of Business Development's open data registry (Open-DBD dataset_11_03, `GET https://openapi.dbd.go.th/api/v1/juristic_person/{13-digit ID}`: public, no key, licence "Open Data Common"). The API calls it server-side only (`internal/registry`), through a cache (24 h per found ID, 1 h per not-found ID, unavailable never cached), shared concurrent lookups and at most one upstream call per 250 ms process-wide. A lookup that would wait more than 5 s for its turn is refused (`429 REGISTRY_BUSY`, `Retry-After: 5`, not cached) rather than queued. Lookups and refreshes share a limit of **30/minute per user** (`429 TOO_MANY_REQUESTS`), counted together across the staff routes and `/open`, where an API key counts as its owner. `DBD_REGISTRY_URL` sets the endpoint; empty switches lookups off (every lookup `503`).

- **`GET /companies/registry-lookup?tax_id=`** returns `{ data: CompanyRegistry + existing_companies }` for prefilling the Company form. `existing_companies` is `[{id, name, branch_code, status}]`: every non-deleted Company with that `tax_id` (head office / null branch first, then by branch code; at most 50), `[]` when none, so the form can link to an existing Company instead of hitting Create's `409`. Also on the Open API as **`GET /open/companies/registry-lookup`** (`companies:read`, `salesPipelineRoles` owner). `404 REGISTRY_NOT_FOUND` when the registry has no such juristic person; `503 REGISTRY_UNAVAILABLE` when it can't be reached or answers in an unreadable format.
- **`POST /companies/:id/registry/refresh`** does the same lookup for the Company's saved `tax_id` (`422` `tax_id: invalid` if it has none or it's invalid) and stores the result as `Company.registry`, touching only `registry`/`updated_by`/`updated_at`; returns the Company and emits `company.updated`. `404 REGISTRY_NOT_FOUND` keeps the previous snapshot; `503` as above.
- **`Company.registry`** (jsonb, `null` until refreshed) is server-written only: `POST`/`PUT /companies` ignore it in the body and a `PUT` keeps it. Merge copies a source's snapshot into a target without one when its `juristic_id` equals the target's `tax_id`.
- **`Company.province`** (added 2026-12-03): จังหวัด, free text; trimmed, blank = `null`, at most 64 characters (`422` `province: too_long`); omitted on `PUT` = kept, like `business_category`. The staff form suggests the 77 provinces and the DBD lookup offers the head office's. Merge fills an empty one; the Companies CSV export has a Province column after Business Category.
- **Several files per upload (added 2026-12-05).** `POST /attachments` multipart takes 1–5 files as repeated `file` parts (`utils.MaxFilesPerUpload`, shared with job-closure evidence); `related_type`/`related_id`/`category`/`caption` apply to all. One file returns the attachment object as before; several return an array in upload order. All or nothing: one rejected file (type/size) saves none. More than 5 is `422` (`fields.file`). The request body limit is 5 × 10 MB + 1 MB.
- **`Attachment.caption`** (added 2026-12-03): an optional line about the file, set on `POST /attachments` (multipart field `caption`, or `caption` in the link body); trimmed, blank = `null`, at most 255 characters (`422` `caption: too_long`).
- **`CompanyRegistry`**: `source` (`"dbd"`), `juristic_id`, `name_th`, `name_en`, `juristic_type`, `status` (the registry's wording) and `operating` (true only for "ยังดำเนินกิจการอยู่"), `registered_on` (`YYYY-MM-DD` or `null`), `registered_capital`/`paid_up_capital` (baht or `null`), `branch_name` and `head_office`, `objective_code`/`objective_th`/`objective_en`, `address` (the head-office address as one Thai line, DBD gives **no postcode**), `sub_district`/`district`/`province`, `checked_at` (when the registry was asked; a cached answer keeps its original time).

## 5. Contacts

`interfaces/crm.d.ts` → `Contact`:

```ts
interface Contact {
  id: number
  company_id: number
  name: string
  email: string
  phone: string
  role_title: string
  tags: string[]
  status: ActiveArchivedStatus
  is_primary: boolean   // at most one per Company (FR-CRM-012)
  created_at: string
}
```

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/contacts` | 🟢 | Filters: `company_id`, `status`, `tag`, `search` (name/email). Backs `pages/crm/contacts/index.vue` and the Company detail page's contact list. Also the source of truth for `pages/crm/deals/create.vue`'s "Primary Contact" field, which must only offer contacts belonging to the Deal's selected Company: done client-side today via `contactsStore.byCompany(company_id)` (a thin wrapper over this same `company_id` relationship) since the store already holds every contact from one unfiltered fetch; a backend serving this at scale should either keep that filter server-side per request or ensure the frontend switches to `?company_id=` here instead of fetching everything. |
| `POST` | `/contacts` | 🟢 | Create. `company_id` and `name` are required, and `company_id` must name an existing, non-deleted Company (`422`, `fields.company_id: ["not_found"]`). `email`/`phone` must be valid formats and `role_title` an active job title (`422`). Duplicate email/phone against every non-deleted Contact (any Company) is `409` unless `?allow_duplicate=true`; see `POST /leads`. |
| `GET` | `/contacts/:id` | 🟢 | Single contact: `pages/crm/contacts/[id].vue`. |
| `GET` | `/contacts/:id/duplicates` | 🟢 | Possible duplicates, same shape and shared rule as `GET /leads/:id/duplicates` (§3). Other Contacts at any Company are candidates. Left out: Leads linked to it (`leads.contact_id`), at its Company, or whose converted Deal is on it (`deals.contact_id`); Prospects at its Company or converted into a Lead linked to it. Added 2026-12-12. |
| `POST` | `/contacts/:id/duplicates/dismiss` | 🟢 | "Not a duplicate", as `POST /leads/:id/duplicates/dismiss` (§3). Added 2026-12-12. |
| `PUT` | `/contacts/:id` | 🟢 | Update (full replace). `company_id` `0`/omitted keeps the current Company; a changed `company_id` must name an existing Company (`422`), while resending the current one is never re-checked. No duplicate `409` on update. |
| `PATCH` | `/contacts/:id` | 🟢 | Partial update (§1.6): only the keys sent change; same checks and effects as `PUT`. Added 2026-12-12. |
| `DELETE` | `/contacts/:id` | 🟢 | Soft delete (`deleted_at`/`deleted_by`; `status` is untouched). **Admin/Sales Manager only** (`403` otherwise). Delete and `POST /contacts/:id/restore` write `contact`/`deleted` and `contact`/`restored` audit entries (§8.5). |
| `POST` | `/contacts/import` | 🟢 | Bulk import; see §6.2. |
| `POST` | `/contacts/:id/merge` | 🟢 | Merge duplicate Contacts into `:id`. **Admin/Sales Manager only.** Sources may belong to other Companies; the target keeps its `company_id`. See "Merging duplicates" in §4. |

> `FR-CRM-012` (one Primary Contact per Company): saving a Contact with `is_primary: true` (Create, Update or a merge) clears `is_primary` on the Company's other Contacts in the same transaction. It's enforced by the handlers, not a unique index.

---

## 6. File uploads & bulk import

### 6.1 Conventions

- `multipart/form-data`, single field named `file`.
- Response for a single-file upload (Quote PDF, Contract signed doc): `{ data: { file_name: string, file_url: string, file_size: number, uploaded_at: string } }`; matches the optional fields already on `Quote` (`interfaces/crm.d.ts`).
- Max file size: 20 MB per file (10 MB until 2026-12-05), up to 5 files per request; returns `413` with the standard error envelope (§1.5) if exceeded.
- Allowed extensions: `.pdf .png .jpg .jpeg .doc .docx .xls .xlsx .csv`; anything else returns `400`. Deliberately excludes anything a browser would execute inline (`.html`, `.svg`, etc.), since uploaded files are served back from this API's own origin (see below).
- `file_url` is this API's own `/uploads/<key>` (`utils.UploadURL`), backed by `STORAGE_BACKEND` (`s3` in production, `local` for development); see "Downloads" below for who may open it. The contract stays the same whatever backs it; see [`s3-migration-plan.md`](s3-migration-plan.md).

- **Attachments (updated 2026-09-28).** `GET /attachments` requires `related_type` + `related_id` (`422` otherwise) and checks access to that record: deal/quote/prospect attachments are `403` for Production, a missing record is `404`. `POST /attachments` checks the record exists (`404`) and, for deal/quote/lead/prospect, that the caller may write to it (`403`), before storing the file. `external_url` must be an absolute `http(s)` URL (`422`). `/uploads/:key` also honours the `PASSWORD_CHANGE_REQUIRED` block.
- **Downloads (updated 2026-12-04).** `GET /uploads/:key` serves a file only through the record that points to it, with the attachment access rule (as `GET /attachments`): an Attachment's parent; an uploaded Quote as a `quote` parent and a signed Contract as its Deal, both `salesPipelineRoles` with a non-deleted Deal; a Project's job-closure evidence (`completion_files`/`completion_file_url`, added 2026-12-05) as a `project` parent. No access → `403`; a key no record points to, or whose parent is deleted → `404`. `Content-Disposition` carries the record's file name (attachment `file_name`; quote `file_name`, else its number; contract `contract-<id>-signed.pdf`), RFC 5987-encoded when not ASCII, with the stored extension appended if missing; PNG/JPEG are `inline` (preview), everything else `attachment`. Every download also sends `X-Content-Type-Options: nosniff`, a sandboxing `Content-Security-Policy` and `Cache-Control: private, no-store`. S3 calls time out (upload 1 min, download 2 min including streaming, delete 15 s) instead of hanging, and stored objects record their content type.
- **Stored files follow their record (added 2026-12-03).** `DELETE /attachments/:id` and `DELETE /quotes/:id` (both hard deletes) also delete the uploaded file from storage (S3 or disk); a link attachment (`external_url`) touches no file. A contract upload that replaces an earlier `signed_file_url` deletes the earlier file; an upload whose record then fails to save deletes its own file. Soft-deleted parents (Deal, Company, Lead…) keep their files so a restore brings them back. These storage deletes are best-effort: a failure is logged, never turned into an error for the request. `./api storage-backup [-mirror]` copies uploads missing from a second bucket (`BACKUP_S3_*`) into it, never removing anything unless `-mirror`. `./api storage-cleanup [-apply] [-min-age 24h] [-v]` (`internal/uploads`) reports, and with `-apply` deletes, stored files no `attachments.file_url`, `quotes.file_url` or `contracts.signed_file_url` points to; it only ever touches keys in the API's own `<nanos>-<uuid>.<ext>` form that are older than `-min-age`.

### 6.2 Bulk import (Companies/Contacts)

`POST /companies/import/rows` backs the frontend's generic import (`CrmImportMappedModal`, 2026-12-02): the browser reads any CSV/XLS/XLSX, the user maps its columns, and the mapped rows come here as JSON. The FlowAccount importer (`CrmImportContactsModal`) still writes through `POST /companies` / `POST /contacts`. The two CSV endpoints have no frontend caller.

| Method | Path | Status | Description |
|---|---|---|---|
| `POST` | `/companies/import` | 🟢 | Body: `file`, a `.csv` (XLS/XLSX is `400`) of at most 10 MB (`413`) and 5000 data rows (`400`), header row skipped. Columns `name,industry,size,website`; a row without `name` is skipped. A matched Company keeps its `name`, and an empty `industry`/`size`/`website` cell keeps the stored value. Response: `{ data: { created: number, updated: number, skipped: number, errors: { row: number, message: string }[] } }`. |
| `POST` | `/companies/import/rows` | 🟢 | JSON body `{ rows: { row: number, company: { name, website, industry, address }, contact?: { name, email, phone, role_title } }[] }`, 1–5000 rows (`422` `rows: required` when empty, `400` over the limit). `row` is the file's own row number, echoed in errors (defaults to index + 2). Each row is validated first and skipped, writing nothing, with an error `code`: `company_name_required`, `invalid_website` (domain check as on the Company form), `contact_name_required` (a contact cell is filled but not the name), `invalid_email`, `invalid_phone`, `invalid_role_title` (must be an active job title, matched case-insensitively and stored in the list's spelling), `nul_character`. A non-empty `industry` is added to the industry options (`EnsureActiveIndustry`, as the Company form does). Valid rows are written in one transaction with the CSV imports' own writers (`saveImportCompany`, `saveImportContact`): Companies first in file order (dedup as `/companies/import`; a matched one keeps its name, non-empty `industry`/`website`/`address` overwrite), then each row's Contact under that Company (dedup as `/contacts/import`). A write the database refuses is rolled back to its savepoint and reported as `company_save_failed` (the row's contact isn't attempted) or `contact_save_failed` (the Company stays). Response: `{ data: { companies: { created, updated }, contacts: { created, updated }, skipped: number, failed: number, errors: { row, code, message }[] } }`, errors sorted by row. |
| `POST` | `/contacts/import` | 🟢 | Same file rules and response. Columns `company_id,name,email,phone,role_title`; a row without `company_id`/`name`, or whose `company_id` isn't a whole number, is skipped (`invalid company_id`). Every `company_id` must exist (`422` before anything is written). Matches lower(email) within the row's Company only (never moves a Contact); an empty phone/role_title cell keeps the stored value. |

> `FR-CRM-014` specifies dedup by email/domain: Companies by website domain (with the name fallback below), Contacts by email within their Company. All three endpoints share it.

> Both imports save each row under its own savepoint: a row the database rejects is listed in `errors` and skipped, and the rest are still imported. A row containing a NUL byte is skipped while parsing.

> Company dedup resolution order: normalized website domain (case-insensitive, scheme/`www.`/path stripped) first, falling back to a case-insensitive/whitespace-trimmed name match only when the row or that Company has no website. A same-named row on a different domain creates a new Company. Matches are looked up in two indexed queries per import (on the `domain` column Create/Update/Import maintain, and on the normalized name), and rows earlier in the same file count too.

---

### 6.3 CSV exports

`GET /companies/export`, `/contacts/export`, `/deals/export`, `/products/export`, `/projects/export` and `/payments/export` (§7.5) are Admin/Sales Manager only. Each takes its List endpoint's filters, ignores pagination and covers every matching non-deleted row. The response is `text/csv` with `Content-Disposition: attachment`, streamed: rows are read 500 at a time with `LIMIT`/`OFFSET` over an order that ends in `id` (newest `created_at` first for the entity exports, oldest `paid_at` first for payments), so no row is skipped or repeated across pages. The first page is read before the `200` is sent, so a query that fails outright is a `500` with an error body; a failure on a later page can only cut the stream short. Every user-entered field is guarded against formula injection (a leading `=`, `@`, tab, CR, or a `+`/`-` that isn't a plain number gets a `'` prefix).

## 7. Deals, Activities, Tags, Quotes, Payments, Tasks

### 7.1 Deals

```ts
type DealStage = 'Lead' | 'Qualified' | 'Proposal Sent' | 'Negotiation' | 'Won' | 'Lost'
type DealStatus = 'open' | 'won' | 'lost'
type BusinessUnit = 'Project' | 'Product'

interface Deal {
  id: number
  company_id: number
  contact_id: number
  title: string
  value: number
  stage: DealStage
  status: DealStatus
  expected_close_date: string | null
  assigned_to: number | null
  channel: LeadSource
  business_unit: BusinessUnit | null
  business_unit_item: string | null   // free-text label, e.g. specific product/project name
  // Read-only (added 2026-10-01): when the Deal became Won (status won), null
  // while it isn't. Set by the server on every move into won (stage drag, PUT,
  // create, Lead convert), kept on later re-saves, cleared on a reopen/Lost.
  // Existing won Deals were backfilled from stage_entered_at. The dashboard and
  // win/loss report count "won this period" by it.
  won_at: string | null
  // The Accepted Quote this Deal's value is synced from
  // (FK quotes, ON DELETE SET NULL), null when value is the rep's own figure.
  // Server-managed; see "Deal value follows the Accepted quote" below.
  value_quote_id: number | null
  // Read-only, single-Deal responses only (GET/PUT /deals/:id, PATCH
  // /deals/:id/stage|reassign, POST /deals/:id/restore): that quote's
  // number. Lists omit it.
  value_quote_number?: string | null
  created_at: string
}
```

> **Deal value follows the Accepted quote.** When a Quote with priced items (subtotal > 0) becomes Accepted (created as `accepted`, or moved there by `PUT /quotes/:id`) the Deal's `value` is set, in the same transaction, to that quote's pre-VAT taxable amount rounded to satang (`utils.DealValueFromQuote`; revenue is the taxable amount, §7.4 "Quote totals"), and `value_quote_id` to the quote. A `deal` audit row `value_synced` records before `{value, value_quote_id}` / after `{value, value_quote_id, quote_number}`. An Accepted quote with no priced items (an uploaded PDF) changes nothing. When that quote leaves Accepted (→ rejected), `value_quote_id` is cleared, `value` is kept, and `value_unsynced` is audited (before `{value, value_quote_id, quote_number}`, after `{value, value_quote_id: null}`). Only drafts can be deleted, so a synced quote is never deleted through the API; the FK unlinks the Deal if the row is ever removed. While `value_quote_id` is set, `PUT /deals/:id` with a `value` that differs from the stored one by more than 0.005 is `422` `fields.value: ["synced_from_quote"]` (the message names the quote number); resending the stored value is fine, and the check is repeated under the Deal row lock so an accept landing mid-request can't be overwritten. Lead/Prospect convert is unaffected. **Backfill (once, at boot):** each non-deleted Deal whose latest Accepted quote (by `created_at`, then `id`) has priced items is linked only when its `value` already equals what that quote syncs (`utils.DealValueFromQuote`, to within 0.005); a Deal whose value differs is left unlinked and unchanged, and only counted in the boot log, so the boot never rewrites revenue.

**Route gate fixed 2026-09-10.** Every route below (including the nested Quote/Payment/Contract sub-resources further down this section) was previously open to any authenticated role, including Marketing/Production, despite §1.7 stating those two roles have "no access to Leads/Deals/any other resource." All are now Admin/Sales Rep/Sales Manager only (`PATCH /deals/:id/reassign`, further down, keeps its own stricter Admin/Sales-Manager-only gate). **Updated 2026-09-23 (FR-CRM-123):** Marketing joined that set (`salesPipelineRoles`), so today it is Admin/Sales Rep/Sales Manager/Marketing, with only Production kept out. The same applies to the Lead routes in §3.

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/deals` | 🟢 | Admin/Sales Rep/Sales Manager only (see route-gate note above). Filters: `stage`, `status`, `company_id`, `assigned_to`, `business_unit`, `channel`, `search` (title). `sort=company_name` resolved via a join (Deal has no such column). Backs both `pages/crm/deals/index.vue` (Kanban) and the dashboard's `filteredDeals`. |
| `POST` | `/deals` | 🟢 | Admin/Sales Rep/Sales Manager only. Create. `value` must be ≥ 0; `expected_close_date`, if supplied, must parse as either a plain `YYYY-MM-DD` date or a full ISO 8601 timestamp (the two shapes the frontend actually sends): `422` otherwise on either field. `stage`/`channel` must be an active `PipelineStage`/`LeadSourceOption` (§8.8); `probability`, if supplied, must be 0–100; `lost_reason` is required once `stage`/`status` moves to Lost. |
| `GET` | `/deals/:id` | 🟢 | Admin/Sales Rep/Sales Manager only. Single deal: `pages/crm/deals/[id].vue` Overview tab. |
| `PUT` | `/deals/:id` | 🟢 | Admin/Sales Rep/Sales Manager only. Full update. Same validation as Create (`422` with `error.fields`). An omitted `stage`/`status` keeps the stored one; a move from a Won/Lost stage to an open one reopens the Deal (status `open`, `lost_reason` cleared). A stage change writes a `stage_changed` audit entry and a company Activity, same as `PATCH /deals/:id/stage`. A Sales Rep may keep or claim the Deal but not reassign or unassign it (`403`); a changed `assigned_to` must be an active sales-role user (`422`) and writes a `reassigned` audit entry; a `value`/`company_id` change writes an `updated` entry. While the value is synced from a quote, a different `value` is `422` `synced_from_quote` (see "Deal value follows the Accepted quote" above). Moving a protected Won Deal out of Won follows the `DELETE` rule below. The response adds `value_quote_number`. An unchanged `channel` isn't re-checked against the active `LeadSourceOption`s (same rule as `PUT /leads/:id`'s `source`), since a converted Lead's source becomes the Deal's channel; a changed one must still be active (`422`). |
| `PATCH` | `/deals/:id` | 🟢 | Partial update (§1.6): only the keys sent change; same checks and effects as `PUT`, including the Won guard (`?reason=`), the `synced_from_quote` value lock and `stage_entered_at` on a real stage change. Added 2026-12-12. |
| `PATCH` | `/deals/:id/stage` | 🟢 | Admin/Sales Rep/Sales Manager only. Body: `{ stage: DealStage, position?: number, lost_reason?: string }`. Dedicated endpoint for the Kanban drag-and-drop (`CrmPipelineBoard`'s `@move`) so the backend can also update `status` (open/won/lost) and fire `FR-CRM-064`'s auto Customer-Product creation (§8.2) in one transaction when stage becomes `Won`. **Kanban `position`** (optional number, ±1e9): the card's order within its destination lane; the client sends the midpoint of the two neighbors it was dropped between. Omitted + lane changed → appended to the end of the new lane; omitted + same lane → unchanged. If the drop lands within 1e-6 of another card, the whole lane is renumbered 1..n (same order) and the response carries `X-Lane-Rebalanced: true` (CORS-exposed): the client must refetch the lane, since its other cards' positions changed. Every other path that puts a card in a lane (Create, a `PUT` that changes stage/status, Lead→Deal and Prospect→Lead conversion) appends it to the end. List endpoints accept `?sort=position` / `-position`; ties are broken by `id`. **`lost_reason`** (`price`/`timing`/`competitor`/`no_budget`/`other`, else `422`) is required on a move into a Lost stage (`422`, `fields.lost_reason: ['required']`), same as `PUT`, except when the Deal is already Lost with a reason stored (repositioning within the lane); it's ignored for any other stage, and a move into an open stage clears it. A move into Won needs a signed contract when `require_signed_contract_before_won` is on (`422` `fields.stage: ['requires_signed_contract']`, §8.1). Moving a protected Won Deal out of Won follows the `DELETE` rule below. **`outcome_review`** (optional, added 2026-12-14, §7.1a): a review's editable fields (no `result`). On a move INTO Won or Lost (status not already won/lost) it is validated (`422`, field keys prefixed `outcome_review.`, e.g. `outcome_review.summary`) and created in the same transaction with result `won`/`lost`, plus an `outcome_reviewed` audit entry; a move into Lost with it may omit `lost_reason`, which is then derived from the review's `primary_reason` (`outcomes.lost_reason_map`). Ignored on any other move; the response is unchanged. |
| `DELETE` | `/deals/:id` | 🟢 | Admin/Sales Rep/Sales Manager only. Soft-delete (§1.6): recoverable via Trash/Restore below. Writes a `deleted` audit entry (Restore writes `restored`). **Won Deals with money:** a Deal with status `won` and a non-deleted Payment, any Payment Installment, or a Contract stored as `signed` is `409` `WON_DEAL_PROTECTED` for anyone but Admin/Sales Manager; a manager must pass `?reason=` (max 500 chars, else `409` `REASON_REQUIRED`), which is stored in the audit entry. The same rule applies to moving such a Deal out of Won (to an open stage or Lost) via `PUT /deals/:id` or `PATCH /deals/:id/stage`, which then also writes a `won_reversed` audit entry with the reason. |
| `GET` | `/deals/trash` | 🟢 | Sales Manager/Admin only. List soft-deleted deals, paginated like `GET /deals`. `?search=` (added 2026-09-10) matches against `title`. |
| `POST` | `/deals/:id/restore` | 🟢 | Sales Manager/Admin only. |
| `PATCH` | `/deals/:id/reassign` | 🟢 | Sales Manager/Admin only. Body: `{ assigned_to: number }`. |
| `PATCH` | `/deals/bulk-reassign` | 🟢 | Sales Manager/Admin only. Body: `{ ids: number[], assigned_to: number \| null }`. |
| `PATCH` | `/deals/bulk-tag` | 🟢 | Sales Manager/Admin only. Body: `{ ids: number[], tags: string[], mode: 'set' \| 'add' }`. |
| `PATCH` | `/deals/bulk-archive` | 🟢 | Sales Manager/Admin only. Soft-deletes every listed Deal in one transaction. Won Deals with money (see `DELETE` above) are skipped, not archived; returns `200 { archived: number[], skipped: [{ id, reason: 'won_deal_with_money' }] }`. |

### 7.1a Outcome reviews and post-closure notes (Deal Outcome Factors): added 2026-12-14

Why a Deal was Won/Lost, why a Lead was Qualified/Disqualified (`OutcomeReview`, table `outcome_reviews`), and notes added after it closed (`OutcomeNote`, table `outcome_notes`). Code lists (reasons per result, lost reason → `lost_reason` map, competitor and pricing reasons, decision factors, ratings, decision criteria, note types, limits) are fixed and published in the rules contract under `outcomes` (§1.8).

```ts
interface OutcomeReview {
  id: number; entity_type: 'deal' | 'lead'; entity_id: number
  result: 'won' | 'lost' | 'qualified' | 'disqualified'
  primary_reason: string              // in outcomes.reasons[result]
  other_reasons: string[]             // ≤5, unique, never the primary; [] when none
  decision_date: string               // 'YYYY-MM-DD', required, not after today (server-local)
  summary: string                     // required, trimmed, ≤2000
  deal_value: number | null           // Deal's value when the review was created (server-set); null on a Lead review
  factors: Record<string, string>     // deal only: factor key → rating; {} when none
  competitor_name: string             // deal only, ≤200; required for a competitor lost reason
  competitor_selected: boolean | null // deal only
  competitor_advantage: string; competitor_price_feedback: string   // deal only, ≤2000
  decision_maker: string              // ≤200
  decision_criteria: string[]         // criteria codes, unique; [] when none
  customer_feedback: string; customer_concerns: string; went_well: string
  improvements: string; recommendation: string                       // ≤2000 each
  reviewed_by: number; updated_by: number; created_at: string; updated_at: string
}
interface OutcomeNote {
  id: number; entity_type: 'deal' | 'lead'; entity_id: number
  note_date: string                   // 'YYYY-MM-DD', required, not after today
  note_types: string[]                // optional tags from outcomes.note_types, unique, [] when none
  content: string                     // required, trimmed, ≤2000
  created_by: number; created_at: string; updated_at: string
}
```

On a Lead review the deal-only fields are stored empty (`factors` `{}`, `competitor_*` `""`/`null`, `deal_value` `null`) whatever was sent. Optional text fields are strings (`""` = empty), never `null`. Validation errors are `422` with `fields` keyed by the JSON field name and codes `required` / `invalid` / `too_long` (`factors` for a bad factor key or rating, the list field for a bad list entry; more than 5 `other_reasons` is `too_long`). All field errors are reported at once.

Access follows the parent: reads for anyone who may read it (deal routes: `salesPipelineRoles`; lead routes: `salesPipelineRoles`); creating/editing a review or adding a note needs `CanWrite` on the parent's `assigned_to` (Sales Rep own or unassigned; Admin/Sales Manager all) → `403`; a note is edited/deleted by its author or Admin/Sales Manager. A missing or soft-deleted parent is `404`.

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/deals/:id/outcome-reviews`, `/leads/:id/outcome-reviews` | 🟢 | `OutcomeReview[]`, newest first (`created_at DESC, id DESC`). A record may have several (closed, reopened, closed again); the UI shows the newest. |
| `POST` | `/deals/:id/outcome-reviews`, `/leads/:id/outcome-reviews` | 🟢 | `201 OutcomeReview`. Body = editable fields + `result`. `result` must be the record's current outcome: a Deal's status (`won`/`lost`); a Lead's `qualified` in the Qualified-flagged stage, `disqualified` in the Disqualified-flagged one (§8.8); else `422 fields.result: ['invalid']` (`['required']` when missing). Writes an `outcome_reviewed` audit entry (`after: { outcome_review_id, result, primary_reason }`). On a lost Deal / a disqualified Lead the new (newest) review's `primary_reason` also sets `lost_reason` (mapped) / `disqualified_reason`. |
| `PUT` | `/outcome-reviews/:id` | 🟢 | `200 OutcomeReview`. Full replace of the editable fields, same validation; `result`, entity, `deal_value` and `reviewed_by` stay (a sent `result` is ignored), `updated_by` is set. Editing the newest review of a currently Lost Deal re-syncs `lost_reason`; of a Lead still in the Disqualified stage, `disqualified_reason`. |
| `GET` | `/deals/:id/outcome-notes`, `/leads/:id/outcome-notes` | 🟢 | `OutcomeNote[]`, `note_date DESC, id DESC`. |
| `POST` | `/deals/:id/outcome-notes`, `/leads/:id/outcome-notes` | 🟢 | `201 OutcomeNote`. Body `{ note_date, note_types?, content }` (`note_types` optional: zero or more tags, so a note can be tagged later; `422 fields.note_types` `invalid`/`duplicate`). |
| `PUT` | `/outcome-notes/:id` | 🟢 | `200 OutcomeNote`. Full replace of `note_date`, `note_types`, `content`. `content` is sanitized HTML or plain text (allow-list as Activity notes, §7.2), max 2000 characters of its plain-text view and 20000 raw bytes. Author or manager. |
| `DELETE` | `/outcome-notes/:id` | 🟢 | `204`. Hard delete. Author or manager. |

A review can also be captured with the move that closes the record: `outcome_review` on `PATCH /deals/:id/stage` (§7.1) and `PATCH /leads/:id/status` (§3). A Lead merge moves the sources' reviews and notes to the target (`moved.outcome_reviews`, `moved.outcome_notes`).

### 7.2 Activities

```ts
// 'note' added 2026-09-10: covers both a manually-logged freeform note and
// a system-generated entry (a Prospect/Lead/Deal status/stage change, see
// the LogCompanyActivity row below).
type ActivityType = 'call' | 'email' | 'meeting' | 'line' | 'note'
type ActivityRelatedType = 'contact' | 'company' | 'deal' | 'prospect'   // 'prospect' added 2026-09-01 for §3a

interface Activity {
  id: number
  type: ActivityType
  subject: string
  notes: string
  related_type: ActivityRelatedType
  related_id: number
  created_by: string
  created_at: string
  mentioned_user_ids: number[] | null   // added 2026-12-02 (FR-CRM-034): teammates the notes @mention, each notified in-app (§7.8)
}
```

**Rich-text notes (2026-12-17).** `notes` is sanitized HTML or legacy plain text, in the same field. On every write (`POST`/`PUT /activities`, `POST /open/activities`) it is cut to the allow-list `p br strong b em i u s strike ul ol li blockquote code pre a h2 h3 hr span` (`a`: `href` with http/https/mailto/tel only, forced `target="_blank" rel="noopener noreferrer nofollow"`; `span`: only a digits-only `data-mention`; everything else removed, disallowed tags keep their text, script/style lose theirs), and the result is stored (idempotent). A value with no `<` is plain text and stored unchanged. Raw size over 20000 bytes is `422 notes too_long`; a body with no text and no `hr` counts as empty (create stores `""`; edit with a blank subject too is `422 required`). Mentions: the editor writes `<span data-mention="<userId>">@First Last</span>`; `mentioned_user_ids` works as below, and when omitted the ids are taken from `data-mention`; the "still named in the text" check uses the plain-text view. Mention notification bodies are plain text (`utils.HTMLToText`), and `GET /activities?search=` matches text, not tags (entity-encoded characters such as `&amp;` still match their encoded form: a known limitation). Open API and webhooks return the stored HTML. The same sanitizer applies to Team Board comment `body` (§7.9: max 4000 characters of the plain-text view) and Outcome note `content` (§7.1a: max 2000), both also capped at 20000 raw bytes; Task `description` (§7.6: `POST`/`PATCH /tasks`, campaign bulk tasks, `/open/tasks`) and Team Board card `description` (§7.9) use it too: optional, an empty body stores `""`, only the 20000-byte raw cap applies (`422 description too_long`), and `GET /tasks?search=` / `GET /team-board/cards?q=` match text, not tags. Lead, Potential Customer (Prospect) and Company `notes` use it as well (`POST`/`PUT`/`PATCH` on `/leads`, `/prospects`, `/companies`; same optional rules as Task `description`: an empty body stores `""`, only the 20000-byte raw cap applies as `422 notes too_long`, and resending the unchanged stored value is always accepted); the Companies CSV export writes the plain-text view. Deal, Contact, Quote, Project and Ad Campaign `notes`, other descriptions and Outcome review text stay plain.

**@mentions (added 2026-12-02, `FR-CRM-034`).** The note keeps plain readable text (`@First Last`, the teammate's `name` exactly as `GET /team-members` gives it) and `POST /activities` takes the picked users' ids alongside it as `mentioned_user_ids: number[]` (optional). An id counts only if its user is active, isn't the author, and `@<their name>` (case-insensitive, no word-boundary check so Thai text that runs straight on still matches) is still in `notes`; others are dropped silently (no `422`: a teammate deactivated mid-typing shouldn't block the save), duplicates collapse, at most 50 are looked up. Each one kept gets a `mention` notification (§7.8) in the same transaction as the activity, and the activity's `mentioned_user_ids` records exactly those. Why ids + text rather than a `@[Name](user:ID)` token: the ids say who without parsing names that repeat or contain spaces, while the notes stay readable everywhere they already go (CSV, Open API, webhooks, older clients). `POST /open/activities` accepts the same field.

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/activities` | 🟢 | Filters: `related_type`, `related_id` (required together), `type`. Backs the timeline on Deal/Company/Contact detail pages. **2026-09-25 (server-side paging for `/crm/activities`):** `related_type` may now be sent alone (every activity on that kind of record; `related_id` without `related_type` is still a 400); new `search` (case-insensitive literal substring on subject/notes **or** the linked record's display name). New `include_stage_changes=true` interleaves Deal stage-change history (the `deal`/`stage_changed` audit rows `GET /audit-log` already exposes to every pipeline role) into the same list via a SQL `UNION ALL`, so it is filtered, counted, sorted (`created_at`, newest first by default) and paged server-side. Those rows come back as `{ kind: "stage_change", type: "stage_change", related_type: "deal", related_id: <deal id>, from_stage, to_stage, created_by, created_at }`; real activities get `kind: "activity"` (ids are unique per kind only: key rows by kind+id). `type=stage_change` narrows to stage rows, any other `type` or a `related_type` other than `deal` drops them, and `search` matches a stage row's from/to stage or its Deal's title. Ignored (plain list returned) for a role outside the audit-log gate (e.g. Production). Without the flag the response is exactly the plain Activity list, so detail-page timelines are unaffected. |
| `POST` | `/activities` | 🟢 | Create: `FR-CRM-031`'s manual entry form. `created_at` (added 2026-09-10, optional) lets a caller backdate a manually-logged Activity, e.g. "mark as contacted on `<past date>`" from the Company page: rejected (`422`) if it's in the future; omitted, GORM's default `created_at` convention stamps the current time as usual. **First contact (2026-12-30):** a `call`, `email`, `meeting` or `line` (LINE chat, added 2026-12-31) on a Lead still in the default Lead status (the first active one) moves it to the next active status by `sort_order`, with everything `PATCH /leads/:id/status` does (company activity, card position, rescore, `lead.updated`). Only if that next status has no qualified/disqualified/parked flag, the Lead isn't converted, and the caller could have made the move (a sales pipeline role, the ownership rule; an API key also needs `leads:write`). The `201` body then has `lead_status`, the new status name; the key is absent when nothing moved. A failed move is logged and the activity still saves. The write also closes the alert Tasks it answers (§7.6). |
| `PUT` | `/activities/:id` | 🟢 | Edit (added 2026-12-04): **author only** (`created_by_id` = caller; anyone else, managers and Admin included, gets `403`). Body `{ type?, subject, notes, mentioned_user_ids? }`: `type` omitted/empty keeps the current one; `subject` and `notes` are replaced, and can't both be blank (`422` on `notes`). The record it's on (`related_type`/`related_id`) and `created_at` can't change. Mentions are re-resolved against the new `notes` like on create; only a teammate the note didn't already mention gets a `mention` notification. Stamps `edited_at`. Activities now also return `created_by_id` (the author's user id) and `edited_at` (`null` until edited). |
| `DELETE` | `/activities/:id` | 🟢 | Delete. |
| **Side effect, not a separate endpoint** | - | Added 2026-09-10. `DealHandler.Update`/`UpdateStage`, `LeadHandler.Update`, and `ProspectHandler.Update`/`Convert` each write a `type: "note"` company-scoped Activity (`utils.LogCompanyActivity`, same transaction as the save) whenever the record's `stage`/`status` actually changes; this is what makes `Company.last_activity_at` (§4) reflect that the customer was actually contacted, rather than only counting a manually-logged Activity. A no-op save that resubmits the same `stage`/`status` (the "edit this record" case, not an actual transition) does not log one. |

### 7.3 Tags

```ts
type TagCategory = 'Tier' | 'Industry' | 'Priority'
type TagStatus = 'active' | 'inactive'

interface Tag {
  id: number
  name: string
  category: TagCategory
  description: string
  status: TagStatus
  created_at: string
}
```

Tags are a shared taxonomy referenced by Company/Deal/Contact: writes are Admin/Sales-Manager only (same `managerRoles` gate as Deal/Lead bulk actions) since renaming or deactivating a tag affects filtering/reporting for every user, not just its creator; `GET` stays open to every authenticated role since tag pickers on Company/Deal/Contact forms need it regardless of role.

| Method | Path | Auth | Status | Description |
|---|---|---|---|---|
| `GET` | `/tags` | any authenticated | 🟢 | Filters: `category`, `status`, `search` (name). Backs `pages/crm/tags/index.vue`. |
| `POST` | `/tags` | Admin, Sales Manager | 🟢 | Create. |
| `PUT` | `/tags/:id` | Admin, Sales Manager | 🟢 | Update. |
| `DELETE` | `/tags/:id` | Admin, Sales Manager | 🟢 | Soft-delete (`status: 'inactive'`). |

### 7.4 Quotes

```ts
type QuoteStatus = 'draft' | 'sent' | 'accepted' | 'rejected'
// 'expired' is a fifth, read-derived-only value: never settable directly via
// Create/Update, only ever returned by GET/List once a Sent quote's
// validity_date has passed (Quote.EffectiveStatus); see quotes-expiring-soon
// (§8.4) for the forward-looking mirror of this same check.

type QuotePriceType = 'excl_tax' | 'incl_tax'   // excl_tax adds 7% VAT on top; incl_tax backs it out of the prices (see "Quote totals" below)

interface QuoteItem {
  description: string
  qty: number
  price: number
  product_id?: number       // when set, the backend snapshots that Product's current name/price into
                             // description/price at save time: later Product edits don't retroactively
                             // change a saved quote
  discount_percent?: number // 0-100, reduces this item's own line total; independent of Quote.discount_total
}

interface Quote {
  id: number
  deal_id: number
  number: string | null          // generated, immutable document number (e.g. "QT2026080004"), assigned once at Create
  scope_of_work: string          // free-text engagement narrative, printed above the line-items table on export
  items: QuoteItem[]
  reference_number: string | null  // free-text, user-entered (e.g. the customer's own PO number)
  issue_date: string | null        // the quote's "as of" date
  validity_date: string | null
  credit_days: number
  price_type: QuotePriceType
  vat_enabled: boolean            // Thailand's fixed 7% VAT; no separate rate field, 7% is statutory
  wht_enabled: boolean            // withholding tax; varies by service type, so has its own rate
  wht_rate: number
  discount_total: number          // flat currency amount, subtracted once from the items' summed subtotal
  notes: string | null            // prints on the exported PDF (payment terms, validity terms, etc.)
  internal_notes: string | null   // never printed on the exported PDF
  status: QuoteStatus | 'expired'
  file_name?: string
  file_url?: string
  file_size?: number
  uploaded_at?: string
  extraction_status?: 'ok' | 'partial' | 'failed'   // see note below, only set on PDF-uploaded quotes
  extraction_warnings?: string[]
  revision_of_id: number | null    // set by Duplicate: the root quote of this revision chain
  revision_no: number              // 0 on an original, chain max + 1 on each copy
}
```

> **Lifecycle.** Status moves: draft → sent/accepted/rejected, sent → draft/accepted/rejected, accepted → rejected, rejected → none (`409` otherwise). A Sent quote shown as `expired` can't be accepted. An Accepted/Rejected quote is read-only apart from that status move (`409`). At most one Accepted quote per Deal (`409` naming the existing one); a status change takes the Deal row lock first, so two concurrent accepts on one Deal can't both win. Every `PUT` re-checks under a row lock that the stored status is still the one it validated against, else `409` ("changed … meanwhile; reload it"). Only drafts can be deleted. Invalid items (`qty` ≤ 0, `price` < 0, `discount_percent` outside 0–100), `discount_total` above the subtotal (`ComputeQuoteTotals`' subtotal, each line rounded to satang as printed), `wht_rate` outside 0–100 or an unparseable `issue_date`/`validity_date` are `422` with `error.fields`. Status changes are audited (`quote`/`status_changed`). Accepting a priced quote syncs the Deal's `value` to its taxable amount and sets `deals.value_quote_id`; rejecting it clears the link (§7.1, "Deal value follows the Accepted quote").

> **FlowAccount PDF extraction.** `POST /deals/:dealId/quotes/upload` attempts best-effort field extraction from an uploaded FlowAccount quotation PDF, pre-filling `number`/`scope_of_work`/`items`/dates/totals instead of leaving the Quote fully blank. `extraction_status`/`extraction_warnings` are `nil`/empty for every Quote created the normal line-item way (extraction never runs for those); they're only set on the upload path:
> - `"ok"`: every field extraction looked for was found and self-consistent.
> - `"partial"`: some fields extracted; `extraction_warnings` lists what's missing or suspect (e.g. a recomputed total that doesn't match the PDF's printed one); the rep should double-check those before Sending.
> - `"failed"`: the upload still succeeds and the file is still attached, but the PDF didn't look like a FlowAccount export at all (or had no readable text layer), so nothing was pre-filled.

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/deals/:dealId/quotes` | 🟢 | List quotes for a Deal. `status` on each row reflects `EffectiveStatus` (may report `expired`), not necessarily the raw stored value. |
| `POST` | `/deals/:dealId/quotes` | 🟢 | Create a line-item quote. `number` is always server-generated, not client-settable. |
| `POST` | `/deals/:dealId/quotes/upload` | 🟢 | Upload a PDF quote (§6.1): sets `file_name/file_url/file_size/uploaded_at` and attempts FlowAccount field extraction (see above), setting `extraction_status`/`extraction_warnings` and pre-filling whatever fields it could read; `items` stays empty only if extraction found none. |
| `GET` | `/quotes?search=&page=&per_page=` | 🟢 | **Added 2026-10-01**: list/search quotes across all Deals for the global search bar. `search` is a case-insensitive substring match on `number`, `reference_number` or the parent Deal's `title`; newest first. Same paginated envelope as `GET /deals` (`data, page, per_page, total, total_page, next, prev`). Each row is the Quote (effective `status`) plus `deal_title`. Quotes on soft-deleted Deals are excluded. `salesPipelineRoles` (Production `403`); no per-rep row scoping, same as `GET /deals`. |
| `GET` | `/quotes/:id` | 🟢 | **Added 2026-10-01**: one Quote (effective `status`) plus `deal_title`, for the full-page Quote editor. Read-only, no `CanWrite` check. `salesPipelineRoles` (Production `403`); `404` if the Quote is missing or its Deal is soft-deleted. |
| `PUT` | `/quotes/:id` | 🟢 | Update status/items and every other field above (`number` excepted: immutable after Create). Lifecycle rules above. |
| `POST` | `/quotes/:id/duplicate` | 🟢 | New Draft copy on the same Deal (the way to revise an Accepted/Rejected quote): every editable field copied, new `number`, `issue_date` = today, `validity_date` = today + the original's issue→validity gap (else + `credit_days`, else null). `revision_of_id` = the chain's root quote, `revision_no` = the chain's highest + 1 (the root row is locked, so concurrent duplicates get distinct numbers). The original is unchanged. |
| `DELETE` | `/quotes/:id` | 🟢 | Delete a draft (`409` for any other status), including its uploaded PDF in storage. |
| `GET` | `/quotes/:id/export-pdf` | 🟢 | `FR-CRM-042`: returns a generated PDF (`github.com/go-pdf/fpdf`): document number, scope of work, line items table (with per-item discount and tax/WHT totals), Deal/Company/Contact header (Company address with postal code, tax ID with branch, same `utils.CompanyPartyLines` block as the Contract PDF, since 2026-09-27), validity date, status, and `notes` (never `internal_notes`). Read-only, same access level as List (no `CanWrite` ownership check). **Rebuilt 2026-12-02 as a company template** (`utils.RenderQuotePDF`, same path and response: `application/pdf`, `attachment; filename="quote-<id>.pdf"`): bilingual Thai/English A4 quotation; letterhead from the §8.6 company profile (name, English name, address, tax ID + branch, phone/email/website), title with a status stamp unless Sent (ฉบับร่าง/DRAFT, ACCEPTED, REJECTED, EXPIRED), number/revision/date (`issue_date`, else the created day)/valid-until/credit/reference panel, customer panel (Company legal name, address + postal code, tax ID + branch, Contact name/title/phone/email), Deal title and the Deal's assignee as sales contact, price type, scope of work, line items (No./Description/Qty/Unit price/Disc. %, only when some line has one/Amount; the header repeats on each page and a row never splits), totals rows taken only from `ComputeQuoteTotals` (Subtotal, Discount, Amount before VAT + VAT 7%, "included" for `incl_tax`, Total + Withholding tax when WHT is on, Grand Total = `grand_total`), the grand total in Thai words (`utils.BahtText`, e.g. "หนึ่งพันบาทถ้วน"), Notes, the company's `quote_terms`, and Quoted by / Accepted by signature blocks anchored to the foot of the last page; page footer "หน้า n / N". Thai renders with the embedded Sarabun font, and stacked marks (ที่, เมื่อ, ปี่, น้ำ) are positioned from Sarabun's GPOS anchors by `utils.ThaiText`, since fpdf does no OpenType shaping; text still copies/searches as typed. Long Thai text wraps between character clusters (`utils.WrapText`), never splitting a vowel or tone mark from its consonant. |

> **Quote totals (`utils.ComputeQuoteTotals`, 2026-10-01).** Every step rounds to satang (`utils.RoundSatang`, half up, same as the frontend's `roundSatang`), and the frontend's `useQuoteTotals` mirrors it operation for operation: line = qty × price × (1 − discount_percent/100); subtotal = Σ lines; net = subtotal − `discount_total`. `excl_tax`: taxable = net, VAT = taxable × 7%. `incl_tax` (prices already include VAT): taxable = net × 100/107, VAT = net − taxable, so taxable + VAT is exactly what was quoted. VAT off: taxable = net for both. WHT = taxable × `wht_rate`% (pre-VAT). Grand total = taxable + VAT − WHT. Before this, `incl_tax` was a label only and VAT was added on top again: overstating tax-inclusive quotes with VAT on by 7% in the PDF, the Outstanding Balance receivable, and expiring-soon `total_value`. Receivable (`utils.DealReceivable`) = latest Accepted Quote's taxable + VAT when priced, else Deal value; revenue is the taxable amount. The PDF prints "Amount before VAT" and "VAT (7%, included)" for `incl_tax`. **Quotes priced before the fix keep their totals:** a one-time boot migration (`database.KeepLegacyInclTaxQuoteTotals`) switched every sent/accepted/rejected `incl_tax` quote with VAT on created before the fix merged (2026-10-01 04:43 UTC) to `excl_tax`, which is exactly the old calculation, so what the customer was sent doesn't change; Deals linked to one (`value_quote_id`) were unlinked with their value kept. Drafts and later quotes use the tax-inclusive rule above.

### 7.5 Payments

```ts
type PaymentMethod = 'cash' | 'transfer' | 'card' | 'other'

interface Payment {
  id: number
  deal_id: number
  amount: number                    // cash received, net of WHT, > 0
  paid_at: string                   // not after today (server-local)
  method: PaymentMethod
  note: string
  wht_amount: number                // withholding tax deducted, >= 0; settles like cash
  wht_certificate_received: boolean // the 50 ทวิ certificate has arrived
  document_number: string | null    // FlowAccount receipt/tax-invoice number, max 64, unique among non-deleted payments
  installment_id: number | null     // a PaymentInstallment of the same Deal, settled first
  created_by: number | null
  updated_by?: number          // omitted until someone edits the card
  deleted_by: number | null
}
```

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/deals/:dealId/payments` | 🟢 | `{ payments, total_paid, total_wht, total_settled }`: the Deal's non-deleted Payments, newest `paid_at` first, with `total_paid` = Σ `amount`, `total_wht` = Σ `wht_amount`, `total_settled` = their sum. Backs the Deal detail page's Payments tab. |
| `POST` | `/deals/:dealId/payments` | 🟢 | Create: backs `components/Crm/AddPaymentModal.vue`. `422` on a Lost Deal (`fields.deal_id`); `422` when `paid_at` is after today, server-local (`fields.paid_at`); `409` when a non-empty `document_number` is already on another non-deleted Payment (any Deal); `422` `fields.amount: ['exceeds_receivable']` when the Deal's cash + WHT would pass its receivable (latest Accepted Quote's taxable amount + VAT when it has priced items, else the Deal value) by more than 0.005, unless the body has `allow_overpayment: true`. The receivable and document-number checks run under the Deal row lock (and a per-number advisory lock), so concurrent saves can't both slip past them. |
| `GET` | `/payments/export?date_from=&date_to=&deal_id=&company_id=&method=` | 🟢 | Admin/Sales Manager only (same gate as the other CSV exports; `403` otherwise). CSV (`text/csv`, `Content-Disposition: attachment; filename="payments-YYYYMMDD.csv"`, today server-local; no BOM, like the other exports; formula-injection guarded). Every non-deleted Payment on a non-deleted Deal, oldest `paid_at` first (then `id`). Columns: `Paid At` (YYYY-MM-DD, server-local), `Document Number`, `Deal ID`, `Deal`, `Company`, `Amount` (cash), `WHT Amount`, `Total` (amount + WHT), `Method`, `Installment ID`, `Installment Due Date`, `Note`, `Created By` (first + last name). Filters: `date_from`/`date_to` on `paid_at`, inclusive server-local days (`utils.ParseDateRange`; `422` for a bad or reversed range), `deal_id`, `company_id` (the Deal's Company), `method` (`422` when not a positive integer / not a `PaymentMethod`). Streamed in pages like the other exports (§6.3). |
| `PUT` | `/payments/:id` | 🟢 | Partial merge. Same `paid_at`, `document_number` (only when changed) and overpayment (only when the payment's cash + WHT goes up) checks as Create. |
| `DELETE` | `/payments/:id` | 🟢 | Soft delete (`deleted_at`/`deleted_by`). A deleted Payment drops out of every list, total, report and installment status. |

Create/Update/Delete each write an audit entry (`entity_type: 'payment'`, actions `created`/`updated`/`deleted`, before/after snapshots; `after.overpayment_allowed: true` when `allow_overpayment` was needed). An `updated` entry is written only when something changed.

### 7.5a Payment Installments: added 2026-09-15

A planned installment (amount + due date) a rep defines on a Won Deal's payment schedule *before* money actually arrives: distinct from `Payment` above, which only records money already received. No status is stored: every read derives it from a shared **waterfall** allocation (`utils.ComputeInstallmentStatuses`, `internal/utils/payment_schedule.go`) against the Deal's actual `Payment` total; installments sorted by `due_date` ascending, money applied to the earliest ones first. This reconciliation model (rather than an explicit link from one `Payment` to one installment) was confirmed with the business owner as the intended tradeoff: it needs no change to how Payments are logged today, at the cost of not being able to say *which* Payment satisfied *which* installment.

```ts
interface PaymentInstallment {
  id: number
  deal_id: number
  amount: number
  due_date: string
  note: string
}

type InstallmentComputedStatus = 'paid' | 'partial' | 'overdue' | 'upcoming'
// 'paid' once covered to within 0.005 baht (float rounding on cash + WHT).
// 'overdue' from the calendar day after due_date (server-local), not on the
// due date itself, since 2026-09-27, matching the report's days_overdue.

interface InstallmentStatus {
  installment: PaymentInstallment
  covered: number               // how much of `amount` the waterfall has allocated to this installment
  status: InstallmentComputedStatus
}
```

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/deals/:dealId/payment-installments` | 🟢 | Returns `InstallmentStatus[]`; every installment on the Deal plus its derived status. Backs the Deal detail page's Payment Schedule section. Also exposed read-only to API keys as `/open/deals/:dealId/payment-installments` (§8.9, added 2026-09-25). |
| `POST` | `/deals/:dealId/payment-installments` | 🟢 | Body: `{amount, due_date, note}`. `amount` must be `> 0`, `due_date` is required. No validation against the Deal's value or existing installments' total: permissive, matching `Payment`'s own lack of a "can't exceed deal value" check. Same `dealForSubResource`/`CanWrite` RBAC as Payments/Quotes/Contracts (only the Deal's assigned Sales Rep, or Admin/Sales Manager, may create). |
| `POST` | `/deals/:dealId/payment-installments/bulk` | 🟢 | Body: `{ installments: [{amount, due_date, note}] }`; one batch insert + one audit-log entry; per-row rules as Create, non-empty, all-or-nothing. **2026-10-01:** `422`, `fields.installments: ["exceeds_receivable"]` (nothing inserted) when the Deal's existing installments (paid ones included) + the batch would total more than its receivable (the Outstanding Balance rule, `utils.DealReceivable`), to the satang. Skipped when the receivable is 0 (no Accepted Quote and no Deal value). Checked under the Deal row lock, so concurrent batches can't together pass the receivable. The single-row Create above stays permissive. |
| `PUT` | `/payment-installments/:id` | 🟢 | Same body/validation as Create. Same ownership check, resolved via the installment's own `deal_id`. |
| `DELETE` | `/payment-installments/:id` | 🟢 | Hard delete (`HardDeleteModel`): planning data. An approved change request that added it (§7.11) stays approved and still counts as owed. Same ownership check as Update. Update and Delete write `payment_installment` audit entries (`updated`/`deleted`, before/after) since review round 2. |

### 7.6 Tasks

```ts
type TaskStatus = 'pending' | 'done'
type TaskRelatedType = ActivityRelatedType   // 'contact' | 'company' | 'deal' | 'prospect'

interface Task {
  id: number
  related_type: TaskRelatedType
  related_id: number
  title: string
  due_date: string
  status: TaskStatus
  assigned_to: number | null
  campaign_id: number | null   // added: optional link to a Campaign (§7.7); null for ordinary, ungrouped Tasks
  notified_at: string | null           // when the due reminder went out (read-only; cleared by a due_date change)
  overdue_notified_at: string | null   // added 2026-12-02, when the one overdue reminder went out (read-only)
  auto_closed_at: string | null        // added 2026-12-30: when an alert Task closed itself (read-only; see below)
  created_at: string
}
```

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/tasks` | 🟢 | Filters: `related_type`+`related_id`, `status`, `assigned_to`. `status=pending` powers the dashboard's "Upcoming Follow-ups" widget across all related records: support that query without requiring `related_type`/`related_id`. **2026-09-25 (server-side paging for `/crm/tasks`):** also accepts `related_type` alone (every task on that kind of record); `assigned_to=unassigned`; `search` (case-insensitive literal substring, `%`/`_` are not wildcards, on title/description **or** the linked record's display name, Deal title, Contact/Company/Prospect/Lead name); `business_unit` (tasks whose linked Deal/Prospect/Lead has that business unit, Contact/Company-linked tasks never match); `due_from` (inclusive) / `due_before` (exclusive) bounds on `due_date`, each an RFC 3339 timestamp (the Tasks page sends the viewer's local midnight with offset, so "today" is the viewer's today) or a bare `YYYY-MM-DD` (server-local midnight, Asia/Bangkok, UTC midnight before 2026-09-27); an unparseable value is a 422. `sort` allows `created_at` (default `-created_at`), `due_date`, `title`. The Tasks page issues one query per due-date group (Overdue: `status=pending&due_before=<today>`; Today: `due_from=<today>&due_before=<tomorrow>`; Upcoming: `due_from=<tomorrow>`; Done: `status=done`), each paged independently. |
| `POST` | `/tasks` | 🟢 | Create. `title` is required and `priority` must be valid (`422`). `assigned_to` must be an active user in a sales-pipeline role (Admin/Sales Rep/Sales Manager/Marketing), else `422` on field `assigned_to` (`validateAssignee`, same as Deals/Leads/Prospects); a Sales Rep/Marketing caller may only name themselves (`403`). `null` (unassigned) is fine. |
| `PATCH` | `/tasks/:id` | 🟢 | Partial update of `title`/`description`/`due_date`/`priority`/`assigned_to` (since 2026-12-12 an omitted key keeps its value, `assigned_to: null` unassigns; before, every field was written; `related_type`/`related_id` are fixed after create and status changes go through toggle). The caller must be able to write the task (`403`). `assigned_to` gets the same `403` rule as Create, and the `422` check only when it changes, so a task whose owner was since deactivated can still be edited. |
| `PATCH` | `/tasks/:id/toggle` | 🟢 | Flips `pending`⇄`done`: mirrors `stores/tasks.ts`'s `toggleDone`. Optional body `{ outcome }` (**added 2026-12-04**): `interested` / `not_now` / `not_interested` / `no_answer` / `wrong_contact`, stored on `tasks.outcome` when the call marks the task done (unknown value → 422); reopening clears it. No body = done without an outcome, as before. The frontend asks for it only on campaign tasks (the Done menu's "How did it go?"). Reopening a Task that closed itself also clears `auto_closed_at`, and it won't close itself again. Optional `status` in the body (**added 2026-12-30**, `pending` / `done`, else 422) is the status to go to: a Task already there is returned unchanged. The frontend always sends it, because a plain flip on a Task that has just closed itself **reopens** it. |
| `PATCH` | `/tasks/bulk-mark-done` | 🟢 | Body: `{ ids: number[] }`. `FR-CRM-032`'s bulk mark-done on the all-tasks page. Unlike Deal/Lead bulk endpoints (Admin/Sales-Manager only), this is open to every authenticated role: ownership is enforced per row (the same `assigned_to`-or-unassigned rule `PATCH /tasks/:id/toggle` uses), since a Sales Rep bulk-clearing their own backlog is the primary use case. A forbidden row rolls back the whole call: no partial apply. |
| `PATCH` | `/tasks/bulk-reassign` | 🟢 | Body: `{ ids: number[], assigned_to: number \| null }`. Same per-row ownership rule as above, checked against both the new assignee (once, up front) and each task's current assignee (per row): a Sales Rep may bulk-reassign their own tasks to themselves/unassigned, not to a different rep. A non-null `assigned_to` must pass the same active sales-role check as Create (`422` on `assigned_to`). |
| `DELETE` | `/tasks/:id` | 🟢 | Hard delete (Tasks have no Trash). Same ownership rule as toggle (`403`). |
| - | *(reminder notifications)* | 🟢 | `FR-CRM-032`'s "notification on due", **in-app since 2026-12-02** (§7.8). The 15-minute notifier pass (`internal/notifier/task_reminders.go`) claims each pending task once its `due_date` passes (conditional `UPDATE` of `notified_at`, at most once across instances) and, in the same transaction, writes a `task_due` notification for its active assignee; an email follows only when SMTP is configured. A task still pending 24 h after its due date gets one `task_overdue` notification, claimed the same way on the new `overdue_notified_at`. A workflow rule's alert Task (§8.8) gets its `task_due` notification when the rule creates it. `PATCH /tasks/:id` with a different `due_date` (a snooze) clears both stamps, so the reminders fire again for the new date. Tasks already past due when the column was added were stamped at migration, so no backlog fires. |

**Alert Tasks close themselves (2026-12-30).** A Task a notification rule created (§8.8) is marked `done` with `auto_closed_at` set once its reason is gone; `null` means a person completed it. `internal/alerts` checks every open one on the 15-minute rules pass (those of deactivated rules too), and right after the writes that usually settle one, for that record: an activity, a Lead or Potential Customer update, status move or conversion, a Deal update or stage move, a quote or contract save, a quote delete, a contract upload, a payment, an installment change, a customer product update. It sends `task.updated` and `task.completed` and marks the Task's notification read, like a manual completion. The reason is gone when:

| Rule | Closes when |
|---|---|
| `deal` | the Deal is closed, changed stage, or has an activity since the alert |
| `deal_close_date` | the Deal is closed, or the date was changed or cleared |
| `quote` | the quote is no longer Sent, its Deal is closed, or its validity date moved out past the window (one that simply expired stays open) |
| `contract` | the contract is no longer Draft/Sent, or its Deal was lost |
| `contract_expiry` | the end date changed |
| `payment_installment` | it is paid, its Deal was lost, its due date moved out past the window, or its "overdue" Task replaced the "due soon" one |
| `customer_product_renewal` | the product isn't Active any more, or the renewal date changed |
| `prospect` | it was updated, changed status, or has an activity since the alert |
| `lead` | anything was logged on it, or it was converted or left active work |
| `company` | it has a company activity since, or was archived |

A deleted record closes its alert Tasks too. Tasks created before 2026-12-30 aren't linked to their alert and stay as they are.

**Task owners are sales-role users.** Production can't be given a Task: §1.7 limits it to Project `status`/`production_reference`, the frontend shows Production no Task lists, and moving a user to Production already hands their pending Tasks to a `reassign_to` user (§2 `PUT /users/:id`). So task `assigned_to` uses the same `validateAssignee` rule as Deals/Leads/Prospects rather than a looser "any active user" check. `FOCUSABLE_ROLES` in the frontend is the Admin's view-as switcher, not a list of task owners. Existing Tasks already owned by a Production or inactive user are left alone; they can still be edited and toggled.

### 7.7 Campaigns

Named, dated batches of outreach Tasks (win-back/upsell pushes): `FR-CRM-110`/`111`. `internal/models/campaign.go`, `internal/handlers/campaigns.go`.

```ts
type CampaignType =
  | 'win_back'        // Win-Back (ดึงลูกค้าเก่ากลับมา)
  | 'upsell'          // Upsell (ขายเพิ่ม)
  | 'cross_sell'      // Cross-Sell (ขายสินค้าที่เกี่ยวข้อง)
  | 'renewal'         // Renewal (ต่ออายุ)
  | 're_engagement'   // Re-Engagement (กระตุ้นลูกค้าที่เงียบหาย)
  | 'lead_nurturing'  // Lead Nurturing (ติดตามลีด)
  | 'promotion'       // Promotion (โปรโมชัน)
  | 'event_follow_up' // Event/Webinar Follow-up (ติดตามหลังงาน)
  | 'new_channel'     // retired 2026-12-05: still accepted and kept on old campaigns, not offered

interface Campaign {
  id: number
  name: string
  type: CampaignType
  created_by: number | null
  created_at: string
}

interface CampaignProgress {
  total: number      // Tasks under this campaign
  done: number
  pending: number      // total - done (TaskStatus only has two values, so this isn't a separate query)
  converted: number    // distinct targets (Company/Lead/Contact) whose own Company has a Won Deal created on/after the campaign's created_at
  outcomes: Record<'interested' | 'not_now' | 'not_interested' | 'no_answer' | 'wrong_contact', number>  // added 2026-12-04
  open_deals?: number     // added 2026-12-04; Deals the targets opened since created_at, still open. These four are omitted without Deal access
  pipeline_value?: number // their summed pre-VAT value
  won_deals?: number      // …and the Won ones
  won_value?: number
}
```

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/campaigns` | 🟢 | List, newest first. |
| `POST` | `/campaigns` | 🟢 | Body: `{name, type}`. `created_by` set from the authenticated user. |
| `POST` | `/campaigns/:id/tasks` | 🟢 | Body: `{targets: {related_type: 'company' \| 'lead' \| 'contact', related_id: number}[], title, description, due_date, priority, assigned_to}`; updated from an earlier `company_ids`-only shape to let a campaign target Leads/Contacts too, not just Companies. Dedupes `targets` by the `(related_type, related_id)` pair (mirrors `utils.DedupeUints`'s rule, keyed on the composite instead of a bare id), checks `CanWrite` against `assigned_to` once up front (and, since review follow-ups, that a non-null `assigned_to` is an active sales-role user, `422` otherwise, as on `POST /tasks`), then creates one Task per target via a single batch insert inside one transaction, plus one summary audit-log entry (`bulk_created_campaign_tasks`). Not routed through `utils.BulkUpdate`; that helper loads/mutates existing rows, this creates new ones. Also (**added 2026-12-04**) skips Lead/Contact targets whose `marketing_consent` is `false` (opted out of marketing, PDPA); if that leaves none, `422` with `fields.targets: ["opted_out"]`. The CRM flags such targets (`CampaignTarget.opted_out`), names them in the Add to Campaign pop-up and never sends them (`campaignSendableTargets`, `stores/campaigns.ts`). |
| `GET` | `/campaigns/:id/progress` | 🟢 | Returns `CampaignProgress`. `converted` reuses the same `has_won_deal` EXISTS-subquery shape `GET /companies`'s `has_won_deal` filter uses (`applyCompanyFilters`, see the Companies section above), scoped to `deals.created_at >= campaign.created_at`: one EXISTS clause per `related_type` (Company Tasks match `deals.company_id` directly; Lead/Contact Tasks match through their own `company_id`), counted as one `DISTINCT` over `related_type || ':' || related_id` since Postgres has no native multi-column `COUNT(DISTINCT a, b)`. Also returns (**added 2026-12-04**) `outcomes`: done Tasks per `outcome`, every key present (done Tasks without one aren't counted; the frontend's response rate is `interested + not_now + not_interested` over that sum), and `open_deals`/`pipeline_value`/`won_deals`/`won_value`: count and summed pre-VAT `value` of non-trashed Deals created on/after the Campaign's `created_at` whose `company_id` is a target's Company (Company targets directly, Lead/Contact targets via their `company_id`) or whose `lead_id` is a targeted Lead, each Deal counted once. Lost Deals are left out. The four deal fields are omitted (**added 2026-12-05**) unless the caller could read Deals: role in `SalesPipelineRoles` (not Production) and, on `/open`, an API key with `deals:read`. |

Not role-gated (`/campaigns` group), same as `/tasks` above and for the same reason: ownership is enforced per-assignee inside `BulkCreateTasks` rather than restricting who may launch a campaign, since this is meant to be self-serve for both Sales and Marketing.

### 7.7a Ad campaigns and ad spend: added 2026-12-05

`internal/models/ad_campaign.go`, `internal/handlers/ad_campaigns.go`. `AdCampaign {id, name, platform: facebook|google|tiktok|line|linkedin|other, utm_campaign, start_date, end_date ('YYYY-MM-DD' | null), budget | null, status: active|ended, notes, total_spend, created_at}`; `AdSpend {id, ad_campaign_id, month: 'YYYY-MM', amount, impressions, reach, clicks}` (the last three, **added 2026-12-30**, are what the platform reports for the month; `null` = not recorded). Read: Admin/Sales Rep/Sales Manager/Marketing; write: Admin/Sales Manager/Marketing. Not on `/open`.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/ad-campaigns?platform=&status=&search=` | All live campaigns, active first, then newest `start_date`/created; each with `total_spend`. |
| `POST` / `PUT` | `/ad-campaigns`, `/ad-campaigns/:id` | Full body. `422`: name required/≤255, platform, dates, `end_date` before `start_date`, budget < 0, status. `409` (`fields.utm_campaign: ["duplicate"]`, `duplicate_of`) when another live campaign has the same `utm_campaign` (case-insensitive). `PUT` without `status` keeps it. |
| `GET` / `DELETE` | `/ad-campaigns/:id` | `GET` adds `spend` (newest month first). `DELETE` is soft; records keep their `ad_campaign_id`. |
| `PUT` | `/ad-campaigns/:id/spend` | `{month, amount ≥ 0, impressions?, reach?, clicks?}`: sets that month (satang-rounded); an omitted delivery number keeps the stored one, `null` clears it. Returns the campaign with `spend`. |
| `DELETE` | `/ad-campaigns/:id/spend/:month` | `204` (also when the month had no row). |
| `POST` | `/ad-campaigns/spend/import` | `{rows: [{campaign, date, amount, impressions?, reach?, clicks?}]}`, 1 to 5000 rows (delivery numbers are summed per month like `amount`; a month with none keeps the stored ones; one that isn't a number skips the row as `invalid_number`). Match by `utm_campaign`, then name (a name shared by two campaigns matches neither); date `YYYY-MM`/`YYYY-MM-DD`/ISO datetime → month; amount a number (or numeric string) ≥ 0. Sums per (campaign, month) replace that month, in one transaction. `{months_updated, rows_used, skipped: [{row (1-based), reason: unknown_campaign|invalid_date|invalid_amount}]}`. |

### 7.8 In-app notifications (`FR-CRM-032`, `FR-CRM-034`): added 2026-12-02

The company runs without SMTP, so anything alert-like reaches people in the app. A `Notification` (`internal/models/notification.go`, table `notifications`) is one alert for **one recipient**, with its own read state: the top-bar bell. It complements, not replaces, the workflow-rule `NotificationLog` (§8.8, the dashboard's Recent Alerts), which records that a rule fired for an entity and has no recipient.

```ts
type NotificationKind = 'task_due' | 'task_overdue' | 'mention'
  | 'team_card_assigned' | 'team_card_mention'  // §7.9
  | 'content_card_assigned'                     // §7.10; related_type 'content_card'
  | 'content_request_posted'                    // §7.10; related_type 'content_card'
  | 'content_request_dropped' | 'content_idea_received' | 'content_card_ready'      // §7.10 "Alerts",
  | 'content_card_overdue' | 'content_post_due' | 'content_results_due'             // the same
  | 'lead_assigned'                             // related_type 'lead'
  | 'lead_uncontacted'                          // §8.8 rule "lead"; related_type 'lead'
  | 'weekly_digest'                             // §8.7, Mondays; no record, figures in `data`

interface Notification {
  id: number
  user_id: number              // the recipient (always the caller)
  kind: NotificationKind
  task_id: number | null       // task_due / task_overdue
  activity_id: number | null   // mention
  content_card_id: number | null // every content_* kind
  lead_id: number | null       // lead_assigned / lead_uncontacted
  actor_id: number | null      // the mentioning user; null for task reminders
  title: string                // Task title / Activity subject when it fired
  body: string                 // mention: the first 140 characters of the notes; content_* kinds: see §7.10 "Alerts";
                               // lead_uncontacted: the Lead owner's name, '' if unowned; '' otherwise
  data?: {                     // weekly_digest only, added 2026-12-31
    week_from: string; week_to: string     // YYYY-MM-DD, Monday to Sunday
    new_leads: number; new_deals: number
    won: number; won_value: number; lost: number
    stale_deals: number; stale_value: number   // open Deals past their stage's limit
    open_pipeline_value: number
    test: boolean                          // from POST /admin/weekly-digest/test
  }
  read_at: string | null
  created_at: string
  // Resolved when listing, from the Task/Activity as it is now (so a merge
  // that re-points it is followed):
  related_type: ActivityRelatedType | ''   // the CRM record to open
  related_id: number                       // 0 if the source has no record
  related_name: string                     // Deal title / Contact, Company, Prospect, Lead name
  actor_name: string                       // "First Last"; '' for task reminders
  task_status?: TaskStatus                 // task_* only
  due_date?: string                        // task_* only; the task's current due date
}
```

Who gets what: `task_due`; a pending Task's active assignee when its `due_date` passes, or when a workflow rule creates an alert Task for them (§7.6 reminder row); `task_overdue`; the same assignee once more if the Task is still pending 24 h after its due date; `mention`; each teammate a new Activity's notes @mention (§7.2); `content_request_posted`: whoever sent an idea to Marketing, once, when its first post goes live; `lead_assigned`: the new owner of a Lead when someone else converts a Potential Customer into it, creates it for them or changes its owner (not on a bulk reassign); `lead_uncontacted`: every active Sales Manager, once per Lead, from a `lead` rule with `owner_and_managers` (§8.8); `weekly_digest`: every active Admin and Sales Manager, once per week, while `weekly_digest_enabled` is on (§8.7). A notification whose Task, Activity, card or Lead has been deleted is no longer listed or counted. The other `content_*` kinds: §7.10 "Alerts".

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/notifications` | 🟢 | The caller's notifications, newest first, paginated (§1.4 envelope). `unread=true` narrows to unread. Any authenticated role. |
| `GET` | `/notifications/unread-count` | 🟢 | `{ data: { count } }`: the bell's badge, cheap enough to poll (the frontend polls every 60 s while the tab is visible). |
| `PATCH` | `/notifications/:id/read` | 🟢 | Marks one read and returns it (row shape above). Idempotent: an already-read one keeps its first `read_at`. Another user's id (or an unknown one) is a `404`. |
| `PATCH` | `/notifications/read-all` | 🟢 | Marks all the caller's unread notifications read: `{ data: { updated } }`. |

Not on the Open API (`/open`): notifications belong to a person, not an integration.


**Marketing consent from the CRM (added 2026-12-04).** Staff routes `PUT /leads/:id/consent`, `PUT /prospects/:id/consent` and `PUT /contacts/:id/consent` use the same handler as the Open API's `/open/.../consent` (body `{ marketing_consent: boolean, source? }`; sets `consent_updated_at`, `consent_source`, and `unsubscribed_at` on an opt-out). Gated like each resource's other writes, with no ownership rule, so whoever hears "stop messaging me" can record it. Every change, staff or Open API, now writes a `consent_updated` audit-log entry (before/after `marketing_consent`) for a PDPA trail.
### 7.9 Team Board: added 2026-12-16, extended (v2) 2026-12-16

A standalone Kanban of team work cards (with several equal assignees, table `team_board_card_assignees`; deactivating or deleting a user does not move or remove them from cards, like the old `assigned_to`), **not** linked to any Prospect/Lead/Deal/Company/Contact (Tasks always carry `related_type`/`related_id`; these don't). Every internal team uses it, Operation included: all five roles read and write every card (no ownership rule), except delete.

```ts
type TeamBoardPriority = 'low' | 'medium' | 'high'
type TeamBoardRecurrence = 'none' | 'daily' | 'weekly' | 'monthly'

interface TeamBoardLane {
  id: number
  key: string                  // immutable, unique (varchar 32): a slug of the name at creation, else lane_<id>
  name: string                 // 1..40
  description: string          // 0..120
  color: string                // '#RRGGBB', default '#5B5FE9'
  sort_order: number
  is_done: boolean             // entering it sets completed_at (and triggers recurrence)
  is_active: boolean
  card_count?: number          // live cards in the lane (lane lists)
  created_at: string
  updated_at: string
}

interface TeamBoardCard {
  id: number
  title: string                // required, trimmed, max 200
  description: string          // '' when none
  status: string               // a lane key; default: the first active non-done lane
  priority: TeamBoardPriority  // default 'medium'
  assignee_ids: number[]       // all equal, no owner; order = order added; never null, [] when none. Max 10, unique, each an active user in models.TaskAssigneeRoles; 422 fields.assignee_ids invalid/too_many/duplicate
  assigned_to: number | null   // legacy mirror: the first of assignee_ids, or null. Still accepted on POST/PATCH (id = [id], null = []) when assignee_ids is absent; assignee_ids wins when both are sent; its errors stay on fields.assigned_to
  due_date: string | null      // 'YYYY-MM-DD' (date-only), 422 fields.due_date ["invalid"]
  position: number             // order within its status lane only, same scheme as Deal.position (§7.1)
  completed_at: string | null  // set when the card enters a done lane, cleared when it leaves
  labels: string[]             // [] when none; max 5, each 1..30 chars, unique ignoring case
  checklist: { id: string; text: string; done: boolean }[]   // [] when none; max 30 items, text 1..200
  recurrence: TeamBoardRecurrence  // default 'none'; not 'none' needs due_date
  comment_count: number
  attachment_count: number
  created_by: number
  updated_by?: number          // omitted until someone edits the card
  created_at: string
  updated_at: string
}

interface TeamBoardComment {
  id: number; card_id: number; body: string; author_id: number
  mentioned_user_ids: number[]; created_at: string; updated_at: string
}

interface TeamBoardHistoryItem {
  id: number
  action: 'created' | 'updated' | 'moved' | 'reassigned' | 'deleted' | 'restored'
  user_id: number | null; user_name: string
  details: { from: string; to: string }                 // moved (lane keys)
         | { added: number[]; removed: number[] }       // reassigned (user ids); entries written before multiple assignees keep { from, to } (number | null)
         | { fields: string[] }                         // updated (names only, never values)
         | null
  created_at: string
}
```

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/team-board/cards` | 🟢 | Paginated envelope (`data`, `total`, `page`, `per_page`, `total_page`, `next`, `prev`). Filters: `status` (a lane key), `priority`, `assigned_to` (user id: any card with that user among its assignees; or `unassigned`: no assignees; else 422), `q` (case-insensitive literal substring of title/description), `due=overdue` (`due_date` before today in server-local time, card not in a done lane), `due=soon` (today through today+3 days inclusive, not in a done lane), `mine=true` (the caller is among the assignees), `label` (exact, case-insensitive), `done_within_days=N` (integer >= 1, else 422 `fields.done_within_days`: hides done-lane cards whose `completed_at` is more than N days old; other cards, and done-lane cards without a `completed_at`, stay; `total` follows). `sort`: `position` (default, ties by id), `created_at`, `updated_at`, `due_date`, `title`; `-` prefix descends. `per_page` up to **500** (default 20; larger falls back to 20). No `assignee_name`: resolve names from the team members store, as for Tasks. |
| `GET` | `/team-board/cards/:id` | 🟢 | One card. |
| `POST` | `/team-board/cards` | 🟢 | Body `{ title, description?, status?, priority?, assignee_ids?, assigned_to?, due_date?, labels?, checklist?, recurrence? }`. Always appended to the end of its lane (a client `position` is ignored). `201 { data: card }`. 422 `error.fields`: `title` `required`/`too_long`, `status`/`priority`/`assigned_to`/`due_date` `invalid` (`status` must be an active lane), `assignee_ids` `invalid`/`too_many`/`duplicate`, `labels` `invalid`/`too_many`/`duplicate`/`too_long`, `checklist` `invalid`/`too_many`/`too_long`, `recurrence` `invalid`/`due_date_required`. Checklist items sent without an `id` get one; sent ids are kept. Audit `team_board_card`/`created`. Every assignee other than the creator is notified. |
| `PATCH` | `/team-board/cards/:id` | 🟢 | True partial update: only the keys sent change; `null` clears `due_date`; `assignee_ids` omitted keeps the assignees and `[]` clears them (legacy `assigned_to: null` too); `title` null or blank is 422; `labels`/`checklist` replace the whole list (`[]` clears); clearing `due_date` on a recurring card is 422 `recurrence` `due_date_required`. A `status` change behaves like a dropdown move (end of the new lane, `completed_at` set/cleared); `position` is ignored here. Only users newly added are validated (a since-deactivated assignee who stays is fine); kept assignees keep their order, new ones are appended. Audit `updated` (only when title/description/priority/due_date/labels/checklist/recurrence changed; `after.changed` lists the names), plus `moved` on a lane change and one `reassigned` entry per assignee change (`after.added`/`after.removed` user ids). Each newly added user other than the caller is notified; staying assignees are not. |
| `PATCH` | `/team-board/cards/:id/move` | 🟢 | Body `{ status, position? }`, exactly like `PATCH /deals/:id/stage`'s lane/position handling: `status` required and an active lane (422 otherwise), `position` bounded by 1e9 (422 `out_of_range`); no position + lane change = append, no position + same lane = unchanged. A drop within 1e-6 of a neighbour renumbers the lane 1..n in the same transaction and sets `X-Lane-Rebalanced: true`. `completed_at` follows the lane. Audit `moved` when the lane changed. |
| `DELETE` | `/team-board/cards/:id` | 🟢 | Soft delete (204). Only the card's creator, an Admin or a Sales Manager; anyone else is `403`. Audit `deleted`. |
| `GET` | `/team-board/cards/trash` | 🟢 | Admin/Sales Manager. Soft-deleted cards, newest deleted first, `search` matches the title (entity key `team_card`). |
| `POST` | `/team-board/cards/:id/restore` | 🟢 | Admin/Sales Manager. Restores the card in its lane and position; when the lane no longer exists or is inactive it goes to the end of the default lane with `completed_at` cleared. Audit `restored`. |
| `GET` | `/team-board/lanes` | 🟢 | `{ data: TeamBoardLane[] }`, active lanes by `sort_order`, every role. Admin only: `?include_inactive=true`. |
| `GET` | `/team-board/labels` | 🟢 | `{ data: string[] }`: distinct labels in use on non-deleted cards, sorted. |
| `GET`/`POST` | `/team-board/cards/:id/comments` | 🟢 | List oldest first (paginated envelope, `per_page` up to 200). `POST { body (required, trimmed, sanitized HTML or plain text, max 4000 characters of its plain-text view, 20000 raw bytes; an editor body with no text is `required`), mentioned_user_ids? (omitted: from `data-mention` spans) }` is `201`; `@First Last` mentions are resolved as for Activity notes (§7.2: an id counts only while its user is active, is not the author and is still `@named` in the text) and each is notified. 404 for a missing/deleted card. |
| `PUT`/`DELETE` | `/team-board/comments/:id` | 🟢 | Edit: the author only (`403` otherwise); only users the comment did not already mention are notified. Delete (soft): the author, Admin or Sales Manager. |
| `GET` | `/team-board/cards/:id/history` | 🟢 | Paginated envelope, newest first, from the card's `team_board_card` audit entries (`TeamBoardHistoryItem`). Any role; a deleted card is readable by Admin/Sales Manager only (404 for others). |
| `GET`/`POST`/`PUT`/`PATCH`/`DELETE` | `/admin/team-board-lanes[/:id]` | 🟢 | Lane CRUD like `/admin/lead-stages`: `GET` every role (all lanes + `card_count`), writes Admin only. `POST { name, description?, color?, is_done?, is_active?, sort_order? }` (default sort: after the last lane), `PUT`/`PATCH /:id` (same fields, omitted optional keys are kept; `key` never changes), `DELETE` removes an empty lane. 422 `fields.name` `required`/`too_long`, `description` `too_long`, `color` `invalid`. 409 codes: `LANE_NOT_EMPTY` (deleting or deactivating a lane that still holds cards), `LAST_DONE_LANE` / `LAST_OPEN_LANE` (the change would leave no active done lane / no active non-done lane). Changing `is_done` on a lane with cards does not touch their `completed_at`. |

**Attachments.** `team_card` is a `related_type` of `/attachments` (any role reads, any role that can edit cards uploads, Operation included; deleting follows the usual uploader rule). Tasks and Activities do not accept it as a record type.

**Recurrence.** When a card with `recurrence != none` enters a done lane (by `PATCH` status or `/move`) the same transaction creates the next card: same title/description/priority/labels/assignees (the whole list)/recurrence, checklist copied with every `done` reset, default lane (end of it), the original's `created_by`, `due_date` advanced one period (monthly clamps to the month end) and then further while before today; audited `created` with a "Recurred from card #N" note. The original's `recurrence` becomes `none`, so reopening and finishing it never spawns twice. A card created directly in a done lane does not recur. The response is still the moved card.

**Notifications (§7.8).** `team_card_assigned` (you were added as an assignee by someone else on create or edit, or on a recurring card created for you; not re-sent for staying on a card) and `team_card_mention` (@mentioned in a comment). `GET /notifications` rows carry `related_type: "team_card"`, `related_id` (card id), `related_name` (card title) and `team_card_id`; a deleted card hides them. The actor is never notified of their own action.

### 7.10 Marketing mode: added 2026-12-30

`internal/models/content.go`, `marketing_research.go`, `social.go`; `internal/handlers/content_cards.go`, `content_schedule.go`, `marketing_*.go`, `social_results.go`; formulas in `internal/marketing`. The API behind the frontend's Marketing mode: a content board, a post schedule, social results, and research (competitors, trends, hooks). **The CRM never calls a social platform and never publishes:** results are typed in or imported, and a person posts by hand and marks each post. Not on `/open`.

Roles: `models.MarketingRoles` (Admin, Sales Manager, Marketing) for everything. `models.MarketingContentRoles` adds **Operation** on the content board: it reads every card, and may `PATCH` only cards assigned to it, only `note`, `file_url`, `file_public`, `length`, and only the move production → ready. Sales Rep: `403`.

```ts
type SocialChannel = 'instagram' | 'tiktok' | 'youtube' | 'facebook'
interface ContentCard {
  id: number; title: string                // ≤ 200
  format: 'reel' | 'video' | 'carousel' | 'photo'
  source: 'manual' | 'own_results' | 'competitor' | 'trend' | 'market_gap' | 'customer_question' | 'hook'
  stage: 'idea' | 'script' | 'production' | 'ready' | 'scheduled' | 'posted' | 'dropped'
  idea_status: 'new' | 'considering'       // only meaningful in stage idea
  hot_reason: string; note: string         // plain text
  hook_options: string[]                   // ≤ 3 opening lines
  selected_hook: number                    // index into hook_options
  script: string
  file_url: string; file_public: boolean   // the tick is cleared with the link
  length: string
  captions: Partial<Record<SocialChannel, string>>
  due_date: string | null; stage_entered_at: string; approved_at: string | null
  assignee_ids: number[]                   // ≤ 10, never null, order added
  posts: ContentPost[]                     // one per channel, never null
  requested_by: number | null              // who sent the idea in from Sales
  related_type: '' | 'deal' | 'lead' | 'prospect' | 'company' | 'contact'
  related_id: number | null; related_name: string  // the record it came up on; read-only
  repeat: 'none' | 'weekly' | 'biweekly' | 'monthly'
  drop_reason: string                      // ≤ 300, '' unless dropped with one
}
interface ContentPost {
  id: number; card_id: number; channel: SocialChannel
  post_date: string; post_time: string     // 'YYYY-MM-DD', 'HH:MM', server-local
  status: 'scheduled' | 'posted' | 'failed' | 'cancelled'
  failure_reason: string; post_url: string; posted_at: string | null
  results: { social_post_id, views, reach, likes, comments, saves, shares, updated_at } | null
  results_due: boolean                     // out 7 to 60 days with no results yet
}
```

**Stages.** `PATCH` with `stage` moves a card: idea → script; script → production (needs `script`); production → ready (needs `file_url` and `file_public`); one step back; any stage before scheduled → dropped (`drop_reason` may come with it; without that move it is `422 invalid`); dropped → idea, which clears the reason. A missing need is `422` on that field; any other move is `409` (someone moved it meanwhile). Scheduled and posted are never set by hand, they follow the posts: scheduled while one is still to go out (or all failed), posted once the rest is settled and at least one is out, ready when all are cancelled.

**Due dates.** Every stage change sets `due_date` to today plus the stage's days (`stage_days`, production by format), or the first scheduled post date; `null` once posted or dropped. A `due_date` in the same request wins.

**Hand-off.** A card entering production with nobody but its creator on it goes to `video_maker_id` (reel, video) or `graphics_maker_id` (carousel, photo), if set and still active, unless the request sends `assignee_ids`. New assignees (never the actor) get `content_card_assigned`.

**Repeat.** When a card with a `repeat` becomes posted, the next one is added at script with the same title, format, note, hooks and script (no file, captions or posts), assigned to its marketers (`contentalert.Owners`). Its script is due one period after this one went out, less the days production and scheduling take, and never sooner than a script normally gets (`marketing.RepeatDue`). The repeat moves to the new card, so undoing a post and marking it again never adds two.

| Method | Path | Notes |
|---|---|---|
| `GET` | `/marketing/contents` | Paginated (`per_page` ≤ 500), due first. `stage` (comma-separated), `assigned_to`, `q`, `posted_within_days`, `post_from`/`post_to` (cards with a non-cancelled post in the range), `results_due=true` (cards with a post whose results are due), `open_posts=true` (cards with a post still to go out or failed, however old). |
| `POST` | `/marketing/contents` | `title` required; `stage` idea (default) or script. `assignee_ids` defaults to the caller. `trend_id` marks that trend as used and links it. |
| `GET` / `PATCH` / `DELETE` | `/marketing/contents/:id` | `PATCH`: only the keys sent. `DELETE`: soft, the creator or a manager. |
| `GET` | `/marketing/contents/:id/history` | Newest first: `created`, `updated {fields}`, `moved {from, to}`, `reassigned {added, removed}`, `scheduled {posts}`, `schedule_cancelled`, `post_posted`/`post_failed`/`post_rescheduled {channel, ...}`, `results_saved {channel, views}`. |
| `PUT` | `/marketing/contents/:id/schedule` | `{posts: [{channel, post_date, post_time}], captions?}`: the whole plan. From ready, scheduled or posted (`409` otherwise). A channel left out is cancelled unless posted. `422`: `posts` required/duplicate, `posts.<channel>` invalid/in_past/already_posted. |
| `DELETE` | `/marketing/contents/:id/schedule` | Cancels what is still to go out. |
| `PATCH` | `/marketing/posts/:id` | `{status?: posted\|failed\|scheduled, post_url?, failure_reason?, post_date?, post_time?}`; returns the card. Retrying a failed post needs a time that hasn't passed; `posted` → `scheduled` undoes a wrong click. |
| `PUT` | `/marketing/posts/:id/results` | A posted post's numbers: `{views, reach, likes, comments, saves, shares, post_url?}` (one left out is kept; `views` is required the first time); returns the card. `409` when it isn't posted, or its address is already recorded for another card. |
| `GET` / `PUT` | `/marketing/settings` | `{video_maker_id, graphics_maker_id, stage_days: {idea, script, reel, video, carousel, photo, ready} (1 to 60), channels: [{channel, enabled, days_ahead (0 to 60), time, caption_ending (≤ 1000)}], website_url}`. The defaults until someone saves. `caption_ending` closes every caption the frontend starts for that channel, `{link}` in it standing for the post's tracked link; omitted = kept, `422` on `caption_ending.<channel>`. `website_url`: the page tracked links open; omitted = kept. |

**Results.** `SocialPost {id, channel, title (first line), format | '', posted_on, url, views, reach, likes, comments, saves, shares}` and `SocialDailyStat {id, channel, day, views, reach, engagements, shares, new_followers, followers | null}` (one per channel and day). A `SocialPost` with a `content_post_id` holds that board post's results: there is one row per post, whether the numbers were typed on the card or imported. An import, or a result typed in on its own, finds the card by the post's address (`www`, a trailing slash and sharing tags don't matter).

| Method | Path | Notes |
|---|---|---|
| `GET` / `POST` / `PATCH` / `DELETE` | `/marketing/social-posts[/:id]` | The same post twice (same URL, or same day and title without one) is `409`. |
| `POST` | `/marketing/social-posts/import` | `{channel, rows: [{title, date, format, url, views, ...}]}`, ≤ 5000. Known posts are updated, an empty cell keeps the stored number. `{created, updated, skipped: [{row, reason: missing_title\|invalid_date\|invalid_number}]}`. |
| `GET` / `PUT` / `DELETE` | `/marketing/social-stats[/:id]` | `PUT` sets one channel's day; numbers not sent are kept; a future day is `422 in_future`. |
| `POST` | `/marketing/social-stats/import` | The same import for daily rows. |
| `GET` | `/marketing/insights?channel=` | Everything the Marketing overview and Analytics show. |

Insights rules: the period is the 7 full days before today, against the 7 before. **Normal** is the median views of a channel's own posts of the last 30 days; `times_normal` = views / normal. A winner is at least 2 times normal. `work.results_due` and `work.posts_due` (scheduled, and their time has come) count posts, not cards. Best weekday = highest average daily reach over 4 weeks. A total with no recorded day is `null`, never 0. **Action**, first match wins: `add_numbers` (no results at all), `channel_silent` (a channel in use with no post for more than 30 days; the longest one), `repeat_winner` (the best recent post is a winner), `post_regularly`.

**Research.**

| Method | Path | Notes |
|---|---|---|
| `GET` / `POST` / `PATCH` / `DELETE` | `/marketing/competitors[/:id]` | Every follower count is kept per day; `followers_change` compares with the newest count at least 7 days older than `checked_on` (`null` without one). |
| `GET` / `POST` / `PATCH` / `DELETE` | `/marketing/trends[/:id]` | `decision`: undecided, use, skip. |
| `GET` / `POST` / `DELETE` | `/marketing/hooks[/:id]` | `GET`: `own` (first lines of the team's posts of the last 365 days by views, against their channel's median in that window) and `saved` lines. Saving the same line twice is `409`. |

**With Sales** (`internal/handlers/marketing_sales.go`). The first three are open to `SalesPipelineRoles` (Admin, Sales Manager, Sales Rep, Marketing); they never return a script or a marketing note. The rest are `MarketingRoles`.

| Method | Path | Notes |
|---|---|---|
| `POST` / `GET` | `/marketing/idea-requests` | `POST {title (≤ 200), note?, related_type? + related_id?}` puts an idea on the board (`source: customer_question`, `requested_by` the caller, nobody assigned). `GET`: the caller's own, paginated. Both as `{id, title, stage, created_at, drop_reason, links: [{channel, url}]}`. |
| `GET` | `/marketing/shared-content?q=&card_id=` | Everything live with an address, newest first, paginated: posted cards, and recorded social posts made outside the board. `{key, card_id \| null, title, text (a caption), format, posted_on, links}`. |
| `GET` | `/marketing/post-options?q=&include=` | `{id, title}` of up to 50 cards that are scheduled or posted, for `content_card_id`. `include` always returns that card, even a deleted one. |
| `GET` | `/marketing/handover?days=90` | Leads converted from a Potential Customer in the last `days`: `{days, handed_over, open, won, turned_down, won_value, unassigned, reasons: [{source: lead \| deal, reason, count}], recent (20)}`. Won or turned down by its Deal's status; without a Deal, a disqualified Lead is turned down. `reason: ""` = none given. |
| `GET` | `/marketing/content-leads?days=90` | `{card_id, title, format, leads, deals, won_deals, won_value}` per post, most won value first. Leads are counted as in `/reports/ad-performance` (Potential Customers plus Leads that didn't come from one). |

**Alerts** (`internal/contentalert`, `internal/notifier/content_reminders.go`). In-app only, never to whoever caused it. *Team*: every active Marketing user, or the Admins and Sales Managers when there is none. *Owners*: the card's active assignees who can act on it, else the marketer who added it, else the team.

| Kind | When | To |
|---|---|---|
| `content_idea_received` | An idea is sent in from Sales; `body` is the start of its note | Team |
| `content_request_posted` | The first post of that idea goes live, once | Its sender |
| `content_request_dropped` | That idea is dropped; `body` is the reason | Its sender |
| `content_card_assigned` | Someone puts you on a card, or hands it over | The people added |
| `content_card_ready` | An Operation user moves their card to ready | Owners who are marketers |
| `content_post_due` | A scheduled post's time has come (checked every minute, up to 48 hours back); one per card, `body` lists `Channel HH:MM`. Once per slot, again after a new time | Owners who are marketers |
| `content_card_overdue` | From 09:00 the day after the due date, up to 7 days back, stages idea to ready; an idea kept for later isn't chased. Once per due date | Owners, Operation included |
| `content_results_due` | From Monday 09:00, once a week: posts out for a week with no results. One per person, about the oldest card, `body` lists up to 3 titles | Owners who are marketers |

Each reminder is claimed in the same transaction that writes it, so two instances never send one twice.

**Tracked links.** The frontend builds them: the page's address plus `utm_source=<channel>&utm_medium=social&utm_campaign=post-<card id>` (`marketing.links` in the rules contract). A website form that sends the tags on with the Potential Customer or Lead gets the record linked to the post; for a chat or a phone call someone picks the post.

### 7.11 Brief, estimate, change requests and case studies (`FR-CRM-152` to `155`): added 2027-01-02

Lists and limits are the `scoping` section of the rules contract. All of it is for the sales pipeline roles; a Sales Rep writes only on a Lead or Deal they own or that nobody owns.

| Method | Path | Who | Notes |
|---|---|---|---|
| `GET`, `PUT` | `/leads/:id/brief`, `/deals/:id/brief` | Sales pipeline roles | `null` when there is none. `PUT` changes only the keys sent. **One row is shared by a Lead and the Deal it becomes**, so neither side has a copy to keep in step. |
| `GET` | `/estimate-roles` | Sales pipeline roles | The rate card. `day_cost` is `null` for anyone but Admin and Sales Manager. |
| `POST`, `PATCH` | `/estimate-roles`, `/estimate-roles/:id` | Admin | `409` on a name in use. No delete: `is_active: false` keeps saved estimates readable. |
| `GET`, `PUT` | `/deals/:id/estimate` | Sales pipeline roles | `{ modules: [{ name, notes, efforts: [{ role_id, days }] }], buffer_percent, refresh_rates }`; `PUT` replaces the whole estimate. It keeps the rates it was first priced with (`rates`, `day_cost` hidden as above) unless `refresh_rates` is true. `422` `fields.modules`: `unknown_role`, `invalid_days`, `name_required`, `too_long`, `too_many`. |
| `GET`, `POST` | `/deals/:dealId/change-requests` | Sales pipeline roles | `POST` needs a Won Deal (`422` `deal_id: not_won`). `amount` is before VAT, `total_amount` is what the customer pays. `number` counts up per Deal. |
| `PATCH`, `DELETE` | `/change-requests/:id` | Sales pipeline roles | While draft, sent or rejected; `409` once approved or cancelled. |
| `POST` | `/change-requests/:id/approve` | Sales pipeline roles | `{ approved_by_name, approved_on, due_date }`, `due_date` required when it has a price. Adds the installment "CR-n: title" in the same transaction. |
| `POST` | `/change-requests/:id/cancel` | Admin, Sales Manager | `{ reason }`. Removes its installment; `409` when that is paid. |
| `GET` | `/case-studies` | Sales pipeline roles | Every case study, for the Marketing page and "See all". |
| `POST`, `PATCH`, `DELETE` | `/case-studies`, `/case-studies/:id` | Marketing roles | |
| `GET` | `/deals/:id/case-studies` | Sales pipeline roles | Up to 5 active ones sharing the company's industry (`matches_industry`) or a type of work in the brief (`matched_work_types`), best match first. |

**What the customer owes** (Outstanding Balance, schedule limits, overpayment checks) is the quote or Deal value as before, plus the `total_amount` of approved change requests. The Deal's `value` and won revenue don't change.

---

## 8. Planned entities

This section was originally written with nothing built on either side. That's no longer true for any of it: every subsection (§8.1 Contracts, §8.2 Products/Customer-Products, §8.3 Projects, §8.4 Reports, §8.5 Audit log, §8.6 Admin Settings, §8.7 Sales Targets, §8.8 Admin Configuration) now has real backend handlers **and** frontend pages/stores/interfaces consuming them; treat all of it as 🟢 **Required now**, kept under "Planned entities" as a section heading rather than moved up only to avoid re-plumbing every cross-reference into it.

### 8.1 Contracts (`FR-CRM-043`–`045`)

```ts
type ContractStatus = 'draft' | 'sent' | 'signed' | 'expired'

interface Contract {
  id: number
  deal_id: number
  quote_id: number | null   // the Quote a Contract's PDF pulls line items/total from: optional,
                              // a Contract can be drafted before a Quote is finalized
  status: ContractStatus
  // Read-only, derived (added 2026-10-01): 'expired' once a 'signed' contract's
  // end_date has passed (server-local day), else `status`. Never stored or
  // accepted on write: `status` stays 'signed', so the FR-CRM-045 Won gate
  // still counts it. Display this; send back `status`, never this.
  // The Won gate (AppSettings.require_signed_contract_before_won) counts a
  // contract only if status is 'signed' AND signed_file_url AND signed_date
  // are set, i.e. it went through POST /contracts/:id/upload. A legacy
  // hand-marked 'signed' row with no file doesn't satisfy it.
  effective_status: ContractStatus
  signed_file_url: string | null
  signed_date: string | null
  created_at: string
}
```

> **Signed is locked.** `signed` is set by the upload below; Create/PUT with `signed` is `422` (`fields.status: ['requires_signed_document']`) unless the contract already has a signed file and `signed_date`. A contract whose stored status is `signed` takes no further `status`/`quote_id`/`end_date` change or second upload (`409`); resending the stored values is not a change. Add other files as Attachments. `PUT` and upload re-check under a row lock that the stored status hasn't changed since it was read (`409` "changed … meanwhile"). Status changes are audited (`contract`/`status_changed`). A signed contract counts as money on its Deal for the Won-deal protection (§7.1 `DELETE`).

| Method | Path | Description |
|---|---|---|
| `GET` | `/deals/:dealId/contracts` | List. Every Contract in this and the other contract responses carries the derived `effective_status` (see the shape above). |
| `POST` | `/deals/:dealId/contracts` | Create. |
| `PUT` | `/contracts/:id` | Update `status`/`quote_id`/`end_date` (omitted keeps it, null/`""` clears it). `quote_id` must be a Quote of the same Deal (`404` if it doesn't exist, `422` if it's another Deal's). |
| `POST` | `/contracts/:id/upload` | Upload the signed document (§6.1) → sets `signed_file_url`/`signed_date`. |
| `GET` | `/contracts/:id/export-pdf` | Returns a generated PDF pulling line items/total from the linked Quote (if any), Deal/Company header, and Company `legal_name`/`address`/`tax_id` (§4) as the registered party details. Since 2026-09-27 the address line appends `postal_code`, and the tax ID line names the branch the way Thai tax documents do ("สำนักงานใหญ่" for `00000`, else "สาขาที่ 00001"), via `utils.CompanyPartyLines`, shared with the Quote PDF. Labels are English; values print in Thai too, since the PDF embeds the Sarabun font. Long party lines (e.g. a full Thai address) wrap rather than being clipped (2026-09-27). |

### 8.2 Product Catalog & Customer-Product tracking (`FR-CRM-060`–`066`)

```ts
interface Product {
  id: number
  name: string
  category: string
  description: string
  is_active: boolean
}

type CustomerProductStatus = 'Interested' | 'Trial' | 'Active' | 'Churned'

interface CustomerProduct {
  id: number
  company_id: number
  product_id: number
  status: CustomerProductStatus
  start_date: string
  end_date: string | null
  source_deal_id: number | null
}
```

| Method | Path | Description |
|---|---|---|
| `GET` | `/products` | List/search the catalog: open to every authenticated role (Deal/Quote line-item forms need it regardless of role), same list-open/write-admin split as the §8.8 option-list resources. |
| `POST` | `/products` | Product Catalog CRUD (Admin only: route gate fixed 2026-09-10, previously open to any authenticated role). |
| `PATCH` | `/products/:id` | Update `name`/`category`/`description` (Admin only, same 2026-09-10 fix as `POST` above; this row was previously undocumented here as well as unguarded). |
| `PATCH` | `/products/:id/deactivate` | Sets `is_active: false` rather than deleting (Admin only, same 2026-09-10 fix). |
| `GET` | `/companies/:companyId/products` | List a Company's Customer-Product records: powers the Company profile's "Products in use" section (`FR-CRM-066`). |
| `POST` | `/companies/:companyId/products` | Manually add/change status independent of a Deal (`FR-CRM-065`). **2026-09-27:** `end_date` is now applied on create (it was silently ignored before), same parsing as `PATCH` below. |
| `PATCH` | `/customer-products/:id` | Update a Customer-Product's own `status`/`end_date` after creation (e.g. Interested → Trial → Active → Churned): `company_id`/`product_id` are immutable. Writes a `customer_product`/`status_changed` audit entry (§8.5) when `status` actually changes. `end_date` is a timestamp: an RFC 3339 value is stored as that instant (the frontend's `toISOString()`), a bare `YYYY-MM-DD` is Asia/Bangkok midnight, `null`/`""` clears; **since 2026-09-27** anything else is a `422` (it used to be dropped silently with a `200`). |
| **Side effect, not a separate endpoint** | - | When `PATCH /deals/:id/stage` (§7.1) sets `stage: 'Won'`, the backend must auto-create/update a `CustomerProduct` (`status: 'Active'`) for each Product on that Deal's accepted Quote (`FR-CRM-064`). Implement inside that same transaction, not as a client-triggered follow-up call. Still not implemented: deferred until Quotes have a real "accepted" flow. |

### 8.3 Projects (`FR-CRM-067`–`071`)

```ts
type ProjectStatus = 'Not Started' | 'In Progress' | 'On Hold' | 'Completed' | 'Cancelled'

interface Project {
  id: number
  company_id: number
  deal_id: number | null
  name: string
  status: ProjectStatus
  start_date: string
  target_end_date: string | null
  // Added 2026-09-03: planning estimates set by Sales before work is
  // confirmed, distinct from start_date (record-creation time, not a
  // schedule) and target_end_date (the deadline FR-CRM-098's projects-at-risk
  // report checks). Both nullable; no report/automation reads them yet.
  expected_proposal_date: string | null
  expected_start_date: string | null
  production_reference: string | null   // free-text ID and/or URL into Production's own system
  notes: string
  // Job closure (added 2026-12-05), set only by POST /projects/:id/complete.
  completion_note: string
  completion_files: { url: string; name: string }[]   // 0–5 evidence files, upload order (list added 2026-12-05)
  completion_file_url: string | null    // = completion_files[0], for older clients
  completion_file_name: string | null
  completed_at: string | null           // cleared on reopen; note and files stay
  completed_by: number | null
  company_name?: string   // only present on GET /projects rows (see below); the per-company list doesn't merge this in
}
```

| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/companies/:companyId/projects` | Sales/Admin | List: Company profile's "Projects" section (`FR-CRM-070`). |
| `POST` | `/companies/:companyId/projects` | Sales/Admin | Create manually, or prompted when a Deal is marked Won (`FR-CRM-068`). |
| `GET` | `/projects` | any | Cross-company list: a global Projects view, since `/companies/:companyId/projects` can only show one company at a time. Supports `status`, `company_id` filters; each row's `company_name` is merged in the same way `/companies/:companyId/products` merges Product into CustomerProduct. |
| `PATCH` | `/projects/:id` | Sales/Admin **or** Production (§1.7) | Production's role is scoped to `status` and `production_reference` only: enforce field-level, not just endpoint-level, authorization here: reject the request if the body contains any other key, don't just silently drop them. Writes a `project`/`status_changed` audit entry (§8.5) when `status` actually changes, same as `PATCH /customer-products/:id`. `components/Crm/AddProjectModal.vue` mirrors this client-side: a Production caller only ever sees/submits `status`/`production_reference`, since submitting the full field set would 403 against this same restriction. |
| `POST` | `/projects/:id/complete` | Sales roles, Production **or** Operation | **Added 2026-12-05 (closing a job).** Multipart `note` (required, non-blank) + `file` (optional since 2026-12-05; **0–5 files** as repeated `file` parts since 2026-12-05, more is `422`; without any, evidence from an earlier closure of the job is kept, with some they replace it and the earlier files are deleted: the evidence, e.g. a signed delivery/acceptance document or handover photos; same types/10 MB per-file limit as attachments). Sets `status` Completed, `completion_note`, `completion_files` (`[{url, name}]`, upload order), `completion_file_url`/`completion_file_name` (the first file, kept for older clients), `completed_at`, `completed_by`, and writes the `project`/`status_changed` audit entry. The **only** way to Completed: a create or `PATCH` with `status: Completed` is `422` (`fields.status: ["requires_completion_evidence"]`). `409` if already Completed, or Cancelled (reopen first). Moving a Completed project to another status (reopen) clears `completed_at`/`completed_by`; the last note and file stay. Sales roles may close a job so a team with no Production users isn't stuck. |

Do **not** add sub-resources for tasks/sprints/milestones under `/projects/:id`: `FR-CRM-071` explicitly rules this out; a Project here is a summary record, never a delivery-management tool.

### 8.4 Reports (`FR-CRM-054`, `056`, `093`–`098`)

All `/reports/*` endpoints are Sales Manager/Admin only (route-gated, same as §1.7). Every list-shaped report returns `[]` on an empty result, never `null`: a nil Go slice marshals to `null` and the frontend's `.map()`/`.length` on the response body would throw. Every report below is pre-sorted so the most urgent/highest-value row leads (see each row's description for the exact key): the frontend shouldn't need to re-sort client-side.

Every report also has a `GET /reports/<path>/export` counterpart taking the exact same query params and returning the same rows as `text/csv` (same `Content-Disposition: attachment` convention as §6's other CSV exports), e.g. `GET /reports/stalled-deals/export?assigned_to=12`. Not repeated as separate rows below; assume every path in this section has one.

Two report shapes the frontend dashboard doesn't compute today because the underlying data (lead-source conversion, product/project status) doesn't exist yet:

| Method | Path | Description |
|---|---|---|
| `GET` | `/reports/lead-source-conversion?assigned_to=&date_from=&date_to=` | Conversion rate by `Lead.source` (`FR-CRM-054`): `[{ source, total, qualified, conversion_rate }]`, sorted by `total` descending. |
| `GET` | `/reports/prospect-source-conversion?assigned_to=&date_from=&date_to=` | **Added 2026-09-03.** `FR-CRM-107`. Structural mirror of the row above, one funnel stage earlier: `[{ source, total, converted, conversion_rate }]`, "converted" = `status = 'Converted'`. **Admin/Marketing/Sales Manager/Sales Rep only**: a separate route group from the Admin/Sales-Manager-only `reports` group every other report lives under (`internal/routes/routes.go`'s `prospectReports`, the same role set as `/prospects` itself), since Marketing owns this funnel but has no access to any Deal/Lead report. `.../export` streams CSV, same pattern as every other report. **Refactored 2026-09-03 (later)**: the two "group by source, count a success condition" queries behind this row and the one above it were identical apart from which model/success-status, so both now call a shared `fetchSourceConversion(db, c, model, successCondition)` + `conversionRate(total, successful)` in `reports.go`, with each report's own public function just relabeling the generic `{source, total, successful}` row into its own typed shape (`Qualified` vs `Converted`). No behavior change. |
| `GET` | `/reports/ad-performance?date_from=&date_to=&platform=` | **Added 2026-12-05.** Admin/Sales Manager/Marketing. `{rows, totals}`; a row per live campaign (zeros included, spend desc then name): `spend` (months the window touches), `leads` (Prospects + Leads not from a Prospect conversion, created in the window), `qualified_leads` (reached Qualified or converted, a Prospect via its Lead), `deals`, `won_deals`, `won_value` (Deals created in the window), `cost_per_lead`, `cost_per_won_deal`, `roas` (null when the divisor is 0). **Added 2026-12-30:** `impressions`, `reach` (each month's reach added up), `clicks`, `ctr` (clicks per 100 impressions), `cpc`, `cpm`, `frequency`; each ratio uses only the months that recorded both numbers. `.../export` CSV adds a Total line. |
| `GET` | `/reports/ad-performance/monthly?months=&platform=` | **Added 2026-12-30.** Same roles. The report's totals per calendar month, oldest first, the current one included (`months` 1 to 12, default 6): `[{month, spend, leads, won_deals, won_value}]`. |
| `GET` | `/reports/customers-by-product-status?product_id=&status=&company_tag=` | "Which customers use Product X" / "have a Project in status Y" (`FR-CRM-056`); do not confuse with the `business_unit`/`channel` filters in §9, which are lightweight Deal tags, not this real relationship query. Sorted by `start_date` descending (most recently onboarded first). |

Six more, going beyond the dashboard's aggregate stat cards into "which specific records need attention." `company_tag`, where accepted, matches the same tag-array-overlap semantics as every other `company_tag` filter in this spec (§9):

| Method | Path | Description |
|---|---|---|
| `GET` | `/reports/win-loss-reasons?date_from=&date_to=&assigned_to=&company_tag=` | `FR-CRM-093`. Every closed Deal (`won` or `lost`), grouped by `"won"` or its `lost_reason` code: `[{ reason, count, value }]`, sorted by `count` descending. **Updated 2026-10-01:** `date_from`/`date_to` match when the Deal closed; `won_at` for won, `stage_entered_at` (entry into the Lost lane) for lost, not its `created_at`. Answers "why are we losing," not just the dashboard's win-rate number. A lost Deal missing `lost_reason` (shouldn't happen given `lost_reason`'s required-on-Lost validation, but tolerated defensively) groups under `"other"` rather than being dropped. |
| `GET` | `/reports/outcomes?date_from=&date_to=&assigned_to=&company_tag=` | **Added 2026-12-14** (§7.1a). Same filters and closed-in-window rule as `win-loss-reasons`; each closed Deal counts once, through its newest review whose `result` equals its status (none = unreviewed). `{ won, lost, win_rate, lost_rate (percent, 1 decimal, 0 with no closed deals), reviewed_won, reviewed_lost, won_value, lost_value, avg_value_won, avg_value_lost (0 when none), won_reasons, lost_reasons: [{ reason, count, value }] (primary reasons, count desc; won without a review → "unreviewed"; lost without one → "legacy_<lost_reason>" or "unreviewed"), pricing: { won_due_to_pricing, lost_due_to_pricing } (reviewed deals whose primary or other reasons include a pricing reason), factors: [{ factor, won: {rating: n}, lost: {rating: n} }] (every factor key in order, ratings with n > 0) }`. No CSV export. |
| `GET` | `/reports/outcome-competitors?date_from=&date_to=&assigned_to=&company_tag=` | **Added 2026-12-14.** Same Deals and matching reviews as `/reports/outcomes`, grouped by `competitor_name` (trimmed, case-insensitive, shown in the newest review's spelling; blank excluded): `[{ competitor, wins, losses, lost_value, top_loss_reasons: [{ reason, count }] (top 3 primary reasons of the losses) }]`, sorted by `losses` desc, `wins` desc, name. No CSV export. |
| `GET` | `/reports/stalled-deals?min_days=&assigned_to=&company_tag=` | `FR-CRM-094`. Open Deals with no logged Activity for at least `min_days` (default 14, falling back to the Deal's own `created_at` if it has never had one): `[{ deal_id, title, company_name, stage, value, assigned_to, last_activity_at, days_stalled }]`, sorted by `days_stalled` descending (coldest first). Surfaces deals quietly going cold, not yet marked Lost. |
| `GET` | `/reports/outstanding-balance?assigned_to=&company_tag=` | `FR-CRM-095`. Won Deals whose recorded Payments sum to less than the Deal's `value`: `[{ deal_id, deal_title, company_name, deal_value, paid_amount, outstanding_amount, aging }]`, sorted by `outstanding_amount` descending, every row money still owed. `aging` is `'overdue' \| 'upcoming' \| 'none'`: added 2026-09-15 alongside §7.5a's Payment Installment schedule: `'none'` when the Deal has no installment schedule defined (this report's original, pre-`aging` behavior, unchanged), otherwise `'overdue'` if any of that Deal's installments is overdue per §7.5a's waterfall helper (`utils.ComputeInstallmentStatusesFromPayments`, run against this Deal's Payments), else `'upcoming'`. Batches every row's installments in one query (`applyOutstandingBalanceAging`), not N+1 per row. **2026-09-27:** `receivable_amount` is the latest Accepted Quote's taxable amount + VAT (`receivable_source: 'quote'`) only when that quote has priced line items; otherwise (no Accepted quote, or e.g. an uploaded PDF whose extraction found no items) the Deal `value` (`'deal_value'`); `outstanding_amount` = receivable − `paid_amount` − `wht_amount`, rows within 0.005 of zero dropped. **Changed 2027-01-02:** `receivable_amount` includes approved change requests (§7.11), also on their own as `change_request_amount`. |
| `GET` | `/reports/quotes-expiring-soon?within_days=&assigned_to=&company_tag=` | `FR-CRM-096`. Sent quotes (not yet Accepted/Rejected) whose `validity_date` falls within the next `within_days` (default 7): `[{ quote_id, deal_id, deal_title, company_name, validity_date, total_value }]`, sorted by `validity_date` ascending (soonest-to-expire first). The forward-looking mirror of `Quote`'s `EffectiveStatus`-derived `expired` state (§7.4), same permissive RFC3339-or-bare-date `validity_date` parsing, a value that fails to parse is silently skipped rather than erroring the whole report. `assigned_to`/`company_tag` match against each quote's parent Deal (there's no single SQL join spanning quotes/deals/companies here, so this is resolved in application code). |
| `GET` | `/reports/contracts-stuck?min_days=&assigned_to=&company_tag=` | `FR-CRM-097`. Contracts sitting in `draft` or `sent` for at least `min_days` (default 14) without being signed: `[{ contract_id, deal_id, deal_title, company_name, status, assigned_to, days_in_status }]`, sorted by `days_in_status` descending (longest-stalled first). `assigned_to` here is the parent Deal's assignee, not a field on `Contract` itself. `Contract` has no start/end date to measure true expiration by (only `signed_date`, set once actually signed), so this tracks staleness before signature instead: the contract-side equivalent of `stalled-deals` above. |
| `GET` | `/reports/projects-at-risk?company_tag=` | `FR-CRM-098`. Projects whose `target_end_date` has already passed but whose `status` isn't `Completed`/`Cancelled`: `[{ project_id, name, company_id, company_name, status, target_end_date, days_overdue }]`, sorted by `days_overdue` descending. The delivery-side equivalent of `stalled-deals`, for whoever owns customer-delivery visibility (§8.3). No `assigned_to` filter: `Project` has no owner/assignee field, only a Company FK. |

### 8.5 Audit log (`FR-CRM-082`)

```ts
interface AuditLogEntry {
  id: number
  entity_type: string       // 'deal' | 'project' | 'customer_product' | ...
  entity_id: number
  action: string             // e.g. 'stage_changed', 'status_changed', 'signed_in' (§1.2)
  before: Record<string, unknown> | null
  after: Record<string, unknown> | null
  actor_id: number
  created_at: string
}
```

| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/audit-log` | Admin, Sales Rep, Sales Manager | Filters: `entity_type`, `entity_id`, `actor_id`, date range; full, unrestricted use of all of these is **Admin-only**. Must be **append-only** at the storage layer (`NFR-007`): no `PUT`/`DELETE` route should exist for this resource at all. **2026-09-25:** `action` (e.g. `stage_changed`) is now honored for every role; it narrows within the role's visible slice and can never widen it. It was previously ignored, so the Activities pages' `action=stage_changed` call also got back every other Deal audit row for an Admin (and `reassigned` rows for a Sales Manager), none carrying `after.stage`, which rendered as a bare "Stage set:" with nothing after the colon. |

At minimum, write an entry whenever: a Deal's `stage` changes, a Deal's `status` becomes `won`/`lost`, or a `CustomerProduct`/`Project` `status` changes (per `FR-CRM-082`'s explicit minimum scope); all four are now implemented (`deals.go` for the Deal events, `projects.go`/`products.go` for the other two). The frontend's `/admin/activity-log` page is already repointed at this real endpoint.

**Non-Admin restriction (added 2026-09-08, widened 2026-09-09).** `/audit-log` was Admin-only until a frontend need surfaced: the Activities pages wanted a Deal's pipeline (stage-change) history as read-only context, without opening up the full Admin audit viewer. The route gate itself now also admits Sales Rep/Sales Manager, but `AuditLogHandler.List` hard-restricts what a non-Admin caller can see, regardless of what they ask for, to `entity_type = "deal"`: any `entity_type`/`actor_id` query params they send are silently ignored (`entity_id`/`date_from`/`date_to` still apply, so a specific Deal's history, or a date-bounded slice across Deals, can still be requested). This keeps a non-Admin from reading other entity types (`settings`, `project`, `customer_product`) or browsing by `actor_id`.

Which `action`s within that Deal-only slice a non-Admin sees differs by role: **Sales Rep** gets `stage_changed` only. **Sales Manager** also gets `reassigned`/`bulk_reassigned`: widened 2026-09-09 (`FR-CRM-025`/`M-8`: a Sales Manager performs Deal reassignments and needs to see who held a Deal before, to rebalance workload without losing accountability), whereas the Deal detail page's own "Owner History" card and a Sales Rep's own `/audit-log` access stay `stage_changed`-only. See `internal/handlers/auditlog.go` and the `TestRBAC_AuditLogRestrictedForNonAdmin` regression test in `tests/rbac_test.go`.

### 8.6 Admin Settings (`FR-CRM-058`, `FR-CRM-091`)

A singleton row (`AppSettings`, always `id: 1`) holding two Admin-configurable, company-wide figures that don't warrant their own table. Seeded on first run (`quarterly_sales_target: 3000000`, `annual_revenue_goal: 12000000`) so `GET /dashboard/summary` always has a value even before an Admin has ever touched this screen.

```ts
interface AppSettings {
  id: number
  quarterly_sales_target: number   // FR-CRM-058; feeds §9's pipeline_coverage_ratio
  annual_revenue_goal: number      // FR-CRM-091; feeds §9's annual_revenue_progress_ratio/annual_revenue_trend
  lead_scoring_mql_threshold: number   // FR-CRM-007; the MQL band's lower bound; see Lead scoring (§8.8)
  lead_score_*: …                      // the rest of the lead score model (weights, full points, recency tiers, decay, band style/thresholds); read/written as one via /leads/scoring-model and PUT /admin/lead-scoring-model
  smtp_configured: boolean         // read-only, added 2026-09-09; derived from config.Config.SMTPHost at request
                                    // time (not a stored column), not settable via PATCH. Lets an Admin see from
                                    // the app itself whether Task due-date email reminders can actually send.
  updated_at: string               // "last updated" hint for the Admin config UI, neither figure resets itself automatically
  // Added 2026-12-02 (FR-CRM-042): our own company's letterhead on the Quote PDF
  // (models.CompanyProfile, embedded). All free text, '' by default = left off the PDF.
  company_name: string             // as registered, usually Thai
  company_name_en: string
  company_address: string          // full registered address incl. postal code
  company_tax_id: string           // stored normalized (spaces/dashes dropped, like Company.tax_id)
  company_branch_code: string      // 5 digits ("00000" = head office) or ''
  company_phone: string
  company_email: string
  company_website: string
  quote_terms: string              // standard terms printed on every Quote PDF after the quote's own notes
}
```

| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/admin/settings` | Admin | Returns the singleton row. |
| `PATCH` | `/admin/settings` → `campaign_max_targets` | Admin | **Added 2026-12-05.** The campaign run size limit (1 to 5000, default 200; `422` outside the range). `POST /campaigns/:id/tasks` is `422` (`fields.targets: ["too_many"]`) above it; the New Campaign wizard reads it from `GET /admin/settings`. |
| `PATCH` | `/admin/settings` | Admin | Body: `{ quarterly_sales_target: number, annual_revenue_goal: number }`. **Both fields are required on every request**; this is a singleton config row, not a per-field partial-update resource, so an omitted field is a `422` rather than "leave it unchanged." Both must be `>= 0`. Writes an audit-log entry (`entity_type: "settings"`, `action: "updated"`) only when at least one value actually changed: a no-op PATCH (identical values) doesn't add a second entry. **Updated 2026-09-24 (FR-CRM-124):** also optional `weekly_digest_enabled: boolean` (default `true`; omitting it leaves it unchanged). The row also carries server-set `last_weekly_digest_at` (read-only). **Updated 2026-12-02 (FR-CRM-042):** the letterhead fields above are optional too; each is kept when omitted, trimmed, and cleared by `""`; `company_branch_code` must be 5 digits (`422 fields.company_branch_code: ["invalid"]`), `company_email` a valid address (`["invalid"]`), and lengths are capped (200 for one-line fields, 500 for `company_address`, 3000 for `quote_terms`; `["too_long"]`). A change is audited in the same entry under `company_profile`. |
| `GET` | `/admin/weekly-digest/preview` | Admin | **Added 2026-09-24 (FR-CRM-124).** Renders the weekly Overview Pipeline summary's email as it would go out now, without sending (`recipients`: the active Admins/Sales Managers with an email address): `{ subject, body, recipients: string[], week_from, week_to, enabled, smtp_configured, last_sent_at }`. |
| `POST` | `/admin/weekly-digest/test` | Admin | **Added 2026-09-24 (FR-CRM-124).** Puts the current digest in the calling Admin's own bell (`weekly_digest`, `data.test: true`) and, when SMTP is configured and they have an address, emails it to them too: `{ sent_to }` is that address, `""` when only the bell got it (**2026-12-31**; it was a `422` without SMTP). Doesn't affect the Monday schedule. **Scheduled send (2026-09-25):** from Monday 08:00 server-local time (`TZ`), the hourly check claims the week with one conditional update before sending, so a second API instance can't send it again; the claim is released only when every email failed, so the next hour retries. **Updated 2026-12-31:** the bell comes first and needs no SMTP, one row per person per week, and a retry never adds a second; the email is an extra when SMTP is configured. A settings save never touches `last_weekly_digest_at`. Money and percentages are formatted like the page (`฿1.6K`, rounded cohort %). |

`annual_revenue_goal` (`FR-CRM-091`) has no automatic per-year reset: an Admin is expected to update it manually at the start of each calendar year (`updated_at` above is the intended staleness signal for that). `annual_revenue_trend` in §9 always tracks the **current** calendar year (Jan through the current month) regardless of when the goal was last set.

### 8.7 Per-quarter Sales Targets (`FR-CRM-092`)

`quarterly_sales_target` (§8.6) is one flat annual figure, always divided by 4 for "whatever quarter it is right now": fine until an Admin wants to set a *different* target for a specific quarter (e.g. a higher Q4 push, or pre-setting next year's Q1 before this year ends). `SalesTarget` is a row-per-`(year, quarter)` table that overrides the flat fallback for its own period only: purely additive: a quarter with no row just falls back to `quarterly_sales_target / 4`, so nothing changes for an Admin who never touches this.

```ts
interface SalesTarget {
  id: number
  year: number
  quarter: number       // 1-4
  target_value: number  // the true quarterly figure, NOT divided by 4 the way quarterly_sales_target is
  created_at: string
  updated_at: string
  created_by: number | null
  updated_by?: number          // omitted until someone edits the card
}
```

| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/admin/sales-targets` | Admin | Filter: `year`. Returns every row (optionally scoped to one year), ordered oldest-to-newest. |
| `POST` | `/admin/sales-targets` | Admin | Body: `{ year: number, quarter: number, target_value: number }`. `quarter` must be 1–4, `year` a plausible calendar year, `target_value >= 0` and required. One row per `(year, quarter)`: a second `POST` for an already-targeted period is a `422` pointing the caller at `PATCH` instead. |
| `PATCH` | `/admin/sales-targets/:id` | Admin | Same body/validation as `POST`. Moving a row's `(year, quarter)` onto another existing row's period is rejected the same way. |
| `DELETE` | `/admin/sales-targets/:id` | Admin | Reverts that period back to the flat `quarterly_sales_target / 4` fallback: safe and reversible (re-`POST` the same period to restore the override). |

Every write here also invalidates `GET /dashboard/summary`'s response cache (§9): a `SalesTarget` change affects `pipeline_coverage_ratio`/`quarterly_sales_target` without ever touching the `deals` table, so nothing else would surface the change promptly otherwise.

### 8.8 Admin Configuration (option lists, lead scoring, notifications)

🟢 **Required now**: fully implemented and routed, but previously undocumented here. Replaces several enums/lists that used to be hardcoded (`DealStage`, `LeadSource`) or unconstrained free text (`Company.industry/size/revenue_size`, `Contact.role_title`, Product category) with Admin-editable, DB-backed option rows; every Create/Update endpoint elsewhere in this spec that references one of these values (Lead/Deal `source`/`channel`, Deal `stage`, Contact `role_title`, etc.) validates against the corresponding active row here rather than a fixed Go enum. **Exception (2026-09-10):** `Company.industry` was reverted to free text on the frontend (a free-typed combobox, not a dropdown); `IndustryOption` rows are no longer a validation gate for it; see §4's note and `/admin/industries` below.

**Auth split (fixed 2026-09-09).** Every option-list resource below (except Lead-scoring criteria/Notification rules, still fully `adminOnly`) splits by verb: `GET` (list) is open to every authenticated role (`authed`, no role check) since these back plain dropdowns/filters on pages with no role restriction of their own (Deal/Lead/Contact/Company/Project create-and-edit forms, the shared Dashboard, the Kanban board, Marketing's own `/prospects*` pages). `POST`/`PATCH`/`DELETE` stay `adminOnly`. Previously the whole resource (including `GET`) was bundled into one Admin-only route group, so any non-Admin role loading one of these dropdowns got a silent 403 that the frontend's axios interceptor turned into a hard redirect away from the page: Marketing's own primary `/prospects*` pages were the worst-hit instance, since Marketing has no other resource to fall back to. Regression-guarded by `TestRBAC_PipelineStagesLeadSourcesListOpenWritesAdminOnly`/`TestProspectSources_ListOpenWritesAdminOnly` in `tests/`.

Every option-list resource below (`PipelineStage`, `LeadSourceOption`, `IndustryOption`, `CompanySizeOption`, `RevenueSizeOption`, `JobTitleOption`, `ProductCategoryOption` (§3a), `ProspectStage`) shares the same shape and endpoint pattern:

```ts
interface PipelineStage {          // the only one with extra fields; see note below
  id: number
  name: string                     // unique
  sort_order: number
  is_active: boolean
  is_won_stage: boolean            // this stage's Deals auto-transition status to "won"
  is_lost_stage: boolean           // this stage's Deals auto-transition status to "lost", require lost_reason
  created_at: string
}

interface OptionRow {              // LeadSourceOption / IndustryOption / CompanySizeOption /
  id: number                       // RevenueSizeOption / JobTitleOption / ProductCategoryOption
  name: string                     // unique
  is_active: boolean
  created_at: string
}
```

| Method | Path | Description |
|---|---|---|
| `GET` / `POST` | `/admin/pipeline-stages` | List / create a `PipelineStage`. Seeded on first run from the previously hardcoded `DealStage` enum (`Lead, Qualified, Proposal Sent, Negotiation, Won, Lost`) so existing Deals validate unchanged. **Updated 2026-09-24:** optional `stale_days` (1–365, or `null` for the default 14); how long a record may sit in this stage before the Overview Pipeline flags it stale; not used on won/lost/disqualified stages. Unlike the stage's other fields, an update that omits `stale_days` leaves the saved value alone (older clients can't wipe it); only an explicit `null` resets it. **Updated 2026-09-24:** renaming a stage repoints every record that stores it by name; Deals' `stage` (for pipeline stages) or Prospects' `status` (for Prospect stages), plus `previous_stage`, in the same transaction, including soft-deleted rows, without touching their `updated_at`. A Deal created without a stage now starts in the first active non-won/lost stage by `sort_order` (seeded `Lead`), not the literal name, and Lead→Deal conversion falls back to that stage if `Qualified` no longer exists, so renaming the first stage (e.g. `Lead` → `Discovery`) is safe. **Updated 2026-09-25:** names are trimmed and must fit the column records store them in, at most 64 characters for a pipeline stage (`deals.stage`), 16 for a Prospect stage (`prospects.status`), and a name another stage already has (including a soft-deleted one) is a `422` on create *and* update; both used to surface as a `500` from the rename cascade or the unique index. A converted Lead's Deal takes the stage's configured default probability and forecast category, like Deal Create. Known limitation: stage-change audit rows keep the name at the time of the move, so the time-in-stage report (`GET /reports/sales-cycle`'s `by_stage`) shows a renamed stage's history under its old name, separately from the new one. **Updated 2026-12-03:** optional `description` (at most 100 characters; blank = `null`); the subtitle under the stage's name on the Kanban lanes; the frontend shows its built-in text for the seeded stage names when it's `null`. Kept when omitted on update, like `stale_days`. |
| - | `PipelineStage.default_probability` | **Added 2026-10-01.** Read-only, on every list/create/update response: the win probability a Deal entering this stage gets when none is sent; 100 for the Won-flagged stage, 0 for Lost, otherwise spread 10→90 across the active open stages in `sort_order` (an inactive stage falls back to the old fixed table). The single source for it: the frontend prefills the probability input from this instead of keeping its own table. Since every open stage's value depends on the whole funnel, refetch the list after a stage write. |
| `PATCH` / `DELETE` | `/admin/pipeline-stages/:id` | Update (including `is_active`/`sort_order`/`is_won_stage`/`is_lost_stage`) / delete. **Fixed 2026-09-10**: setting `is_won_stage`/`is_lost_stage` on a stage now clears that flag from every other row (one transaction alongside the save); `DealHandler.UpdateStage`/`checkDealIdleRule` resolve "the" won/lost stage with a single lookup, so two rows flagged at once used to leave that pick undefined instead of erroring. |
| `GET` / `POST` | `/admin/lead-sources` | List / create a `LeadSourceOption`: shared by `Lead.source` and `Deal.channel`. Seeded from the retired `LeadSource` enum (`Referral, Website, Event, Ads, Other`). |
| `PATCH` / `DELETE` | `/admin/lead-sources/:id` | Update / delete. |
| `GET` / `POST` | `/admin/industries` | List / create an `IndustryOption`. Seeded from the frontend's retired `INDUSTRY_OPTIONS` constant. Curation-only, not a validation gate: `Company` Create/Update auto-register any typed `industry` value as an active row here rather than rejecting it (see §4's note), so this list is best read as "industries seen so far, tunable by an Admin" rather than an enforced whitelist. |
| `PATCH` / `DELETE` | `/admin/industries/:id` | Update / delete. Deactivating a value here doesn't stop a Company from being re-saved with it; that reactivates the row (§4) rather than being rejected. |
| `GET` / `POST` | `/admin/company-sizes` | List / create a `CompanySizeOption` for `Company.size`. No prior hardcoded list: the seeded rows (`1-10 คน` … `1000+ คน`, plus `> 100 คน`, updated 2026-09-22 to carry a "คน"/people unit) are a tunable starting point, not a fixed business rule. The seed only fills an **empty** table, so **2026-09-23** added a one-time startup migration (`database.MigrateCompanySizeDefaults`) for databases seeded earlier: it renames the old unit-less defaults (`1-10` … `1000+`) to their "… คน" names, repoints every Company using them in the same transaction (`Company.size` stores the option name, and Create/Update reject an inactive/unknown one), and adds `> 100 คน`. It's skipped once `> 100 คน` exists in any state, so an Admin's later renames aren't undone; custom sizes and values that were never a default (e.g. a legacy `50-100`) are left alone. List order is `name ASC` as text; the frontend re-sorts by headcount (`stores/companySizeOptions.ts`). |
| `PATCH` / `DELETE` | `/admin/company-sizes/:id` | Update / delete. |
| `GET` / `POST` | `/admin/revenue-sizes` | List / create a `RevenueSizeOption` for `Company.revenue_size`. Same "tunable starting point" framing as company-sizes. |
| `PATCH` / `DELETE` | `/admin/revenue-sizes/:id` | Update / delete. |
| `GET` / `POST` | `/admin/job-titles` | List / create a `JobTitleOption` for `Contact.role_title`. |
| `PATCH` / `DELETE` | `/admin/job-titles/:id` | Update / delete. |
| `GET` / `POST` | `/admin/product-categories` | List / create a `ProductCategoryOption` for `Product.category`. |
| `PATCH` / `DELETE` | `/admin/product-categories/:id` | Update / delete. |
| ~~`/admin/prospect-sources`~~ | | **Removed 2026-12-08.** `Prospect.source` validates against `LeadSourceOption` (`/admin/lead-sources`), the same list as Lead `source`/Deal `channel`. The old `prospect_source_options` table is no longer read. |
| `GET` / `POST` | `/admin/prospect-stages` | List / create a `ProspectStage` for `Prospect.status` (§3a): replaces the previously hardcoded `ProspectStatus` *working*-stage enum (`New/Engaging/Nurturing/Disqualified`) as the source of truth. `"Converted"` is deliberately **not** a row here; it's the system-set terminal status `POST /prospects/:id/convert` alone sets (see the `ProspectStatus` note above), so Create/Update reject a client-supplied `name: "Converted"` with `422`. No `is_won_stage`/`is_lost_stage` equivalent: Prospect stages are a straight funnel sequence, not a win/loss outcome, but `is_disqualified_stage` mirrors that pattern for the one stage that does gate behavior (the frontend's "Convert to Lead" action visibility/status badge color, and, added same day, `checkProspectStaleRule`'s FR-CRM-107 exclusion), so renaming "Disqualified" doesn't silently break any of the three. Added 2026-09-09. **Updated 2026-09-24:** optional `stale_days` (1–365, or `null` for the default 14); how long a record may sit in this stage before the Overview Pipeline flags it stale; not used on won/lost/disqualified stages. Unlike the stage's other fields, an update that omits `stale_days` leaves the saved value alone (older clients can't wipe it); only an explicit `null` resets it. **Updated 2026-09-24:** a rename repoints Prospects' `status`/`previous_stage` in the same transaction (see pipeline stages). **Updated 2026-12-03:** optional `description` (at most 100 characters; blank = `null`); the subtitle under the stage's name on the Kanban lanes; the frontend shows its built-in text for the seeded stage names when it's `null`. Kept when omitted on update, like `stale_days`. |
| `PATCH` / `DELETE` | `/admin/prospect-stages/:id` | Update (including `is_active`/`sort_order`/`is_disqualified_stage`) / soft-delete (`is_active: false`, not a hard row delete: existing Prospects may still reference the name). Same reserved-name rejection as Create. **Fixed 2026-09-10**: setting `is_disqualified_stage` now clears that flag from every other row (one transaction alongside the save), same fix and reasoning as `is_won_stage`/`is_lost_stage` above; `checkProspectStaleRule` resolves "the" disqualified stage with a single lookup. |
| `GET` / `POST` | `/admin/lead-stages` | List (any role) / create (Admin) a `LeadStage` for `Lead.status`: replaces the hardcoded `New/Contacted/Qualified/Nurturing/Disqualified` enum (seeded as those five, so existing Leads stay valid). Body `{ name, sort_order, is_active?, is_qualified_stage, is_disqualified_stage, is_parked_stage, stale_days?, description? }`. Name ≤ 25 characters (`leads.status` is varchar(16)), unique; `"Converted"` is reserved (the Overview Pipeline's derived lane) → `422`. A status has at most one meaning (`422` otherwise): **qualified**, where `POST /leads/:id/convert` moves the Lead and what the dashboard/Source Performance count as qualified (one stage; setting it clears it elsewhere); **disqualified**; closed (dashboard count, open-record counts, Overview lost lane; one stage); **parked**, not active work, e.g. Nurturing, excluded from a rep's load for auto-assign (any number). `stale_days`/`description` behave as on Prospect stages. Lead create/update/status validate against the **active** names; a new Lead with no status gets the first active status with no meaning, else the first active status (the frontend's `useLeadStagesStore().defaultStatus` follows the same rule). `GET /leads?sort=status` follows `sort_order`. Added 2026-12-04. |
| `PATCH` / `DELETE` | `/admin/lead-stages/:id` | Update / soft-delete (`is_active: false`; existing Leads keep the name, new saves can't pick it). A rename repoints Leads' `status`/`previous_stage` and lead-scoring criteria with `field: "status"` matching the old name, in one transaction. Added 2026-12-04. |

**Custom fields** (`FR-CRM-081`, added 2026-12-02; code: `internal/handlers/custom_fields.go`, `custom_field_values.go`, `internal/models/custom_field.go`). Admin-defined extra fields on Deals, Companies and Contacts. Labels are a single string (the app stores no bilingual config labels elsewhere either).

```ts
interface CustomFieldDefinition {
  id: number
  entity: 'deal' | 'company' | 'contact'      // fixed after create
  key: string                                 // ^[a-z][a-z0-9_]{0,49}$, unique per entity, fixed after create
  label: string                               // max 100
  type: 'text' | 'long_text' | 'number' | 'date' | 'select' | 'checkbox'   // fixed after create
  options: string[] | null                    // select only: ≥1, unique (case-insensitive), max 100 chars each
  required: boolean                           // not allowed on a checkbox
  sort_order: number
  is_active: boolean
  created_at: string
}
```

| Method | Path | Description |
|---|---|---|
| `GET` | `/admin/custom-fields` | Every definition (active and inactive), ordered by entity, `sort_order`, id. `?entity=deal\|company\|contact` (422 otherwise), `?active=true`. Open to every authenticated role: forms and detail pages render them. |
| `POST` | `/admin/custom-fields` | Admin only. 422 `fields.<name>`: `required`/`invalid`/`too_long`; `key` `duplicate` when the entity already has it (inactive definitions included). |
| `PATCH` | `/admin/custom-fields/:id` | Admin only. Full update of `label`, `options`, `required`, `sort_order`, and `is_active` when sent. Sending a different `entity`/`key`/`type` is 422 `immutable`. Removing an option or making a field required doesn't rewrite stored values. |
| `DELETE` | `/admin/custom-fields/:id` | Admin only. Deactivates (`is_active: false`); stored values stay on the records and keep appearing in their `custom_fields`. |

**Values** live on each record as `custom_fields` (jsonb, never null, always an object in responses, `{}` when empty), keyed by `key`: `text`/`long_text` (max 500/5000 chars, trimmed)/`date` (`YYYY-MM-DD`)/`select` (one of `options`) as strings, `number` as a JSON number (a numeric string is accepted and stored as a number), `checkbox` as a boolean. Returned by every Deal/Company/Contact single-record and list response (staff and Open API), webhook payloads and Trash.

Writes (`POST`/`PUT` `/deals`, `/companies`, `/contacts`, staff and Open API):

- **`PUT` with `custom_fields` omitted keeps every stored value** and runs no custom-field validation. The records' PUTs are otherwise full replacements (§7.1, frontend `biz_spec/design-system.md` §8); this key is the exception, so a client that doesn't know about custom fields (an older form, the Kanban's full PUT, an integration) never wipes them. `PATCH /deals/:id/stage` doesn't touch them either.
- **`custom_fields` present is a merge by key:** each sent key replaces that value, `null` or `""` clears it, keys not sent keep their stored value. `custom_fields: null` changes nothing (but still runs the required check below).
- Validation (422, `error.fields["custom_fields.<key>"]`): `unknown_field` (no definition), `invalid` (wrong type / bad date / not an object → `fields.custom_fields`), `too_long`, `not_an_option`, `inactive_field` (a *changed* value for a deactivated definition), `required` (an active required definition with no value after the merge). A sent value equal to the stored one is accepted as is, so a removed select option or a deactivated field never blocks saving a record that still holds it.
- `POST` treats an omitted `custom_fields` as `{}` and enforces required definitions. The required check runs on a `PUT` only when `custom_fields` is sent, so a newly required field doesn't block saves until the record's form is saved with its custom fields.
- Open API (API key) writes are type-checked but **never** required-checked: an integration can't know which fields an Admin has since made required. Same for Lead Convert's optional `deal.custom_fields` (the board's drag-to-convert has no form for them).
- Records written without going through these handlers (import, Lead/Prospect conversion's Company/Contact, seeds) start with `{}`.

Merge (`POST /companies|contacts/:id/merge`): a key the target lacks takes the first source's value (in `source_ids` order), reported as `custom_fields.<key>` in `filled`. CSV exports (`/deals|companies|contacts/export`) append one column per *active* definition (header = label, in `sort_order`; numbers as plain decimals, checkboxes `Yes`/`No`); values of deactivated definitions aren't exported. Not yet: custom-field filters/sort on the lists, and CSV import of custom values.

**Lead scoring** (`FR-CRM-006`/`007`; reworked 2026-12-01 into a weighted, normalized B2B model; code: `internal/scoring`, frontend guide: `pages/crm/lead-scoring.vue`):

```
Score (0–100) = Fit × w_fit + Behavior × w_behavior + Intent × w_intent + Recency × w_recency      (weights %, sum 100; default 40/35/15/10)
Fit/Behavior/Intent part (0–100) = clamp( round( Σ matched criteria points ÷ full points × 100 ), 0, 100 )   (full points default 75/100/60)
per-occurrence engagement points = weight × (1 − decay%) ^ floor(age days ÷ decay period)                    (default −10% / 30 days)
Recency (0–100) = score of the first tier whose within_days covers the time since the last engagement, else 0 (default 1d 100, 7d 75, 30d 50, 60d 25)
last engagement = newest call/email/meeting Activity or non-negative LeadEvent on the Lead, else Lead.created_at
score_band = stages cold <warm(30)≤ warm <mql(50)≤ mql <sql(70)≤ sql <hot(85)≤ hot  , or grades d <c(40)≤ c <b(60)≤ b <a(80)≤ a
classification (kept for older consumers) = 'sql' if sales_ready or band ∈ {sql, hot, a, b} · 'mql' if band ∈ {mql, c} · else 'none'
marketing_score / sales_score = clamp( round( Σ points of matched criteria with that track ), 0, 100 )
```

**Lead fields:** `score`, `score_fit`/`score_behavior`/`score_intent`/`score_recency` (0–100 each), `score_band`, `marketing_score`, `sales_score`, `last_engaged_at`, `classification` (server-computed, never client-settable); `sales_ready` (a rep's manual Sales Ready mark, on `PUT /leads/:id`, `sales_ready: false` clears it, `classification: "sql"` still sets it, omitted keeps it); Fit inputs `job_title`, `is_decision_maker`, `location`, `budget_identified` (optional on `PUT`: omitted keeps the stored value). A one-time boot migration sets `sales_ready` on every Lead whose `classification` was `sql` before the column existed.

**When a score is recomputed:** Lead create/update, `PATCH /leads/:id/status`, `PATCH /leads/bulk-tag`, `POST /prospects/:id/convert`, an Activity or LeadEvent created/deleted on a Lead, a Company update (its open Leads), a Lead joining/leaving a Company (that Company's other open Leads, `company_lead_count`), any criteria or model change (every open Lead), and a daily background pass (`notifier.StartLeadScoreRefresh`, also at boot) for Recency and decay. A converted Lead's score is frozen at conversion. Rescores write only the score columns (`updated_at` doesn't move).

```ts
interface LeadScoringCriterion {
  id: number; name: string /* unique */
  field: LeadScoringField   // closed set below; anything else 422 fields.field ["invalid"]
  category: 'fit' | 'behavior' | 'intent'   // fixed by field, except event (behavior|intent) and has_tag (intent|fit|behavior); 422 if not allowed
  match_value: string       // required (422) for fields marked *; cleared for the rest; event: a LeadEventType (422 if unknown)
  weight: number            // points; negative = penalty
  threshold: number         // occurrences fields: 0 = every occurrence (decayed), N ≥ 1 = once at N+; no_activity_days: days (≥1); company_lead_count: people (≥2)
  track: '' | 'marketing' | 'sales'   // omitted = default by field / event type
  is_active: boolean; created_at: string
}
// Fit:      source*, has_company_name, has_phone, has_email, personal_email (free-mail domain), company_industry* (case-insensitive),
//           company_size*, company_revenue*, business_unit*, job_title* (contains, case-insensitive), decision_maker, location* (case-insensitive), budget_identified
// Behavior: activity_call, activity_email, activity_meeting, activity_line (occurrences), event* (occurrences), no_activity_days (days)
// Intent:   status*, has_interest_item, company_lead_count (people), event*, has_tag*
type LeadEventType = 'email_open' | 'email_click' | 'website_visit' | 'case_study_download' | 'whitepaper_download' | 'webinar_attended'   // marketing
  | 'pricing_page_visit' | 'demo_request' | 'contact_sales' | 'trial_signup' | 'enterprise_plan_view' | 'competitor_comparison_view'
  | 'integration_docs_view' | 'product_category_search'                                                                                    // sales
  | 'unsubscribe' | 'email_bounced'                                                                                                       // marketing, negative (not engagement)
interface LeadEvent { id: number; lead_id: number; type: LeadEventType; note: string; occurred_at: string; source: 'manual' | 'api'; created_by_id: number | null; created_at: string }
```

| Method | Path | Roles | Description |
|---|---|---|---|
| `GET` / `POST` | `/admin/lead-scoring-criteria` | Admin | List (active + inactive) / create. A write rescores every open Lead. Seeded on first run with 30 defaults (the B2B benchmark: ICP industry, ideal size, decision maker, target market, budget, competitor customer, personal email −20; email open/click, website, pricing, case study, whitepaper, webinar, demo, contact sales, trial, call, LINE chat, meeting, 30 days quiet −20, unsubscribe −50, fake email −100; pricing 2+, competitor comparison, category search, integration docs, 2+ people at the company, enterprise plan). An existing install gets a category's defaults only if that category has no rows at all. |
| `PATCH` / `DELETE` | `/admin/lead-scoring-criteria/:id` | Admin | Update / deactivate (soft `is_active: false`). Both rescore every open Lead. |
| `GET` | `/leads/scoring-model` | `salesPipelineRoles` | `{ weights: {fit, behavior, intent, recency}, full_points: {fit, behavior, intent}, recency_tiers: {within_days, score}[], decay_percent, decay_period_days, band_style: 'stages' \| 'grades', stage_thresholds: {warm, mql, sql, hot}, grade_thresholds: {c, b, a}, criteria: LeadScoringCriterion[] /* active */, event_types: {type, track, negative}[] }`. |
| `PUT` | `/admin/lead-scoring-model` | Admin | Full replace of everything above except `criteria`/`event_types`. Weights 0–100 summing to 100 (`fields["weights.*"]: ["sum_not_100"]`); full points 1–10000; 1–8 recency tiers with distinct `within_days` 1–3650 and `score` 0–100 (sorted server-side); `decay_percent` 0–100; `decay_period_days` 1–365; `0 < warm < mql < sql < hot ≤ 100`; `0 < c < b < a ≤ 100` (`422` otherwise). Audited as `settings`/`updated`; a change rescores every open Lead and clears the dashboard cache. Stored on `AppSettings` (`lead_score_*` columns; `lead_scoring_mql_threshold` is the MQL bound). |
| `GET` | `/leads/:id/score-breakdown` | every authenticated role | Recomputed live: `{ score, score_exact, band, band_style, classification, sales_ready, parts: { category, points /* raw, after decay */, full_points, score /* 0–100 */, weight, weighted, items: { id, name, field, match_value, weight, track, count, points }[] }[] /* fit, behavior, intent, recency */, marketing_score, sales_score, last_engaged_at, days_since_engaged }`. |
| `GET` | `/leads/:id/events` | `salesPipelineRoles` | The Lead's events, newest first (max 500). |
| `POST` | `/leads/:id/events` | `salesPipelineRoles` | `{ type, occurred_at?, note? }` → `201` LeadEvent (`source: "manual"`); `422` for an unknown type or `occurred_at` in the future. Rescores the Lead. |
| `DELETE` | `/leads/:id/events/:eventId` | `salesPipelineRoles` (recorder or manager-level) | Hard delete; rescores the Lead. |
| `POST` | `/open/leads/:id/events` | Open API (`X-API-Key`) | Same as the staff `POST` (`source: "api"`, idempotency key honoured): how a website/email/marketing tool sends signals. |

`GET /leads` also accepts `sort=-score` (the priority order: score, then `last_engaged_at` most recent first, then newest id) and `sort=score`.

**Workflow notification rules** (`FR-CRM-100`–`102`, `prospect` added `FR-CRM-107`, `company` added for the dormant-customer / upsell-targeting feature): Admin-configurable thresholds for the in-app "this needs attention" notifications (a Deal idle in-stage, a Quote about to expire, a Contract stuck unsigned, a Prospect gone stale, a Company gone quiet, a new Lead nobody contacted, a Deal past its close date):

```ts
type NotificationEntityType = 'deal' | 'quote' | 'contract' | 'prospect' | 'company' | 'payment_installment'
  | 'customer_product_renewal' | 'contract_expiry'
  | 'lead' | 'deal_close_date'   // added 2026-12-30
type NotificationRecipientRole = 'owner' | 'owner_and_managers'

interface NotificationRule {
  id: number
  name: string
  entity_type: NotificationEntityType   // column widened varchar(16) → varchar(32) 2026-09-15 so
                                          // 'payment_installment' (20 chars) fits
  threshold_days: number   // "deal": days since the last stage change or activity on the Deal
                             // (activities count since 2026-12-30). "quote": days until
                             // validity_date, on an open Deal.
                             // "contract": days sitting Draft/Sent without being signed.
                             // "prospect": days since updated_at with no change, while status is
                             // not yet Converted/Disqualified (added 2026-09-03, FR-CRM-107).
                             // "company": days since last_activity_at (§4's definition;
                             // company-scoped Activities only) for an active Company, null
                             // treated as always-eligible. Fires at most once per coarse stale
                             // tier (60/90/120 days, §9's upsell_opportunities tiers) so
                             // escalating into a worse tier can re-fire.
                             // "payment_installment": added 2026-09-15 (§7.5a); an unpaid
                             // installment (per §7.5a's waterfall status) whose due_date falls
                             // within threshold_days from now, covering both "coming due soon"
                             // and "already overdue" in one condition, same single-direction
                             // shape every other entity_type above uses. Since 2026-09-27 it
                             // fires once while due soon and once more when overdue.
                             // "lead": days since created_at with nothing logged on a Lead still
                             // in active work (not converted, not in a qualified/disqualified/
                             // parked status). Not for a Lead older than threshold_days + 14.
                             // "deal_close_date": days since an open Deal's expected_close_date
                             // passed, at most threshold_days + 30.
  recipient_role: NotificationRecipientRole
  is_active: boolean
  created_at: string
}

interface NotificationLogEntry {
  id: number
  rule_id: number
  entity_id: number
  context: string          // the dedupe key per entity: Deal stage ("deal"; "<stage>|<time>" when it
                           // fires again there after another activity), Prospect status
                           // ("prospect"), stale tier ("company"), "due_soon"/"overdue"
                           // ("payment_installment", since 2026-09-27), the date
                           // (renewal/contract_expiry/deal_close_date), "first"/"late" ("lead");
                           // "" for "quote"/"contract"
  notified_at: string
}
```

| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` / `POST` | `/admin/notification-rules` | Admin | List / create a `NotificationRule`. |
| `PATCH` / `DELETE` | `/admin/notification-rules/:id` | Admin | Update / delete. |
| `GET` | `/notification-log` | any authenticated | Recent rule firings for the caller's own entities (per-row ownership scoping happens inside the handler, not a role gate): powers an in-app notification feed. A row names its record: `deal_id`/`deal_title`, `prospect_id`/`prospect_name`, `company_id`/`company_name` or (rule type `lead`) `lead_id`/`lead_name`. |

**New Lead not contacted (`lead`, 2026-12-30).** The owner gets a Task (context `first`). With `owner_and_managers`, every active Sales Manager gets a `lead_uncontacted` bell notification 2 days later if there is still nothing logged (context `late`); a Lead with no active owner goes to them straight away, and its owner gets the Task once it has one.

**Seeded rules.** At startup a deployment with no rule of that type gets "Product renewal coming up", "Contract ending soon" (30 days, owner) and, since 2026-12-30, "New lead not contacted" (`lead`, 1 day, `owner_and_managers`) and "Close date passed" (`deal_close_date`, 1 day, owner), all active.

Rule owner (since 2026-09-27): a firing's Task and owner email go only to an **active** owner. A deactivated owner counts as no owner: with `owner_and_managers` the managers are still emailed and the firing is logged; with nobody at all to alert nothing is logged, so the rule fires for whoever the record is reassigned to.

### 8.9 Open API (external integrations): added 2026-09-11, widened 2026-12-02

🟢 **Required now.** A separate, machine-to-machine credential (`X-API-Key`, not the staff Bearer-JWT flow §2) for the systems this CRM feeds: the expense system, the marketing system and operations' project tracker (see [`docs/OPEN_API_USE_CASES.md`](../docs/OPEN_API_USE_CASES.md)). **[`docs/OPEN_API_GUIDE.md`](../docs/OPEN_API_GUIDE.md) is the integrator-facing manual**; this section stays the terse contract reference. There is still no Delete/Trash/Restore/bulk endpoint on any CRM record.

```ts
interface APIKey {
  id: number
  name: string             // free text, e.g. "Expense system"
  key_prefix: string       // first 14 chars of the raw key, for telling keys apart in the list UI
  owner_user_id: number    // an existing, active User this key acts AS
  is_active: boolean
  last_used_at: string | null
  revoked_at: string | null
  revoked_by: number | null
  scopes: string[] | null  // null = the legacy set (keys issued before 2026-12-02)
  created_at: string
}
```

**Two gates on every `/open` route.** (1) The key's **scopes**: `<resource>:read` for list/get, `<resource>:write` for create/update/status/convert (`403` "This API key lacks the … scope", naming every scope that would do, joined with "or"). (2) The owner's **role**, the same gate the matching staff route has: a key acts as its `owner_user_id` (`RequireAPIKey` sets the same `user_id`/`role` a Bearer-JWT request would), so a scope never grants more than that user could do in the staff app (e.g. a Production-owned key still gets `403` on Companies/Contacts/Prospects/Leads/Deals, and `/open/reports/*` other than prospect-source conversion need an Admin/Sales Manager owner). `POST /open/products` and `PATCH /open/products/:id` need an Admin owner, like the staff catalog writes (gate added 2026-12-03; before, `products:write` was the only control).

Scopes: `companies`, `contacts`, `projects`, `products`, `prospects`, `leads`, `campaigns`, `tasks`, `activities`, `customer_products`, `external_refs` (each `:read`/`:write`); `deals:read` (deals, quotes, contracts), `payments:read` (payments and installments), `payment_schedules:read` (installments only), `attachments:read`, `users:read`, `reports:read`. **Legacy set** (`scopes: null`): companies/contacts/projects/products/prospects/leads read+write and `payment_schedules:read`; exactly the pre-scope Open API. **Presets** (`expense`, `marketing`, `operations`, `legacy`) expand to the lists in `models.APIKeyScopePresets`.

| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` / `POST` | `/admin/api-keys` | Admin | List keys (never the secret or its hash) / create one. `POST` body: `{ name, owner_user_id, preset?, scopes? }`; `scopes` adds to `preset`; neither = legacy set. `422` for an unknown preset/scope. `data.key` is the **only time** the raw key is returned. |
| `GET` | `/admin/api-keys/scopes` | Admin | `{ scopes, presets }`: what can be granted. |
| `PUT` | `/admin/api-keys/:id/scopes` | Admin | Replace a key's scopes: `{ preset?, scopes? }`. Effective at once on this instance, within 30s elsewhere. |
| `POST` | `/admin/api-keys/:id/revoke` | Admin | Deactivates a key (row kept). Rejected by every `/open/*` call within 30s at the latest. |
| `GET` | `/admin/api-keys/:id/logs` | Admin | The key's `POST`/`PUT`/`PATCH`/`DELETE` history on `/open/*`. |

| Method | Path | Scope | Description |
|---|---|---|---|
| `GET` | `/open/me` | - | The key's id, name, prefix, owner, owner role and scopes. |
| `GET` | `/open/options` | - | Active option values: industries, company sizes, revenue sizes, job titles, Lead/Prospect sources, Prospect and Deal stages (board order), product categories, active tags; fixed project statuses, task priorities, campaign types, lead event types. |
| `GET` / `POST`, `GET` / `PUT :id` | `/open/companies` | companies | As staff `/companies` (§4). |
| `GET` | `/open/companies/:companyId/products` | customer_products:read | The Company's CustomerProduct links (§8.2). |
| `PATCH` | `/open/customer-products/:id` | customer_products:write | As staff `PATCH /customer-products/:id`. |
| `GET` / `POST`, `GET` / `PUT :id` | `/open/contacts` | contacts | As staff `/contacts` (§5). |
| `PUT` | `/open/contacts/:id/consent` | contacts:write | Marketing consent (below). |
| `GET` / `POST`, `GET` / `PATCH :id` | `/open/projects` | projects | As staff `/projects` (§8.3); create takes `company_id` in the body. |
| `GET` / `POST`, `GET` / `PATCH :id` | `/open/products` | products | As staff `/products` (§8.2). |
| `GET` / `POST`, `GET` / `PUT :id` | `/open/prospects` | prospects | As staff `/prospects`. |
| `PATCH` | `/open/prospects/:id/status` | prospects:write | As staff. |
| `POST` | `/open/prospects/:id/convert` | prospects:write + leads:write | As staff; consent is copied to the Lead. |
| `PUT` | `/open/prospects/:id/consent` | prospects:write | Marketing consent. |
| `GET` / `POST`, `GET` / `PUT :id` | `/open/leads` | leads | As staff `/leads` (§3). |
| `GET` | `/open/leads/scoring-model`, `/open/leads/:id/score-breakdown` | leads:read | As staff. |
| `PATCH` | `/open/leads/:id/status` | leads:write | As staff. |
| `POST` | `/open/leads/:id/events` | leads:write | Record a scoring signal (§8.8). |
| `PUT` | `/open/leads/:id/consent` | leads:write | Marketing consent. |
| `GET` | `/open/deals`, `/open/deals/:id` | deals:read | Read-only, as staff `/deals` (§7). |
| `GET` | `/open/deals/:dealId/quotes`, `/open/deals/:dealId/contracts`, `/open/quotes/:id` | deals:read | As staff. |
| `GET` | `/open/deals/:dealId/payments` | payments:read | As staff (§7.5). |
| `GET` | `/open/deals/:dealId/payment-installments` | payments:read or payment_schedules:read | As staff (§7.5a), including its `CanWrite` scoping for Sales Rep/Marketing owners. |
| `GET` / `POST` | `/open/campaigns` | campaigns | List / create. |
| `POST` | `/open/campaigns/:id/tasks` | campaigns:write + tasks:write | One Task per target. |
| `GET` | `/open/campaigns/:id/progress` | campaigns:read | As staff. |
| `GET` / `POST` | `/open/tasks` | tasks | As staff `/tasks`. |
| `PATCH` | `/open/tasks/:id`, `/open/tasks/:id/toggle` | tasks:write | As staff. |
| `GET` / `POST` | `/open/activities` | activities | As staff `/activities`. |
| `GET` | `/open/attachments` | attachments:read | As staff (requires `related_type` + `related_id`). |
| `GET` | `/open/users` | users:read | Active staff: id, name, email, role. |
| `GET` | `/open/reports/{outstanding-balance, lead-source-conversion, source-performance, projects-at-risk, stalled-deals, win-loss-reasons}` | reports:read | As staff `/reports/*` (§8.4); Admin/Sales Manager owner only. |
| `GET` | `/open/reports/prospect-source-conversion` | reports:read | Any sales-pipeline owner. |
| `GET` / `PUT` | `/open/external-refs` | external_refs | External id mappings (below). |
| `DELETE` | `/open/external-refs/:id` | external_refs:write | Removes the mapping only. |

**`updated_since`.** Every `/open` list of Companies, Contacts, Projects, Products, Prospects, Leads, Deals, Campaigns, Tasks and Activities takes `?updated_since=` (inclusive, RFC 3339 or `YYYY-MM-DD`; `422` otherwise), and each of those except Campaigns and Activities also sorts by `updated_at`.

**External refs** (`models.ExternalRef`): `{ id, system, resource_type, resource_id, external_id, api_key_id, created_at, updated_at }`. `system` is the caller's own name (`^[a-z0-9][a-z0-9_-]{0,39}$`, lowercased); `resource_type` one of company, contact, project, product, prospect, lead, deal, quote, contract, payment, task, campaign. `PUT` upserts on `(system, resource_type, resource_id)`; `409` if `external_id` already maps to another record of that type in that system; `404` if the record doesn't exist; `403` without the record type's `:read` scope. `GET` filters on all four fields and only returns types the key can read.

**Marketing consent** (on Contact, Prospect, Lead): `marketing_consent: boolean | null` (null = never recorded), `consent_updated_at`, `consent_source`, `unsubscribed_at`. Set only through `PUT …/:id/consent` with `{ marketing_consent: boolean, source?: string (≤100) }`: `unsubscribed_at` is set when false and cleared when true; the records' own `PUT` keeps the stored values. Not subject to the Lead/Prospect `CanWrite` ownership rule (an opt-out must be recordable whoever owns the record). Lists filter with `?marketing_consent=true|false|unknown`.

**Outbound webhooks** (Admin, staff JWT):

| Method | Path | Description |
|---|---|---|
| `GET` / `POST` | `/admin/webhooks` | List / create `{ name, url, events[] }` (`events` from `GET /admin/webhooks/events`, or `["*"]`). `url` must be https unless `WEBHOOK_ALLOW_PRIVATE_URLS=true` (default only in development). The response's `secret` is shown only here and on rotate. |
| `GET` | `/admin/webhooks/events` | Event names. |
| `PATCH` / `DELETE` | `/admin/webhooks/:id` | Partial update (name, url, events, is_active) / delete with its delivery history. |
| `POST` | `/admin/webhooks/:id/rotate-secret` | New secret, returned once. |
| `POST` | `/admin/webhooks/:id/test` | Queue a `webhook.ping` (`202`). |
| `GET` | `/admin/webhooks/:id/deliveries` | Paginated; `?status=pending\|delivered\|failed`, `?event=`. |
| `POST` | `/admin/webhooks/:id/deliveries/:deliveryId/redeliver` | Re-queue with fresh attempts (`202`). |

Events: `company.created/updated`, `contact.created/updated`, `prospect.created/updated/converted`, `lead.created/updated/converted`, `deal.created/updated/stage_changed/won/lost`, `contract.created/updated`, `payment.created/updated/deleted`, `project.created/updated`, `task.created/updated/completed`, `campaign.created`, `webhook.ping`; fired by staff and Open API writes alike. Delivery: `POST` of `{ id, event, occurred_at, data }` with headers `X-Webhook-Id` (same for every subscription's copy of one event), `X-Webhook-Event`, `X-Webhook-Timestamp` (unix seconds) and `X-Webhook-Signature: sha256=<hex HMAC-SHA256(secret, timestamp + "." + body)>`. A 2xx within 10s is success; otherwise retried after 1m, 5m, 15m, 1h, 3h, 6h, 12h, 24h, then `failed`. Redirects aren't followed; outside development, URLs resolving to loopback/private/link-local/CGNAT addresses are refused at connect time. Deactivating a subscription stops new events being queued; its still-pending deliveries are marked `failed` when picked up. Delivered/failed rows older than 30 days are pruned hourly (`webhooks.Prune`); pending rows never are. Deliveries are queued in `webhook_deliveries` and sent by `notifier.StartWebhookDelivery` every 5s (safe on several replicas: `FOR UPDATE SKIP LOCKED`).

Rate-limited per key: 300 requests/minute, `429 TOO_MANY_REQUESTS` past that.

---

## 9. Dashboard / reporting aggregates

`pages/index.vue` (Sales Pipeline Dashboard) currently computes every stat client-side from the full `deals`/`companies`/`contacts`/`tasks` store contents. That doesn't scale past mock-data volumes (`NFR-003` targets 2s page loads up to ~10,000 records): replace the client-side computation with one aggregate endpoint instead of shipping full record sets to the browser.

| Method | Path | Status | Description |
|---|---|---|---|
| `GET` | `/dashboard/summary` | 🟢 | Query params mirror the dashboard's filter bar exactly: `date_from`, `date_to` (or a `period` preset: `all\|month\|quarter\|year\|last6\|last12`), `business_unit`, `business_unit_item`, `channel`. Returns every stat card + chart the page renders in one response (shape below). Responses are cached server-side per exact query-param combination for up to 30s, so a write immediately followed by a refresh may briefly still show pre-write numbers: acceptable staleness for a stat-card dashboard, but worth knowing if a future test asserts read-after-write freshness here specifically. **Fixed 2026-09-10**: a malformed `date_from`/`date_to` (not a `YYYY-MM-DD` string) now `422`s instead of reaching Postgres as a raw query bound and silently degrading every figure to zero. |
| `GET` | `/dashboard/prospect-summary` | 🟢 | **Added 2026-09-03, FR-CRM-107.** Marketing's own dashboard tab: deliberately a separate endpoint/handler (`internal/handlers/dashboard_prospect.go`), not folded into the Deal-centric `Summary` above, since Prospect volume doesn't warrant that endpoint's 30s response cache. Query params: `assigned_to`, `date_from`, `date_to` (no `period` preset, no `business_unit`/`channel`; those are `Summary`'s own Deal-side filters). Response: `{ total_prospects, open_prospects, converted_count, conversion_rate, status_breakdown: [{ status, count }], source_breakdown: [{ source, total, converted, conversion_rate }] }`; `source_breakdown` reuses `ReportHandler.fetchProspectSourceConversion` directly (same cross-handler-reuse pattern `Summary` already uses for `fetchSalesCycle`). Not `RequireRoles`-gated at the route, same openness as `/dashboard/summary` itself: the frontend decides which role sees which dashboard tab. |
| `GET` | `/pipeline/overview` | 🟢 | **Added 2026-09-23, FR-CRM-123.** One-request payload for the Overview Pipeline page (built by `internal/overview`, which the weekly digest also uses; `internal/handlers/pipeline_overview.go` only parses the query). Day boundaries ("today", period dates) are in the server's local time: `TZ`, `Asia/Bangkok` in the Docker image. Gated to `salesPipelineRoles` (Admin/Sales Rep/Sales Manager/Marketing; Production 403s). Params: `date_from`/`date_to` (`YYYY-MM-DD`, both inclusive; default the last 7 days incl. today; malformed or reversed → `422`), `assigned_to` (user id or `unassigned`), `source` (Prospect/Lead `source`, Deal `channel`), `business_unit`, `tag`, `search` (record name/title or linked Company name), `card_limit` (cards returned per lane, default 30, max 100, lane `count`/`value` are always exact). Response: `{ period: { date_from, date_to, prev_date_from, prev_date_to }, summary: { new_prospects, new_leads, new_deals: { current, previous }, won: { current, previous, value, previous_value }, open_pipeline: { count, value, weighted_value } }, zones: [{ key: 'prospect'|'lead'|'deal', lanes: [{ name, kind: 'open'|'won'|'lost'|'converted'|'other', terminal, count, value, cards: [{ id, name, company_id, company_name, assigned_to, source, value, probability, lost_reason, from_prospect, stage_entered_at, created_at, stage }] }] }] }`. `previous` is the equal-length window immediately before the selected one. Lanes follow the configured stage lists (active `ProspectStage` rows + the reserved `Converted`; active `LeadStage` rows + the derived `Converted`; active `PipelineStage` rows), flagged terminal by `is_disqualified_stage` (Prospect and Lead)/`is_won_stage`/`is_lost_stage`. **Open lanes show every current record regardless of period** (longest-in-stage first); **terminal lanes show only records whose `stage_entered_at` falls inside the period** (most recent first). **Updated 2026-09-23:** a converted Lead (`converted_deal_id` set) sits in the Lead zone's own terminal `Converted` lane for the period it converted in (mirroring Prospect's `Converted` one stage earlier), instead of disappearing from the zone; its lane is derived (`CASE WHEN converted_deal_id IS NOT NULL THEN 'Converted' ELSE status END`) since conversion leaves `status` at Qualified, and conversion now always restamps `stage_entered_at` (existing converted Leads were backfilled to their Deal's `created_at`). Each zone also gets a trailing `kind: 'other'` lane (`name: ""`, never terminal, only present when non-empty) for records whose stage/status isn't one of the zone's lanes (blank, or a stage an Admin deactivated/renamed) so they stay visible instead of dropping off the board while still counting in the summary; each card's `stage` carries its raw value. `won` counts `deals.status = 'won'` with `stage_entered_at` in the window, so a renamed Won stage still counts; `weighted_value` = Σ `value × probability / 100` over open Deals. Not cached. Query shape: per zone, one grouped count/value query and one `ROW_NUMBER() OVER (PARTITION BY lane)` card query; the summary is one `COUNT(*) FILTER (...)` query per entity for current/previous plus one each for Won and open pipeline; about 13 queries per load however many stages are configured. **Updated 2026-09-24 (review accuracy):** the response adds `highlight: { stale, moved, slipped, stale_deals, stale_deal_value }`; exact counts over every open-lane record (open lanes plus `other`), not only the cards returned, so the page's highlight buttons and stale-Deals banner can't undercount a lane past `card_limit`; `stale` uses each lane's own threshold, `moved` = entered its lane inside the period and not merely created there, `slipped` = a move backward. Each open lane carries `stale_days` (its stage's `stale_days`, else 14; Lead statuses likewise from their `LeadStage`; 0 on terminal lanes). Each card carries `previous_stage` (the lane it left on its last move, "" if never moved) and `direction` (`forward`/`backward` in the zone's lane order; won/converted rank above every open lane, lost lanes have no rank, so leaving Lost or a retired stage gives ""). `summary.conversion: { prospect_to_lead, lead_to_deal, deal_to_won }` each `{ cohort, converted }`: of the records created in the period, how many have reached the next step so far (Prospect `converted_lead_id` set, Lead `converted_deal_id` set, Deal `status = won`); unlike comparing two `new_*` counts it can't exceed 100%. |

Response shape (one object covering every widget on `pages/index.vue`):

```json
{
  "data": {
    "open_pipeline_value": 4820000,
    "won_value": 1250000,
    "win_rate": 42,
    "open_deals_count": 18,
    "deals_count": 42,
    "total_deals_count": 310,
    "forecasted_revenue": 2150000,
    "avg_deal_size": 185000,
    "avg_sales_cycle_days": 34,
    "pipeline_coverage_ratio": 1.6,
    "pipeline_coverage": { "status": "below", "ratio": 1.6, "needed": 2.94, "win_rate": 34, "quarter_pipeline_value": 4800000, "quarter_won_value": 0, "remaining_target": 3000000 },
    "quarter_pipeline_value": 4800000,
    "overdue_pipeline_value": 650000,
    "overdue_pipeline_count": 3,
    "undated_pipeline_value": 120000,
    "undated_pipeline_count": 2,
    "quarterly_sales_target": 3000000,
    "annual_revenue_goal": 12000000,
    "annual_revenue_actual": 5230000,
    "annual_revenue_progress_ratio": 0.436,
    "annual_revenue_trend": [ { "label": "Jan", "actual": 820000, "goal_pace": 1000000 }, "...Jan through the current month, cumulative" ],
    "revenue_trend": [ { "label": "Mar", "value": 320000 }, "...trailing 6 months, Won revenue by won_at month" ],
    "forecast_trend": [ { "label": "Mar", "value": 410000, "overdue": 95000 }, { "label": "Apr", "value": 300000, "overdue": 0 }, "...next 6 months, open-deal value × probability by expected_close_date month; overdue Deals in the first (current) month" ],
    "stage_breakdown": [ { "stage": "Qualified", "value": 900000, "count": 4 }, "...per DealStage" ],
    "industry_breakdown": [ { "industry": "Retail", "win_rate": 55, "won_count": 6 }, "..." ],
    "team_performance": [ { "user_id": 3, "name": "...", "won_count": 5, "won_value": 620000, "win_rate": 60 }, "..." ],
    "upsell_opportunities": [
      { "tier": "tier1", "companies": [ { "id": 12, "name": "Acme Corp", "industry": "Retail", "last_activity_at": "2026-06-20T10:00:00Z" }, "..." ] },
      { "tier": "tier2", "companies": [ "..." ] },
      { "tier": "tier3", "companies": [ { "id": 44, "name": "Globex Corp", "industry": "Logistics", "last_activity_at": null }, "..." ] }
    ]
  }
}
```

**Which date each figure counts by (updated 2026-10-01).** The date window (`date_from`/`date_to`/`period`) is applied per figure: `won_value`, `avg_deal_size`, `win_rate` and the won/lost parts of `stage_breakdown`/`industry_breakdown`/`team_performance` count Deals **closed** in the window; won ones by `Deal.won_at` (when the Deal became Won), lost ones by `stage_entered_at` (when it entered the Lost lane), not Deals created in it then closed whenever. `open_pipeline_value`, `open_deals_count`, `forecasted_revenue`, `forecast_by_category`, open stages in `stage_breakdown`, and `deals_count` still count by `created_at`. `avg_deal_size` is the average value of Deals won in the window (FR-CRM-057), no longer of every Deal. `revenue_trend`/`annual_revenue_trend` bucket by `won_at` month. `deals_count` is the number of Deals matching every filter (created in the window) and `total_deals_count` every Deal: the filter bar's "Showing X of Y deals".

`quarterly_sales_target` (`FR-CRM-058`) and `annual_revenue_goal`/`annual_revenue_actual`/`annual_revenue_progress_ratio`/`annual_revenue_trend` (`FR-CRM-091`) are Admin-configurable via `PATCH /admin/settings`; see §8.6. `quarterly_sales_target`'s value resolves through §8.7's per-quarter override first (a `SalesTarget` row for the current `(year, quarter)`, if an Admin has set one) before falling back to `quarterly_sales_target(annual) / 4`; this response field always reports whichever one actually applies to the current quarter, not the raw annual figure. `annual_revenue_trend`'s `actual` is a running cumulative total through each month (not that month's own delta); `goal_pace` is a straight-line `annual_revenue_goal × months_elapsed / 12` for the same point, letting the frontend chart whether the company is ahead of or behind pace, not just infer it from today's single ratio. `revenue_trend` and `annual_revenue_trend` deliberately ignore this endpoint's own `business_unit`/`channel`/`date_from`/`date_to` filters (fixed trailing-6-months and fixed calendar-year views respectively, not filtered slices), only the top-level stat cards, `forecast_trend` (below) and `stage_breakdown`/`industry_breakdown`/`team_performance` respect them.

`pipeline_coverage` (**added 2026-12-31**, `FR-CRM-058`): `{ status, ratio, needed, win_rate, quarter_pipeline_value, quarter_won_value, remaining_target }`, is there enough in the pipeline to make this quarter's target. Company-wide: it ignores every filter, because the target is the company's. `remaining_target` = the quarter's target less what was won this quarter (`won_at`), never below 0; `ratio` = open Deals expected to close this quarter ÷ `remaining_target`; `needed` = 1 ÷ the win rate of the Deals closed in the last 12 months, or `3` with `win_rate: null` while fewer than 10 closed or none was won. `status`: `no_target` (target 0), `target_met` (nothing remains, `ratio` 0), `on_track` (`ratio >= needed`), else `below`. Use it for any on-track wording; `pipeline_coverage_ratio` follows the filters, divides by the whole target and is kept for older clients.

**Pipeline coverage and forecast by expected close date.** These figures count open Deals by `expected_close_date`, read as a server-local day (a bare `YYYY-MM-DD` as written, a timestamp by its Asia/Bangkok date, same as everywhere else), against today's server-local date. They apply `business_unit`, `business_unit_item`, `channel`, `assigned_to` and `company_tag`, but **not** the date window (`date_from`/`date_to`/`period`): they're defined by close date, and a `created_at` window would drop an older Deal that is still due this quarter. Values are unweighted Deal `value` except `forecast_trend`.
- `quarter_pipeline_value`: open Deals expected to close in the current calendar quarter (Jan–Mar, Apr–Jun, Jul–Sep, Oct–Dec), including ones earlier in the quarter that are now overdue. `pipeline_coverage_ratio = quarter_pipeline_value / quarterly_sales_target` (0 when the target is 0).
- `overdue_pipeline_value` / `overdue_pipeline_count`: open Deals whose `expected_close_date` is before today, in any quarter.
- `undated_pipeline_value` / `undated_pipeline_count`: open Deals with no `expected_close_date` (or one that isn't a readable date). They're in neither coverage nor `forecast_trend`, so the frontend can show what those leave out.
- Open Deals expected to close in a later quarter are in none of these; they still count in `open_pipeline_value`, which is unchanged.
- `forecast_trend`: 6 points, this month + 5 forward, each `{ label, value, overdue }`: `value` is open-Deal `value × probability/100` by expected close month. An open Deal whose close date has passed is still expected to close, so it goes into the **current month's** `value` and is also reported in that point's `overdue` (overdue ⊆ value; including Deals due earlier this month). `overdue` is `0` on the other 5 points. Deals beyond the 6 months or undated aren't in any point, so the points can sum to less than `forecasted_revenue`. `forecast_trend` and the coverage figures share one load of the open Deals per request.

Regression-guarded by `tests/dashboard_coverage_forecast_test.go`.

`upsell_opportunities` (dormant-customer / upsell-targeting feature): active Companies whose `last_activity_at` (§4's definition, company-scoped Activities only) is `null` or ≥60 days old, bucketed into 3 fixed tiers (`tier1`: 60-89 days, `tier2`: 90-119 days, `tier3`: 120+ days or never contacted) and capped at 10 companies per tier, most-stale first. Always returns all 3 tier objects, even when a tier's `companies` array is empty. Company-centric, not Deal-scoped, so (like `annual_revenue_trend`/`revenue_trend` above) it deliberately ignores this endpoint's `business_unit`/`channel`/`assigned_to`/`company_tag`/`date_from`/`date_to` filters.

---

## 10. Cross-cutting non-functional requirements

Carried over from `feature-spec.md` §5 where they bear directly on the API:

| ID | Requirement |
|---|---|
| NFR-001 | RBAC (§1.7) enforced server-side on every route; never rely on the frontend hiding a button. |
| NFR-003 | List/dashboard endpoints must respond within budget for ~10,000 Company/Contact/Deal rows; this is the reason §9 is one aggregate endpoint instead of the frontend fetching full tables. |
| NFR-004 | HTTPS/TLS only; passwords hashed (bcrypt/argon2); never returned in any response, including the `User` shape in §2.1. |
| NFR-007 | Audit log (§8.5) is append-only: no update/delete route. |

---

## 11. Build order recommendation

1. **Auth + Users** (§2): everything else needs a bearer token to test.
2. **Companies + Contacts** (§4–5), including import (§6.2); every other entity hangs off these (per `feature-spec.md` §8's own build-order note).
3. **Leads + Deals** (§3, §7.1), including the `/deals/:id/stage` Kanban endpoint.
4. **Activities + Tasks + Tags + Payments** (§7.2, §7.3, §7.5, §7.6): needed for the Deal/Company detail pages to be feature-complete against what's already built in the frontend.
5. **Dashboard aggregate** (§9): once Deals/Companies exist with real volume, replace the frontend's client-side computation.
6. **Everything in §8** (Quotes, Contracts, Products/Projects, Audit log): build alongside the corresponding frontend work, since none of it exists on either side yet. Start with Product Catalog + Customer-Product (§8.2), since `feature-spec.md` calls it out as the highest-value gap.

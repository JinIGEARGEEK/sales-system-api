# Open API: User Manual

A guide for external/partner integrations that work with this CRM without a staff login: create, read and update **Company**, **Contact**, **Project**, **Product**, **Prospect**, **Lead**, **Campaign**, **Task** and **Activity** records; read **Deals** with their quotes, contracts, payments and payment schedules; read reports; map your own ids to CRM records; record marketing consent; and receive **webhooks** when things change. If you're working inside this repo on the main resource API instead, see [`biz_spec/api-system-spec.md`](../biz_spec/api-system-spec.md); this document only covers the `/open/*` routes, the `/admin/api-keys` credentials that unlock them and the `/admin/webhooks` subscriptions (§8.9 there).

> **Terminology.** The CRM calls Prospects **Potential Customers**. The API keeps the original names (`/open/prospects`, `prospects:read`/`:write`, `resource_type: "prospect"`, `prospect.*` webhook events, `prospect_id`) so this document uses "Prospect" when it means those.

**Connecting a specific system?** [`OPEN_API_USE_CASES.md`](OPEN_API_USE_CASES.md) walks through the expense system, the marketing system and operations' project tracker: which key preset to issue, which endpoints and webhooks each one uses, and in what order.

This CRM is meant to be the **source of truth** for this data across our internal systems: several of them create, update, and read the same records here. Two things follow from that, both covered in detail below: every Company Create is deduped by website domain and by tax ID + branch, so the same real-world company never ends up as two rows (§12b's `409 Conflict`), and every Create across every resource supports an `Idempotency-Key` header so a retried call can't accidentally create a duplicate either (§12a).

---

## 1. How it works

- Every call is authenticated with an **API key** sent in the `X-API-Key` header, not the `Authorization: Bearer <JWT>` staff login flow used elsewhere in this API.
- A key **acts as** one specific staff user (its "owner"). Anything you create or update through the Open API is attributed to that person (`created_by`/`updated_by`), exactly as if they'd made the change themselves.
- **Each key has scopes** (§2c) that decide which endpoints it may call: `<resource>:read` for list/get, `<resource>:write` for create/update. A call outside the key's scopes is `403` ("This API key lacks the … scope"). `GET /open/me` shows a key its own scopes.
- Records you can **list, create, get and update**: Company, Contact, Project, Product, Prospect, Lead, Campaign and Task (Activities: list and create). Prospects and Leads also have status moves, and Prospects a convert-to-Lead. **Deals** are read-only, with their quotes, contracts, payments and payment schedules (§11b). There is no delete, trash, restore or bulk endpoint on any CRM record, whatever the owner's staff account could do.
- **A key can read/write every record of these types in the system, not just ones its owner created.** There's no per-key or per-owner data partition; if you issue keys to more than one external partner, each one can see and modify every other partner's records too. Plan key issuance accordingly (§2) if that matters for your integration.
- **Prospect/Lead's ownership rule (`CanWrite`) applies to create/update only, not list/get.** A key acting as a Sales Rep can only *create or update* a Prospect/Lead that's unassigned or already assigned to that same rep (a key acting as Admin or Sales Manager can write any of them), but `GET /open/prospects`, `GET /open/leads`, and their `/:id` counterparts return every Prospect/Lead in the system regardless of who it's assigned to, for every key, the same "no per-row ownership filter on reads" behavior the staff app's own `/prospects`/`/leads` List and Get already have. Pick your key's `owner_user_id` (§2) with the write-side restriction in mind; it doesn't limit what that key can read.
- **The owner's role gates whole resources, on top of scopes.** A scope never lets a key do more than its owner could in the staff app. A key whose owner is a **Production** user gets `403` on Companies, Contacts, Prospects, Leads and Deals (with their quotes, payments and schedules), the same as that user in the staff app; Projects, Products, Tasks and Activities stay open. Most reports need an Admin or Sales Manager owner (§11f). Admin, Sales Manager, Sales Rep and Marketing owners can reach every other resource here.
- **`assigned_to` must name an active Admin, Sales Manager, Sales Rep or Marketing user** (`422` on `assigned_to` otherwise; Production and deactivated users can't own records). On update this is only checked when the value changes.
- Only an **Admin** can issue or revoke keys (§2 below). If you're an external integrator, get your key from whoever administers this CRM for your organization; you cannot self-serve one.

## 2. Getting a key (Admin only)

Only an Admin can issue a key; if you're an external integrator, ask whoever administers this CRM for your organization to create one for you and hand you the raw key out of band (Slack DM, a password manager share, etc.). There's no self-serve signup.

### 2a. Via the CRM UI (recommended)

The `sales-system` frontend has a dedicated screen for this:

1. Log in as an Admin.
2. Open the sidebar's **Settings** group → **API Keys** (`/admin/api-keys`).
3. Click **Add key**, fill in a **Name** (anything descriptive, e.g. "Acme Marketing Sync") and pick an **Acts as** owner from the dropdown, only active staff accounts are selectable, and this is the identity every one of this key's calls will be attributed to (`created_by`/`updated_by`).
4. Submit. A **"reveal" dialog pops up showing the raw key exactly once**, with a copy-to-clipboard button: copy it into your secrets manager *before* clicking Done. The dialog can't be dismissed by clicking outside it, only by the Done button, so you don't accidentally close it before copying.
5. The key now shows up in the table (Name / Key prefix / Acts As / Status / Last Used / Created), with a **Revoke** action per row.

### 2b. Via the API directly

Equivalent to the UI flow above, for scripting or if you don't have frontend access:

```
POST /api/v1/admin/api-keys
Authorization: Bearer <admin's JWT>
Content-Type: application/json

{
  "name": "Acme Marketing Sync",
  "owner_user_id": 7
}
```

`owner_user_id` must be an existing, active staff user: the identity this key will act as on every Open API call. Add `"preset"` and/or `"scopes"` to choose what the key may do (§2c); with neither, the key gets the legacy scope set.

```json
{ "name": "Expense system", "owner_user_id": 7, "preset": "expense" }
```

```json
{
  "data": {
    "api_key": {
      "id": 3,
      "name": "Acme Marketing Sync",
      "key_prefix": "sk_live_9f2a1c",
      "owner_user_id": 7,
      "is_active": true,
      "last_used_at": null,
      "revoked_at": null,
      "revoked_by": null,
      "created_at": "2026-09-11T09:00:00Z"
    },
    "key": "sk_live_<REDACTED-64-HEX-CHARS-SHOWN-ONLY-ONCE-HERE>"
  }
}
```

> **`key` is shown exactly once, right here.** Only its hash is stored; there is no "forgot my key" recovery. Save it in your secrets manager immediately; if it's lost, revoke it and issue a new one.

**List keys** (metadata only: the raw key is never returned again):

```
GET /api/v1/admin/api-keys
Authorization: Bearer <admin's JWT>
```

**Revoke a key** (immediate on the server that handles the revoke; any other API server keeps the key cached for up to 30 seconds, so allow 30 s before relying on it being refused: the same applies to scope changes and owner deactivation):

```
POST /api/v1/admin/api-keys/3/revoke
Authorization: Bearer <admin's JWT>
```

Revoking sets `is_active: false` and records `revoked_at`/`revoked_by`: the row (and its history) is kept, not deleted. Same effect as clicking **Revoke** on that key's row in the UI table.

**See a key's write history** (Admin only, who/what changed via this specific key, distinct from `/audit-log`'s per-*owner* view since one owner can hold several keys):

```
GET /api/v1/admin/api-keys/3/logs
Authorization: Bearer <admin's JWT>
```

Returns a paginated list of this key's `POST`/`PUT`/`PATCH`/`DELETE` calls against every `/open/*` resource: method, path, resource type/id, status code, timestamp. Read-only (`GET`) calls aren't logged.

### 2c. Scopes and presets

A key's `scopes` list decides which endpoints it may call. Give each system its own key with only what it needs.

| Scope | Unlocks |
|---|---|
| `companies:read` / `:write` | `/open/companies` list, get / create, update |
| `contacts:read` / `:write` | `/open/contacts` (write includes `/consent`) |
| `projects:read` / `:write` | `/open/projects` |
| `products:read` / `:write` | `/open/products`: writes also need an **Admin** owner, as in the staff app |
| `prospects:read` / `:write` | `/open/prospects` (write includes `/status`, `/convert`, `/consent`) |
| `leads:read` / `:write` | `/open/leads` (read includes score breakdown and scoring model; write includes `/status`, `/events`, `/consent`) |
| `deals:read` | `/open/deals`, their `/quotes` and `/contracts`, `/open/quotes/:id` |
| `payments:read` | `/open/deals/:dealId/payments` and `/payment-installments` |
| `payment_schedules:read` | `/open/deals/:dealId/payment-installments` only |
| `campaigns:read` / `:write` | `/open/campaigns` |
| `tasks:read` / `:write` | `/open/tasks` |
| `activities:read` / `:write` | `/open/activities` |
| `attachments:read` | `/open/attachments` |
| `customer_products:read` / `:write` | `/open/companies/:companyId/products` / `PATCH /open/customer-products/:id` |
| `users:read` | `/open/users` |
| `reports:read` | `/open/reports/*` |
| `external_refs:read` / `:write` | `/open/external-refs` |

**Presets** fill in a starting list; `scopes` sent alongside are added to it.

| Preset | For | Scopes |
|---|---|---|
| `expense` | Expense system | companies, contacts, projects, products, deals, payments, payment schedules (all read); users, reports, external refs |
| `marketing` | Marketing system | companies, contacts, prospects, leads, campaigns (read + write); products, users, reports (read); external refs |
| `operations` | Operations project tracker | companies, contacts, products, deals, payment schedules, attachments (read); projects, tasks, activities, customer products (read + write); users, reports, external refs |
| `legacy` | Keys issued before scopes existed | companies, contacts, projects, products, prospects, leads (read + write); payment schedules |

A key issued before scopes existed (stored `scopes: null`) keeps the **legacy** set, so it behaves exactly as before and gains none of the newer endpoints until an Admin changes its scopes.

`GET /api/v1/admin/api-keys/scopes` lists every scope and preset. To change a key's scopes (takes effect within 30s):

```
PUT /api/v1/admin/api-keys/3/scopes
Authorization: Bearer <admin's JWT>
Content-Type: application/json

{ "preset": "marketing", "scopes": ["tasks:write"] }
```

The body replaces the key's whole list. An unknown preset or scope is `422`.

## 3. Authenticating your requests

Send your key on every Open API call:

```
X-API-Key: sk_live_<REDACTED-64-HEX-CHARS-SHOWN-ONLY-ONCE-HERE>
```

| Situation | Response |
|---|---|
| Header missing | `401 Unauthorized`: `{"error":{"code":"UNAUTHORIZED","message":"Missing X-API-Key header"}}` |
| Key unknown, malformed, or revoked | `401 Unauthorized`: `{"error":{"code":"UNAUTHORIZED","message":"Invalid API key"}}` |
| Owner account since deactivated | Same as above: a key stops working once its owner is deactivated (within 30 s, like a revoke) |
| The key couldn't be checked (our database is unreachable) | `503 Service Unavailable`: `{"error":{"code":"SERVICE_UNAVAILABLE", ...}}`. Your key may be fine: retry later. Doesn't count as a refused key. |
| Too many refused keys from your IP | `429 Too Many Requests` with `Retry-After`, after 20 refused keys (`401`) from one IP in 10 minutes, every `/open` request from it gets `429` until the window ends, without its key being checked. Missing headers and a valid key's own errors don't count. |
| Valid key, endpoint outside its scopes | `403 Forbidden`: `{"error":{"code":"FORBIDDEN","message":"This API key lacks the deals:read scope"}}`. Where either of two scopes works, both are named: "lacks the payments:read or payment_schedules:read scope". |

Check what a key can do with `GET /api/v1/open/me`: it returns the key's `api_key_id`, `name`, `key_prefix`, `owner_user_id`, `owner_role` and `scopes`.

## 4. Rate limits

**300 requests/minute per key.** Past that, every endpoint returns:

```
429 Too Many Requests
{"error":{"code":"TOO_MANY_REQUESTS","message":"Too many requests; try again shortly"}}
```

The limit is per-key (keyed on the authenticated key's own id, not the raw header text), not per source IP: safe to call from a shared egress IP (a server, a serverless function pool, etc.) without one integration's traffic capping another's. Authentication is checked *before* the rate limit, so an invalid/unknown key is always rejected with `401` rather than ever counting against (or being limited by) anyone's `300`/minute budget.

**Registry lookups** (`GET /open/companies/registry-lookup`, §6) have a tighter limit of their own: **30/minute per key owner**, shared with that user's lookups in the staff app. Past it you get the same `429 TOO_MANY_REQUESTS`. A separate `429 REGISTRY_BUSY` with `Retry-After: 5` means the government registry's queue is full for everyone; wait and retry.

## 5. Discovering valid option values

`size`, `revenue_size`, and `role_title` (§6/§7 below) must each match one of this account's admin-configured active options, and since those are tuned per-deployment, don't hardcode the seeded defaults shown later in this doc as if they were fixed. Rather than asking an Admin out of band every time the list changes, read them straight from the API:

```
GET /api/v1/open/options
X-API-Key: sk_live_...
```

```json
{
  "data": {
    "industries": ["Education", "Finance", "Healthcare", "Manufacturing", "Retail", "Technology"],
    "sizes": ["1-10", "11-50", "51-200", "201-500", "501-1000", "1000+"],
    "revenue_sizes": ["< 1M THB", "1M - 5M THB", "5M - 20M THB", "20M - 100M THB", "100M+ THB"],
    "job_titles": ["CEO", "Director", "Manager", "Owner", "Staff", "Other"],
    "lead_sources": ["Event", "Other", "Referral", "Website"],
    "prospect_sources": ["Event", "Other", "Referral", "Website"],
    "prospect_stages": ["New", "Engaging", "Nurturing", "Disqualified", "Converted"],
    "pipeline_stages": ["Lead", "Qualified", "Proposal Sent", "Negotiation", "Won", "Lost"],
    "product_categories": ["Hardware", "Service", "Software"],
    "tags": ["renewal", "vip"],
    "project_statuses": ["Not Started", "In Progress", "On Hold", "Completed", "Cancelled"],
    "task_priorities": ["low", "medium", "high"],
    "campaign_types": ["win_back", "upsell", "cross_sell", "renewal", "re_engagement", "lead_nurturing", "promotion", "event_follow_up"],
    "lead_event_types": ["case_study_download", "competitor_comparison_view", "contact_sales", "..."]
  }
}
```

The example values are illustrative; read your own deployment's lists. Stages come in board order, the other configurable lists alphabetically.

`industries` is shown for reference only: `industry` is free text (§6) and any value is still accepted, auto-registering itself as a new option if it isn't one of these already. `sizes`/`revenue_sizes`/`job_titles`, `lead_sources` (Lead `source`), `prospect_sources`/`prospect_stages` (Prospect `source`/`status`; `prospect_sources` is the same list as `lead_sources`) and `product_categories` are strictly enforced: a Create/Update with a value not in the list is rejected (§13's `422`). `pipeline_stages` are the Deal stages, `tags` the active shared tags.

## 6. Companies

### `GET /api/v1/open/companies`: List

Supports the same filters as the staff-facing list: `status`, `tag`, `industry`, `search` (matches name, website or tax ID), `tax_id`, `branch_code`, `updated_since`, `stale_days`, `has_won_deal`, `sort` (`created_at`/`updated_at`/`name`/`industry`, prefix `-` for descending), `page`, `per_page`. `status`, `tag`, and `industry` all match case-insensitively (`?status=ACTIVE` and `?status=active` behave identically).

`tax_id` and `branch_code` are **exact** matches, so `?tax_id=010555555555` does not match `0105555555555`. Spaces and dashes don't matter: tax IDs are stored without them, and `?tax_id=` drops them the same way, so `0-1055-55555-55-5` and `0105555555555` find the same Company. Use them together to find one branch of a company:

```
GET /api/v1/open/companies?tax_id=0105555555555&branch_code=00000
X-API-Key: sk_live_...
```

`tax_id` alone returns every branch registered under that tax ID. An empty `data` array means no Company has it yet. A `tax_id` made only of spaces or dashes (`?tax_id=-`) matches nothing rather than being ignored, so a missing value on your side can't return an unrelated Company. Leave the parameter out entirely to list without this filter.

**Syncing only what changed.** `updated_since` (inclusive; an RFC 3339 timestamp such as `2026-09-27T00:00:00Z`, or a `YYYY-MM-DD` date, read as midnight UTC) returns only Companies created or edited at or after that time. Combine it with `sort=updated_at` and page through the results:

```
GET /api/v1/open/companies?updated_since=2026-09-26T00:00:00Z&sort=updated_at&per_page=100
X-API-Key: sk_live_...
```

Save the time you started the run, not the time it finished, and use that as the next run's `updated_since`, so an edit made during the run is picked up next time. A value that isn't a valid timestamp or date returns `422`. Soft-deleted Companies aren't returned, so a deletion doesn't show up in this feed.

```
GET /api/v1/open/companies?search=acme&status=active
X-API-Key: sk_live_...
```

```json
{
  "data": [
    {
      "id": 42,
      "name": "Acme Corp",
      "industry": "Retail",
      "size": "51-200",
      "revenue_size": "1M - 5M THB",
      "website": "https://acme.example.com",
      "tags": ["vip"],
      "notes": "",
      "status": "active",
      "legal_name": null,
      "address": null,
      "tax_id": "0105555555555",
      "branch_code": "00000",
      "postal_code": "10110",
      "created_at": "2026-08-01T10:00:00Z",
      "updated_at": "2026-08-01T10:00:00Z",
      "created_by": 7,
      "updated_by": 7,
      "last_activity_at": "2026-09-01T12:00:00Z"
    }
  ],
  "page": 1, "per_page": 20, "total": 1, "total_page": 1, "next": null, "prev": null
}
```

### `POST /api/v1/open/companies`: Create

```
POST /api/v1/open/companies
X-API-Key: sk_live_...
Content-Type: application/json

{
  "name": "Acme Corp",
  "industry": "Retail",
  "size": "51-200",
  "revenue_size": "1M - 5M THB",
  "website": "https://acme.example.com",
  "tags": ["vip"],
  "notes": "Introduced via trade show",
  "status": "active"
}
```

Every field below is a **JSON string** unless noted otherwise: `tags` is an array of strings, and `legal_name`/`address`/`tax_id`/`branch_code`/`postal_code` additionally accept explicit `null`. Sending the wrong JSON type (a number for `revenue_size`, an object for `tags`, etc.) fails to parse at all and returns `400 Bad Request`; see [§13](#13-error-reference), not the `422` used for a missing/invalid value.

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | ✅ | |
| `industry` | string | | Free text, matched case-insensitively on `?industry=`: a new value (in any casing) is auto-registered rather than rejected. See §5 for the current list. |
| `website` | string | | A lenient domain/URL check, "not a website", empty text, or similar obvious garbage is rejected (`422`); real-world quirky-but-valid domains are not. **Deduped**: Create/Update reject (`409 Conflict`) a website whose domain already belongs to a different Company; see §12. |
| `tags` | string[] | | e.g. `["vip", "renewed"]`. Normalized on write (trimmed, lowercased, de-duplicated) and matched case-insensitively on `?tag=`: sending `"VIP"` and `"vip"` on different calls results in one stored tag, not two. |
| `size` | string | | Must exactly match one of this account's active company-size options; see §5 for the current list. |
| `revenue_size` | string | | Same rule as `size`; see §5. **Common mistake:** sending a number (e.g. `3`) or a bare numeric string instead of one of the label strings §5 returns; that's a type/value mismatch, not a valid shorthand. |
| `notes` | string | | |
| `status` | string | | `"active"` or `"archived"`, matched/stored case-insensitively (`"Active"` is accepted and normalized to `"active"`); defaults to `active`. |
| `legal_name`, `address`, `tax_id` | string \| null | | Printed on Quote and Contract PDFs if present. `tax_id` is saved with spaces and dashes removed (`"0-1055-55555-55-5"` is stored as `"0105555555555"`); a value with nothing left is stored as `null`. There's no other format check. **Deduped** together with `branch_code` (§12b). |
| `branch_code` | string \| null | | Branch number: exactly 5 digits, e.g. `"00000"` = head office. Send it as a string: a JSON number loses the leading zeros and is rejected with `400`. Surrounding spaces are trimmed, and `""` is stored as `null`. |
| `postal_code` | string \| null | | Exactly 5 digits, kept separate from `address`. Same string, trimming and blank rules as `branch_code`. |

`201 Created` returns the new Company (same shape as List's rows, minus `last_activity_at`). `422 Unprocessable Entity` for a missing `name`, an invalid `website`, a `branch_code`/`postal_code` that isn't 5 digits, or a `size`/`revenue_size`/`status` that doesn't match an active option/allowed value. `409 Conflict` if the website's domain, or the `tax_id` + `branch_code` pair, already belongs to a different Company (§12b). `400 Bad Request` for a field sent as the wrong JSON type; see [§13](#13-error-reference).

### `GET /api/v1/open/companies/:id`, Get

```
GET /api/v1/open/companies/42
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted: the Open API can't restore it; ask an Admin).

### `PUT /api/v1/open/companies/:id`, Update

Same body shape and validation as Create (`name` is required here too: an update can't blank it out). **Almost every field is replaced outright: an omitted field is cleared, not left unchanged.** There are two exceptions:

- `status`: omit it (or send `""`) and the existing status is kept, since an empty string is never a valid status to set.
- `branch_code` and `postal_code`: omit the key and the saved value is kept. Send `null` or `""` to clear it. These fields are newer than the other clients that update Companies (including the staff web app's edit form), so leaving them out must not wipe values another system set.

Everything else (`name`, `industry`, `size`, `revenue_size`, `website`, `tags`, `notes`, `legal_name`, `address`, `tax_id`) follows the general rule. To change only some fields, `GET` the Company first and send every other field back with its current value. Changing `website` to a domain, or `tax_id`/`branch_code` to a pair, already used by a *different* Company gets the same `409 Conflict` Create does (§12b). Resending the Company's own current values is always fine.

```
PUT /api/v1/open/companies/42
X-API-Key: sk_live_...
Content-Type: application/json

{
  "name": "Acme Corp",
  "industry": "Retail",
  "size": "51-200",
  "revenue_size": "1M - 5M THB",
  "website": "https://acme.example.com",
  "tags": ["vip", "renewed"],
  "notes": "Renewed for 2027",
  "status": "active"
}
```

### `GET /api/v1/open/companies/registry-lookup`: Look up the official registry

Looks a Thai juristic person up in the Department of Business Development's open data registry by its **13-digit tax ID**, and tells you whether it's already in the CRM. Use it before `POST /open/companies` to fill the company from official data and to avoid a `409` duplicate. Nothing is saved. Needs `companies:read`.

```
GET /api/v1/open/companies/registry-lookup?tax_id=0107544000108
X-API-Key: sk_live_...
```

```json
{
  "data": {
    "source": "dbd",
    "juristic_id": "0107544000108",
    "name_th": "บริษัท ปตท. จำกัด (มหาชน)",
    "name_en": "PTT PUBLIC COMPANY LIMITED",
    "juristic_type": "บริษัทมหาชนจำกัด",
    "status": "ยังดำเนินกิจการอยู่",
    "operating": true,
    "registered_on": "2001-10-01",
    "registered_capital": 28324335850,
    "paid_up_capital": 28324335850,
    "branch_name": "สำนักงานใหญ่",
    "head_office": true,
    "objective_code": "71209", "objective_th": "...", "objective_en": "...",
    "address": "555 ถนนวิภาวดีรังสิต แขวงจตุจักร เขตจตุจักร กรุงเทพมหานคร",
    "sub_district": "จตุจักร", "district": "เขตจตุจักร", "province": "กรุงเทพมหานคร",
    "checked_at": "2026-12-03T02:00:00Z",
    "existing_companies": [
      { "id": 42, "name": "PTT", "branch_code": "00000", "status": "active" }
    ]
  }
}
```

- `existing_companies` lists every Company already in the CRM with this tax ID (any branch, head office first); `[]` when it's new. If the branch you want is there, use its `id` instead of creating.
- To create: `POST /open/companies` with `name` (from `name_th` or `name_en`), `tax_id`, `branch_code: "00000"` for the head office, and `address`. The registry gives **no postcode**.
- `operating: false` means the company has stopped trading (dissolved, deregistered, etc.). Check before you create a customer from it.
- By tax ID only: the registry has no name search, and no directors or contact people. Create Contacts from your own data (`POST /open/contacts`).
- `422` if `tax_id` isn't 13 digits with a valid check digit; `404 REGISTRY_NOT_FOUND` if no juristic person has it; `503 REGISTRY_UNAVAILABLE` if the registry can't be reached; `429` (§4). Answers are cached for 24 h per tax ID.

## 7. Contacts

### `GET /api/v1/open/contacts`: List

Filters: `company_id`, `status`, `tag`, `search` (name/email), `sort` (`created_at`/`name`/`email`/`company_name`), `page`, `per_page`. `status` and `tag` match case-insensitively, same as Companies.

```
GET /api/v1/open/contacts?company_id=42
X-API-Key: sk_live_...
```

```json
{
  "data": [
    {
      "id": 101,
      "company_id": 42,
      "name": "Jane Doe",
      "email": "jane@acme.example.com",
      "phone": "+66-2-000-0000",
      "role_title": "Purchasing Manager",
      "tags": [],
      "status": "active",
      "is_primary": true,
      "created_at": "2026-08-01T10:05:00Z",
      "updated_at": "2026-08-01T10:05:00Z",
      "created_by": 7,
      "updated_by": 7
    }
  ],
  "page": 1, "per_page": 20, "total": 1, "total_page": 1, "next": null, "prev": null
}
```

### `POST /api/v1/open/contacts`: Create

```
POST /api/v1/open/contacts
X-API-Key: sk_live_...
Content-Type: application/json

{
  "company_id": 42,
  "name": "Jane Doe",
  "email": "jane@acme.example.com",
  "phone": "+66-2-000-0000",
  "role_title": "Purchasing Manager",
  "is_primary": true
}
```

Every field is a **JSON string** except `company_id` (integer), `tags` (array of strings), and `is_primary` (boolean); see [§6's note on wrong-type requests](#6-companies).

| Field | Type | Required | Notes |
|---|---|---|---|
| `company_id` | integer | ✅ | Must reference an existing Company's numeric `id`, not a string, not the company name. An id that names no Company is `422` (`fields.company_id: ["not_found"]`). |
| `name` | string | ✅ | |
| `email` | string | | A lenient email-format check (`someone@somewhere.tld`): empty is fine, garbage is rejected (`422`). |
| `phone` | string | | A lenient check: digits, spaces, `+`, `-`, `(`, `)`, 6-20 chars; empty is fine. |
| `tags` | string[] | | Normalized/matched the same way as Company tags (§6). |
| `role_title` | string | | Must exactly match one of this account's active job-title options; see §5 for the current list. |
| `status` | string | | `"active"` or `"archived"`, matched/stored case-insensitively; defaults to `active`. |
| `is_primary` | boolean | | `true`/`false` JSON boolean. At most one Contact per Company can be primary: setting this on one automatically un-sets it on any other Contact of the same Company. |

`201 Created` on success. `422` if `company_id`/`name` is missing, `company_id` names no Company, `email`/`phone` isn't a valid format, or `role_title`/`status` doesn't match an active option/allowed value. `409 Conflict` if another Contact (in any Company) has the same email or phone; resend with `?allow_duplicate=true` to create it anyway (§12c). `400 Bad Request` for a field sent as the wrong JSON type (a string for `company_id`, a number for `is_primary`, etc.).

### `GET /api/v1/open/contacts/:id`, Get

```
GET /api/v1/open/contacts/101
X-API-Key: sk_live_...
```

### `PUT /api/v1/open/contacts/:id`, Update

Same body shape and validation as Create (`name` is required here too), with the same general rule as Company Update (an omitted field is cleared, not preserved) and **two exceptions** worth calling out explicitly:

- `company_id`: omit it (or send `0`) and the Contact keeps its current Company; it cannot be blanked out this way. A *changed* `company_id` must name an existing Company (`422`); resending the current one always works.
- `status`: same as Company: omit it (or send `""`) and the current status is kept.

Everything else, including **`is_primary`, is a true full replace**; this is the field most likely to bite you: omitting it (or sending `false`) on an update to an already-primary Contact will un-set `is_primary`, since the field has no "leave unchanged" default. Always send the Contact's current `is_primary` value explicitly if you're not deliberately changing it.

Update has no duplicate email/phone check; that runs on Create only.

```
PUT /api/v1/open/contacts/101
X-API-Key: sk_live_...
Content-Type: application/json

{
  "company_id": 42,
  "name": "Jane Doe",
  "email": "jane.doe@acme.example.com",
  "phone": "+66-2-000-0000",
  "role_title": "Purchasing Manager",
  "is_primary": true
}
```

## 8. Projects

A Project belongs to a Company: unlike the staff app's own nested `POST /companies/:companyId/projects`, the Open API's Create takes `company_id` in the body instead of the path, since there's no company-scoped route segment here.

### `GET /api/v1/open/projects`: List

Filters: `status`, `company_id` (exact match), `sort` (`created_at`/`name`/`target_end_date`, prefix `-` for descending), `page`, `per_page`.

```
GET /api/v1/open/projects?company_id=42
X-API-Key: sk_live_...
```

```json
{
  "data": [
    {
      "id": 7,
      "company_id": 42,
      "company_name": "Acme Corp",
      "deal_id": null,
      "name": "Website Revamp",
      "status": "Not Started",
      "start_date": "2026-09-01T00:00:00Z",
      "target_end_date": null,
      "expected_proposal_date": null,
      "expected_start_date": null,
      "production_reference": null,
      "notes": "",
      "completion_note": "",
      "completion_files": [],
      "completion_file_url": null,
      "completion_file_name": null,
      "completed_at": null,
      "completed_by": null,
      "created_at": "2026-09-01T10:00:00Z",
      "updated_at": "2026-09-01T10:00:00Z",
      "created_by": 7,
      "updated_by": 7
    }
  ],
  "page": 1, "per_page": 20, "total": 1, "total_page": 1, "next": null, "prev": null
}
```

### `POST /api/v1/open/projects`: Create

```
POST /api/v1/open/projects
X-API-Key: sk_live_...
Content-Type: application/json

{
  "company_id": 42,
  "name": "Website Revamp",
  "status": "Not Started",
  "notes": "Kicked off after Deal #19 closed"
}
```

| Field | Type | Required | Notes |
|---|---|---|---|
| `company_id` | integer | ✅ | Must reference an existing Company's numeric `id`. |
| `name` | string | ✅ | |
| `deal_id` | integer \| null | | Optional link back to the Deal this Project came from. |
| `status` | string | | One of `Not Started`, `In Progress`, `On Hold`, `Cancelled`. Defaults to `Not Started` when omitted. `Completed` is `422` (see "Completed projects" below). |
| `start_date` | string (RFC3339) | | Defaults to the current time when omitted. |
| `target_end_date`, `expected_proposal_date`, `expected_start_date` | string (RFC3339) \| null | | |
| `production_reference` | string \| null | | |
| `notes` | string | | |

`201 Created` on success. `404 Not Found` if `company_id` doesn't reference an existing Company. `422 Unprocessable Entity` if `company_id` or `name` is missing. `400 Bad Request` for a field sent as the wrong JSON type.

### `GET /api/v1/open/projects/:id`, Get

```
GET /api/v1/open/projects/7
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted).

### `PATCH /api/v1/open/projects/:id`, Update

Unlike Company/Contact's full-replace `PUT`, this is a **partial update**, only the fields you include in the body are changed; anything omitted is left as-is. `company_id` cannot be changed via Update.

```
PATCH /api/v1/open/projects/7
X-API-Key: sk_live_...
Content-Type: application/json

{ "status": "In Progress" }
```

`200 OK` on success. `404 Not Found` if the id doesn't exist. Setting `status` to `Completed` is `422` (`fields.status: ["requires_completion_evidence"]`).

### Completed projects

A project becomes `Completed` only when a staff user closes the job in the CRM, with a closing note and up to 5 evidence files (signed delivery document, handover photos). The Open API can't close a job, but it reads the result on every project:

| Field | Type | Notes |
|---|---|---|
| `completion_note` | string | The closing note. |
| `completion_files` | array of `{url, name}` | The evidence files, in upload order (0 to 5). |
| `completion_file_url`, `completion_file_name` | string \| null | The first evidence file, kept for integrations written before several were allowed. Prefer `completion_files`. |
| `completed_at`, `completed_by` | string (RFC3339) \| null, integer \| null | When and by which user. Cleared when the project is reopened; the note and files stay. |

File `url`s are CRM download links that need a signed-in staff session, not an API key.

## 9. Products

Products form a flat catalog, not scoped to any Company (the Company↔Product link, `CustomerProduct`, isn't exposed on the Open API).

### `GET /api/v1/open/products`: List

Filters: `category`, `search` (matches name, substring), `sort` (`created_at`/`name`), `page`, `per_page`.

```
GET /api/v1/open/products?category=Software
X-API-Key: sk_live_...
```

```json
{
  "data": [
    {
      "id": 3,
      "name": "CRM Pro License",
      "category": "Software",
      "description": "Annual seat license",
      "price": 12000,
      "is_active": true,
      "created_at": "2026-08-01T10:00:00Z",
      "updated_at": "2026-08-01T10:00:00Z",
      "created_by": 7,
      "updated_by": 7
    }
  ],
  "page": 1, "per_page": 20, "total": 1, "total_page": 1, "next": null, "prev": null
}
```

### `POST /api/v1/open/products`: Create

```
POST /api/v1/open/products
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "CRM Pro License", "category": "Software", "price": 12000 }
```

The key's owner must be an **Admin** (`403` otherwise), as for catalog changes in the staff app.

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | ✅ | |
| `category` | string | ✅ | Must exactly match one of this account's active product-category options. |
| `description` | string | | |
| `price` | number | | |
| `is_active` | boolean | | Defaults to `true` when omitted. |

`201 Created` on success. `422 Unprocessable Entity` if `name` is missing or `category` isn't an active option. `400 Bad Request` for a field sent as the wrong JSON type.

### `GET /api/v1/open/products/:id`, Get

```
GET /api/v1/open/products/3
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted).

### `PATCH /api/v1/open/products/:id`, Update

**Full replace of the catalog entry's own fields** (not a partial update like Project's above): resend `name`/`category`/`description`/`price`/`is_active` even for fields you aren't changing. Deactivating a Product (the "remove from catalog" action) is just `is_active: false` here; there's no separate deactivate endpoint on the Open API.

```
PATCH /api/v1/open/products/3
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "CRM Pro License", "category": "Software", "price": 15000, "is_active": true }
```

`200 OK` on success. `403` unless the key's owner is an Admin. `404 Not Found` if the id doesn't exist. `422 Unprocessable Entity` if `name` is missing or `category` isn't an active option.

## 10. Prospects

The pre-Lead marketing funnel entity, not necessarily linked to a Company yet.

### `GET /api/v1/open/prospects`: List

Filters: `status`, `source`, `assigned_to` (user id, or `"unassigned"`), `company_id`, `search` (name/email/company name), `exclude_converted` (`"true"` to hide already-converted Prospects), `sort` (`created_at`/`name`), `page`, `per_page`.

```
GET /api/v1/open/prospects?status=New
X-API-Key: sk_live_...
```

```json
{
  "data": [
    {
      "id": 55,
      "name": "Riley Chen",
      "company_id": null,
      "email": "riley@example.com",
      "phone": "",
      "source": "Social Media",
      "status": "New",
      "notes": "",
      "assigned_to": null,
      "tags": [],
      "converted_lead_id": null,
      "business_unit": null,
      "business_unit_item": null,
      "created_at": "2026-09-01T10:00:00Z",
      "updated_at": "2026-09-01T10:00:00Z",
      "created_by": 7,
      "updated_by": 7
    }
  ],
  "page": 1, "per_page": 20, "total": 1, "total_page": 1, "next": null, "prev": null
}
```

### `POST /api/v1/open/prospects`: Create

```
POST /api/v1/open/prospects
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "Riley Chen", "email": "riley@example.com", "source": "Social Media" }
```

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | ✅ | |
| `company_id` | integer \| null | | Existing Company to link, if known. |
| `email` | string | | Lenient format check; empty is fine, garbage is rejected (`422`). |
| `phone` | string | | |
| `source` | string | | Must exactly match one of this account's active sources: `prospect_sources` in `GET /open/options` (§5), the same list as `lead_sources`. |
| `status` | string | | Must be an active Prospect stage. Defaults to `New` when omitted. **`"Converted"` can never be set directly**; that's system-managed via the staff app's Convert action, which isn't exposed on the Open API. |
| `notes` | string | | |
| `assigned_to` | integer \| null | | See §1's ownership note: a key acting as a Sales Rep can only assign to themselves. |
| `tags` | string[] | | |
| `business_unit` | string \| null | | `"Project"` or `"Product"`. |
| `business_unit_item` | string \| null | | |
| `utm_source`, `utm_medium`, `utm_campaign`, `utm_content`, `utm_term`, `click_id` | string | | The tags in the address the visitor arrived on, each at most 255 characters. Send them as they are: a `utm_campaign` that belongs to an ad campaign, or to a tracked link of a social post (`post-<number>`), links the record to it. See "Website forms" below. |

`201 Created` on success. `422 Unprocessable Entity` for a missing `name`, an invalid `email`, a `source`/`status`/`business_unit` that isn't valid, an `assigned_to` that isn't an active sales-role user (§1), or an attempt to set `status: "Converted"` directly. `403 Forbidden` if `assigned_to` names someone other than the key's own owner while acting as a Sales Rep or Marketing user. `409 Conflict` if another Prospect has the same email or phone, unless `?allow_duplicate=true` (§12c).

**Website forms.** Marketing shares links that look like `https://your-site.com/contact?utm_source=instagram&utm_medium=social&utm_campaign=post-42`. The CRM can only tell which post or ad brought someone in if your form passes those tags on. Read them when the page opens (a visitor may browse before filling the form, so keep them, for example in `sessionStorage`), then send them with the Prospect or Lead from your server:

```json
{
  "name": "Riley Chen", "email": "riley@example.com", "source": "Website",
  "utm_source": "instagram", "utm_medium": "social", "utm_campaign": "post-42"
}
```

An unknown campaign is stored and links nothing; it is never an error. Never call this API from the browser: the key would be public.

### `GET /api/v1/open/prospects/:id`, Get

```
GET /api/v1/open/prospects/55
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted).

### `PUT /api/v1/open/prospects/:id`, Update

Same body shape and validation as Create: a **full replace**, same as Company/Contact's Update: an omitted field is cleared, not left unchanged.

```
PUT /api/v1/open/prospects/55
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "Riley Chen", "email": "riley@example.com", "source": "Social Media", "status": "Engaging" }
```

`200 OK` on success. `403 Forbidden` if the key's owner doesn't own this Prospect (Sales Rep) or is reassigning it to someone else. `404 Not Found` if the id doesn't exist.

## 10a. Prospect actions: status, convert, consent

### `PATCH /api/v1/open/prospects/:id/status`, Move to another stage

```json
{ "status": "Nurturing" }
```

Changes only the stage (and, optionally, `position` on the board). `status` must be an active Prospect stage; `"Converted"` is refused here. Same ownership rule as Update. Needs `prospects:write`.

### `POST /api/v1/open/prospects/:id/convert`, Convert to a Lead

Hands a qualified Prospect to Sales. Creates the Lead and, unless you name existing ones, a Company and a Contact. Needs `prospects:write` **and** `leads:write`. Send an `Idempotency-Key`.

```json
{ "company_id": 42, "contact_id": null, "company_name": "", "lead": { "assigned_to": 7 } }
```

All fields are optional: `company_id`/`contact_id` reuse existing records, `company_name` names a new Company (default: the Prospect's Company, else its name), `lead.assigned_to` assigns the new Lead. `200` with `{ lead, company, contact }`. `409` if the Prospect was already converted. The Prospect's marketing consent is copied to the Lead.

### `PUT /api/v1/open/prospects/:id/consent`

See §11h.

## 11. Leads

Leads are Sales's own pipeline entity: created directly, or via a Prospect conversion in the staff app (not exposed here).

### `GET /api/v1/open/leads`: List

Filters: `status`, `source`, `assigned_to` (user id, or `"unassigned"`), `company_id`, `search` (name/email/company name), `exclude_converted` (`"true"`), `sort` (`created_at`/`name`), `page`, `per_page`.

```
GET /api/v1/open/leads?status=New
X-API-Key: sk_live_...
```

```json
{
  "data": [
    {
      "id": 88,
      "name": "Jordan Lee",
      "company_id": null,
      "email": "jordan@example.com",
      "phone": "",
      "source": "Referral",
      "status": "New",
      "notes": "",
      "assigned_to": 7,
      "tags": [],
      "converted_deal_id": null,
      "prospect_id": null,
      "score": 0,
      "classification": "none",
      "business_unit": null,
      "business_unit_item": null,
      "created_at": "2026-09-01T10:00:00Z",
      "updated_at": "2026-09-01T10:00:00Z",
      "created_by": 7,
      "updated_by": 7
    }
  ],
  "page": 1, "per_page": 20, "total": 1, "total_page": 1, "next": null, "prev": null
}
```

### `POST /api/v1/open/leads`: Create

```
POST /api/v1/open/leads
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "Jordan Lee", "email": "jordan@example.com", "source": "Referral" }
```

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | ✅ | |
| `company_id` | integer \| null | | Existing Company to link, if known. |
| `email` | string | | Lenient format check. |
| `phone` | string | | |
| `source` | string | | Must exactly match one of this account's active Lead-source options: `lead_sources` in `GET /open/options` (§5). |
| `status` | string | | Defaults to `New` when omitted. |
| `notes` | string | | |
| `assigned_to` | integer \| null | | See §1's ownership note. If omitted entirely, the Lead is auto-assigned round-robin among active Sales Reps by current open-record load, same as the staff app's own Create. |
| `classification` | string | | Only `"sql"` is honored as an explicit override; any other value (including omitted) is auto-computed from the Lead's score. |
| `business_unit` | string \| null | | `"Project"` or `"Product"`. |
| `business_unit_item` | string \| null | | |
| `utm_source`, `utm_medium`, `utm_campaign`, `utm_content`, `utm_term`, `click_id` | string | | The tags in the address the visitor arrived on, each at most 255 characters. Send them as they are: a `utm_campaign` that belongs to an ad campaign, or to a tracked link of a social post (`post-<number>`), links the record to it. See "Website forms" under Prospects (§10). |

`201 Created` on success. `422 Unprocessable Entity` for a missing `name`, invalid `email`, invalid `source`/`business_unit`, or an `assigned_to` that isn't an active sales-role user (§1). `403 Forbidden` if `assigned_to` names someone other than the key's own owner while acting as a Sales Rep or Marketing user. `404 Not Found` if `company_id` names no Company. `409 Conflict` if another Lead has the same email or phone, unless `?allow_duplicate=true` (§12c).

### `GET /api/v1/open/leads/:id`, Get

```
GET /api/v1/open/leads/88
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted).

### `PUT /api/v1/open/leads/:id`, Update

Same body shape and validation as Create: a **full replace**, except the lead-scoring fields `job_title`, `is_decision_maker`, `location`, `budget_identified` and `sales_ready`, which keep their stored values when omitted. `classification: "sql"` (or `sales_ready: true`) marks the Lead Sales Ready; `sales_ready: false` clears the mark. `score`, `score_band` and the other score fields are computed by the server and ignored if sent. Resending the Lead's current `source` is always accepted, even when it isn't an active Lead source (a Lead converted from a Prospect can carry a Prospect source); only a changed `source` must be an active one.

```
PUT /api/v1/open/leads/88
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "Jordan Lee", "email": "jordan@example.com", "source": "Referral", "status": "Contacted" }
```

`200 OK` on success. `403 Forbidden` if the key's owner doesn't own this Lead (Sales Rep) or is reassigning it to someone else. `404 Not Found` if the id doesn't exist.

### `POST /api/v1/open/leads/:id/events`, Record a signal

How a website, email or marketing tool feeds **lead scoring**: record something the lead did, and the Lead is rescored straight away (its `score`, `score_band`, `marketing_score` and `sales_score` change). Find the Lead first with `GET /open/leads?search=<email>`.

```
POST /api/v1/open/leads/88/events
X-API-Key: sk_live_...
Idempotency-Key: 7d1c…
Content-Type: application/json

{ "type": "pricing_page_visit", "occurred_at": "2026-12-01T09:30:00+07:00", "note": "/pricing" }
```

`type` is one of: `email_open`, `email_click`, `website_visit`, `case_study_download`, `whitepaper_download`, `webinar_attended` (marketing signals); `pricing_page_visit`, `demo_request`, `contact_sales`, `trial_signup`, `enterprise_plan_view`, `competitor_comparison_view`, `integration_docs_view`, `product_category_search` (sales signals); `unsubscribe`, `email_bounced` (negative). `occurred_at` (RFC 3339) defaults to now and can't be in the future; `note` is optional. How many points each signal is worth is configured by an Admin in the CRM (Lead Scoring criteria), not by the caller.

`201 Created` with the event (`source: "api"`). `422` for an unknown `type` or a future `occurred_at`. `404 Not Found` if the Lead doesn't exist. Send an `Idempotency-Key` so a retried request isn't counted twice.

### Other Lead endpoints

| Endpoint | Scope | What it does |
|---|---|---|
| `PATCH /open/leads/:id/status` | `leads:write` | `{ "status": "Contacted" }`: move the Lead without resending the whole record. |
| `GET /open/leads/:id/score-breakdown` | `leads:read` | Why the Lead has its score: each part's points, weight and matched criteria, `band`, `sales_ready`. |
| `GET /open/leads/scoring-model` | `leads:read` | The weights, bands and recency tiers the score uses. |
| `PUT /open/leads/:id/consent` | `leads:write` | Marketing consent, §11h. |

## 11a. Deal payment schedules (read-only)

A Deal's payment schedule is its list of planned **installments** (payment milestones): an amount and a due date each, defined before the money arrives. Each one comes back with a `status` worked out from the payments actually recorded on the Deal. Payments are applied to the earliest-due installments first, and no status is stored.

To get a customer's payment milestones: list their Projects (`GET /open/projects?company_id=42`, §8), then call this endpoint with each Project's non-null `deal_id`.

### `GET /api/v1/open/deals/:dealId/payment-installments`, List

```
GET /api/v1/open/deals/19/payment-installments
X-API-Key: sk_live_...
```

```json
{
  "data": [
    {
      "installment": { "id": 3, "deal_id": 19, "amount": 50000, "due_date": "2026-09-01T00:00:00Z", "note": "Deposit", "created_at": "2026-08-20T10:00:00Z", "updated_at": "2026-08-20T10:00:00Z" },
      "covered": 50000,
      "status": "paid"
    },
    {
      "installment": { "id": 4, "deal_id": 19, "amount": 50000, "due_date": "2026-10-15T00:00:00Z", "note": "On delivery", "created_at": "2026-08-20T10:00:00Z", "updated_at": "2026-08-20T10:00:00Z" },
      "covered": 20000,
      "status": "partial"
    }
  ]
}
```

Ordered by `due_date` ascending. Not paginated. An empty `data` array means no schedule has been defined for the Deal.

| Field | Notes |
|---|---|
| `installment` | The planned installment: `amount`, `due_date`, `note`. |
| `covered` | How much of `amount` has been paid so far. |
| `status` | `paid` (fully covered), `partial` (partly covered, not yet due), `overdue` (past `due_date` and not fully covered), or `upcoming` (nothing paid yet, not yet due). |

**Access.** Stricter than the other resources' reads:
- A key whose owner is a **Production** user gets `403`, the same as that user in the staff app.
- A key acting as a **Sales Rep** or **Marketing** user only sees schedules on Deals assigned to that user, or unassigned. Any other Deal returns `403`.
- Admin and Sales Manager keys see every Deal. For an integration that reads every customer's schedule, give the key an Admin or Sales Manager owner (§2).

`404 Not Found` if the Deal doesn't exist.

## 11b. Deals, quotes, contracts and payments (read-only)

Everything the expense system and operations need to know about a sale. Nothing here writes; deal changes stay in the staff app. All need a key whose owner is not a Production user.

| Endpoint | Scope | Returns |
|---|---|---|
| `GET /open/deals` | `deals:read` | Paginated Deals. Filters: `stage`, `status` (`open`/`won`/`lost`), `company_id`, `assigned_to` (id or `unassigned`), `business_unit`, `channel`, `search` (title), `updated_since`; `sort` `created_at`/`updated_at`/`title`/`value`/`company_name`. |
| `GET /open/deals/:id` | `deals:read` | One Deal, plus `value_quote_number` when its value comes from an accepted quote. |
| `GET /open/deals/:dealId/quotes` | `deals:read` | The Deal's quotes, newest first, with line items, totals and effective status (`expired` when past validity). |
| `GET /open/quotes/:id` | `deals:read` | One quote with its `deal_title`. |
| `GET /open/deals/:dealId/contracts` | `deals:read` | The Deal's contracts: status (`draft`, `sent`, `signed`, `expired`), end date, signed document. |
| `GET /open/deals/:dealId/payments` | `payments:read` | `{ payments, total_paid, total_wht, total_settled }`: money received, with withholding tax. |
| `GET /open/deals/:dealId/payment-installments` | `payments:read` or `payment_schedules:read` | The planned schedule, §11a. |

```
GET /api/v1/open/deals?status=won&updated_since=2026-11-01&sort=updated_at
X-API-Key: sk_live_...
```

Deal reads aren't limited to the key owner's own Deals, except payment schedules (§11a), which follow the staff rule.

## 11c. Campaigns

| Endpoint | Scope | What it does |
|---|---|---|
| `GET /open/campaigns` | `campaigns:read` | Paginated, newest first. `updated_since` supported. |
| `POST /open/campaigns` | `campaigns:write` | `{ "name": "Q1 win-back", "type": "win_back" }`: `type` from `campaign_types` in `/open/options`. |
| `POST /open/campaigns/:id/tasks` | `campaigns:write` + `tasks:write` | Create one follow-up Task per target: `{ "targets": [{ "related_type": "company", "related_id": 42 }], "title": "Call about renewal", "due_date": "2026-12-15T09:00:00+07:00", "priority": "high", "assigned_to": 7 }`. Targets are Companies, Leads or Contacts. |
| `GET /open/campaigns/:id/progress` | `campaigns:read` | How many of the campaign's Tasks are done. |

## 11d. Tasks and activities

Tasks are follow-ups with a due date and an assignee; Activities are the log of what happened (calls, emails, meetings, notes) on a record's timeline. Both attach to a record with `related_type` (`contact`, `company`, `deal`, `prospect`, `lead`) and `related_id`. Neither has a role gate, so a Production-owned operations key can use them.

| Endpoint | Scope | What it does |
|---|---|---|
| `GET /open/tasks` | `tasks:read` | Filters: `related_type` (+ `related_id`), `status` (`pending`/`done`), `assigned_to`, `campaign_id`, `search`, `due_from`, `due_before`, `updated_since`; `sort` `created_at`/`updated_at`/`due_date`/`title`. |
| `POST /open/tasks` | `tasks:write` | `{ "related_type": "deal", "related_id": 19, "title": "Site survey", "due_date": "2026-12-10T10:00:00+07:00", "priority": "high", "assigned_to": 12 }` |
| `PATCH /open/tasks/:id` | `tasks:write` | `description` may be plain text or HTML; it is sanitized like Activity notes below (max 20000 bytes, `422 description too_long`), and responses return the stored HTML. Send `title`, `description`, `due_date`, `priority`, `assigned_to` (all of them; omitted ones are cleared). |
| `PATCH /open/tasks/:id/toggle` | `tasks:write` | Flip `pending` ↔ `done`. A Task with `auto_closed_at` set was created by a CRM alert and closed itself when the reason was gone. Send `{ "status": "done" }` (or `"pending"`) to go to that status instead of flipping: a Task already there is returned unchanged. |
| `GET /open/activities` | `activities:read` | `related_type` + `related_id` to get one record's timeline. `updated_since` supported. |
| `POST /open/activities` | `activities:write` | `{ "type": "note", "subject": "Installed on site", "notes": "...", "related_type": "company", "related_id": 42 }`: `type` is `call`, `email`, `meeting`, `line` (a LINE chat) or `note`. `notes` may be plain text or HTML: it is sanitized on write to `p br strong b em i u s strike ul ol li blockquote code pre a h2 h3 hr span` (links `http`/`https`/`mailto`/`tel` only), max 20000 bytes (`422 notes too_long`). Responses and webhooks return the stored value, so an activity written in the CRM app can contain that HTML; show a value without `<` as plain text. If the key also has `leads:write`, a `call`, `email`, `meeting` or `line` on a Lead still in its first status moves it to the next one, and the response has `lead_status`, the new status. |

A Sales Rep- or Marketing-owned key can only update or assign Tasks that are its owner's own or unassigned, as in the staff app.

## 11e. Attachments, users and customer products

| Endpoint | Scope | What it does |
|---|---|---|
| `GET /open/attachments?related_type=deal&related_id=19` | `attachments:read` | Files and links on a record (signed contracts, specs). Both parameters are required. |
| `GET /open/users` | `users:read` | Active staff: `id`, `name`, `email`, `role`. Use it to map your users to CRM users for `assigned_to`. |
| `GET /open/companies/:companyId/products` | `customer_products:read` | What the Company has bought: each product, its status, dates, renewal. |
| `PATCH /open/customer-products/:id` | `customer_products:write` | Update that link's `status`, `end_date`, `renewal_date`, `billing_cycle`, `price` (only keys you send change; `null` clears). |

## 11f. Reports

All need `reports:read`. The first six also need a key owned by an **Admin or Sales Manager**, as in the staff app; `prospect-source-conversion` works for any non-Production owner. Same query parameters as the staff `/reports/*` endpoints (mostly `date_from`/`date_to` as `YYYY-MM-DD`, and `assigned_to`); see the swagger spec for each.

| Endpoint | For |
|---|---|
| `GET /open/reports/outstanding-balance` | Won Deals with money still owed (expense / finance) |
| `GET /open/reports/stalled-deals` | Deals with no movement |
| `GET /open/reports/win-loss-reasons` | Why Deals were won or lost |
| `GET /open/reports/projects-at-risk` | Projects past their target end date and not completed or cancelled (operations) |
| `GET /open/reports/lead-source-conversion` | Lead → Deal conversion by source (marketing) |
| `GET /open/reports/source-performance` | Lead and Deal results by source (marketing) |
| `GET /open/reports/prospect-source-conversion` | Prospect → Lead conversion by source (marketing) |

## 11g. Mapping your ids to CRM records (external refs)

Store your system's id for a CRM record here instead of keeping a mapping table on your side. One mapping per record per system, and one record per external id per system.

```
PUT /api/v1/open/external-refs
X-API-Key: sk_live_...
Content-Type: application/json

{ "system": "expense", "resource_type": "deal", "resource_id": 19, "external_id": "EXP-2026-0042" }
```

- `system`: your system's name; lowercase letters, digits, `-` or `_`, up to 40 characters (sent in capitals, it's lowercased). Pick one name and keep it.
- `resource_type`: `company`, `contact`, `project`, `product`, `prospect`, `lead`, `deal`, `quote`, `contract`, `payment`, `task` or `campaign`.
- Sending a new `external_id` for the same record replaces the old one. `200` with the mapping.
- `409` if that `external_id` is already mapped to a different record of the same type in your system. `404` if the CRM record doesn't exist. `403` if the key can't read that record type (e.g. `deal` needs `deals:read`).

Look up either way:

```
GET /api/v1/open/external-refs?system=expense&resource_type=deal&external_id=EXP-2026-0042
GET /api/v1/open/external-refs?system=expense&resource_type=deal&resource_id=19
```

Only mappings for record types the key can read are returned. `DELETE /open/external-refs/:id` removes a mapping (never the record). Needs `external_refs:read` / `external_refs:write`.

## 11h. Marketing consent

Contacts, Prospects and Leads carry the person's marketing consent:

| Field | Meaning |
|---|---|
| `marketing_consent` | `true` (opted in), `false` (opted out) or `null` (never recorded) |
| `consent_updated_at` | When it was last recorded |
| `consent_source` | Where, e.g. `"newsletter_form"`, `"unsubscribe_link"` |
| `unsubscribed_at` | When they opted out; cleared when they opt back in |

Record it with:

```
PUT /api/v1/open/leads/88/consent
X-API-Key: sk_live_...
Content-Type: application/json

{ "marketing_consent": false, "source": "unsubscribe_link" }
```

Same for `/open/contacts/:id/consent` and `/open/prospects/:id/consent`, with that resource's write scope. `marketing_consent` is required; `source` is optional (max 100 characters). `200` with the record.

- The records' own `PUT` never changes these fields, so a full-replace update can't undo an opt-out.
- Unlike other Prospect/Lead writes, consent isn't limited to records the key's owner is assigned: an opt-out must be recordable whoever owns the record.
- A Prospect's consent is copied to its Lead on convert.
- Filter lists with `?marketing_consent=true`, `false` or `unknown`, e.g. `GET /open/leads?marketing_consent=true` before sending a campaign.

Recording an `unsubscribe` lead event (§11) affects the score only; also call `/consent` to record the opt-out.

## 11i. Syncing only what changed (`updated_since`)

Every list of Companies, Contacts, Projects, Products, Prospects, Leads, Deals, Campaigns, Tasks and Activities takes `updated_since` (an RFC 3339 timestamp or `YYYY-MM-DD` date, inclusive) and returns only rows created or changed since then. Except Campaigns and Activities, they also take `sort=updated_at`. A value that isn't a timestamp or date is `422`. The Companies notes in §6 apply to all of them: save the time your run *started* and use it next time, and deletions don't appear in the feed. For changes as they happen, use webhooks (§11j) instead of polling.

## 11j. Webhooks

Instead of polling, an Admin can register a URL that receives an HTTP `POST` whenever something changes. Webhooks are configured with a staff Admin login, not an API key.

### Registering (Admin)

```
POST /api/v1/admin/webhooks
Authorization: Bearer <admin's JWT>
Content-Type: application/json

{ "name": "Expense system", "url": "https://expense.example.com/hooks/crm", "events": ["deal.won", "payment.created", "payment.updated"] }
```

`201` with `{ webhook, secret }`. **`secret` is shown only here** (and on rotate); store it to verify signatures. `url` must be `https`. `events` takes names from the list below, or `["*"]` for everything.

| Admin endpoint | What it does |
|---|---|
| `GET /admin/webhooks` | List subscriptions (no secrets) |
| `GET /admin/webhooks/events` | Every event name |
| `PATCH /admin/webhooks/:id` | Change `name`, `url`, `events` or `is_active` (only what you send) |
| `POST /admin/webhooks/:id/rotate-secret` | New secret, returned once; used from then on |
| `POST /admin/webhooks/:id/test` | Send a `webhook.ping` now |
| `GET /admin/webhooks/:id/deliveries?status=failed` | Delivery history: status, attempts, last status code and error |
| `POST /admin/webhooks/:id/deliveries/:deliveryId/redeliver` | Send a delivery again |
| `DELETE /admin/webhooks/:id` | Remove the subscription and its history |

### Events

| Event | When |
|---|---|
| `company.created`, `company.updated` | A Company is created or edited |
| `contact.created`, `contact.updated` | A Contact is created or edited |
| `prospect.created`, `prospect.updated` | A Prospect is created, edited or moved to another stage |
| `prospect.converted` | A Prospect becomes a Lead (`data`: `prospect_id`, `lead`, `company`, `contact`) |
| `lead.created`, `lead.updated` | A Lead is created (also by a Prospect convert), edited or moved |
| `lead.converted` | A Lead becomes a Deal (`data`: `lead_id`, `deal`, `company`, `contact`) |
| `deal.created`, `deal.updated` | A Deal is created (also by a Lead convert) or edited |
| `deal.stage_changed` | A Deal moves stage (`data`: `from_stage`, `to_stage`, `deal`) |
| `deal.won`, `deal.lost` | A Deal's status becomes won or lost |
| `contract.created`, `contract.updated` | A contract is added or changes (e.g. signed) |
| `payment.created`, `payment.updated`, `payment.deleted` | A payment is recorded, corrected or removed |
| `project.created`, `project.updated` | A Project is created or changes (e.g. status) |
| `task.created`, `task.updated`, `task.completed` | A Task is created, edited, or marked done |
| `campaign.created` | A Campaign is created |
| `webhook.ping` | The Admin pressed "test" |

Events fire for changes made in the staff app and through the Open API alike.

### What you receive

```
POST /hooks/crm
Content-Type: application/json
X-Webhook-Id: 3f0c7a52-0d5e-4b8e-9a51-2f6f1c0e9b7d
X-Webhook-Event: deal.won
X-Webhook-Timestamp: 1764652800
X-Webhook-Signature: sha256=5d41402abc4b2a76b9719d911017c592...

{ "id": "3f0c7a52-0d5e-4b8e-9a51-2f6f1c0e9b7d", "event": "deal.won", "occurred_at": "2026-12-02T05:20:00Z", "data": { "id": 19, "title": "Website revamp", "value": 250000, "status": "won", "...": "..." } }
```

`data` is the record as the API returns it.

**Verify every delivery** before trusting it: compute HMAC-SHA256 with your secret over `X-Webhook-Timestamp + "." + <raw body>`, hex-encode it, and compare with the part of `X-Webhook-Signature` after `sha256=` (constant-time). Reject timestamps more than a few minutes old.

```python
import hmac, hashlib, time

def verify(secret: str, headers, raw_body: bytes) -> bool:
    ts = headers["X-Webhook-Timestamp"]
    if abs(time.time() - int(ts)) > 300:
        return False
    expected = hmac.new(secret.encode(), ts.encode() + b"." + raw_body, hashlib.sha256).hexdigest()
    return hmac.compare_digest("sha256=" + expected, headers["X-Webhook-Signature"])
```

### Delivery rules

- Answer with any `2xx` within 10 seconds. Do slow work after responding.
- Anything else (or a timeout) is retried after 1m, 5m, 15m, 1h, 3h, 6h, 12h and 24h, then marked `failed`; an Admin can redeliver it.
- A retry can arrive after a later event, and the same event can arrive twice. De-duplicate on `X-Webhook-Id`, and if order matters, re-read the record with the Open API rather than trusting the payload's age.
- Redirects aren't followed. URLs that resolve to private or internal addresses are refused.
- Deactivating a subscription (`is_active: false`) stops new events being queued for it; deliveries still waiting are marked `failed` when their turn comes. Reactivate, then redeliver any you still need.
- Delivered and failed deliveries are kept for 30 days for the delivery history, then deleted. Pending ones are never deleted.

## 12. Avoiding duplicates (idempotent retries + Company dedupe)

This CRM is the source of truth other internal systems sync this data through, so an accidental duplicate isn't just clutter here; it propagates to everything reading from it. Three independent safeguards:

### 12a. `Idempotency-Key`: safe retries

A network timeout or a dropped response leaves you not knowing whether your `POST` actually went through. Send an `Idempotency-Key` header (any string you generate: a UUID per logical operation is typical) on any `POST /open/*` Create endpoint (companies, contacts, projects, products, prospects, leads), and retrying with the *same* key + the *same* request body replays the original response instead of creating a second row:

```
POST /api/v1/open/companies
X-API-Key: sk_live_...
Idempotency-Key: 6b1b6e6a-2f7a-4b3e-9c1a-7e8f2a1b9c3d
Content-Type: application/json

{ "name": "Acme Corp" }
```

- **Same key, same body, retried** → the original `201` (or `422`/etc.) response is returned again verbatim; no new row is created.
- **Same key, a DIFFERENT body** → `409 Conflict`: you've reused a key for two different requests, which is rejected outright rather than silently picking one.
- **A request with that key still in flight** (you fired two copies at once) → `409 Conflict` on whichever one loses the race, rather than both proceeding.
- **No `Idempotency-Key` header at all** → no replay protection; it's opt-in.

Idempotency keys are scoped per API key and stay valid for replay for 24 hours after the original attempt: a truly new call should use a fresh key value (don't reuse one across unrelated operations).

### 12b. Company dedupe on Create/Update: website domain, tax ID + branch

Independent of idempotency keys: `POST /open/companies` (and `PUT` when changing `website`) checks whether the website's domain already belongs to a *different*, existing Company; `https://acme.com`, `http://www.acme.com/about`, and `acme.com` all normalize to the same domain. If it does, you get `409 Conflict` naming the existing Company's id instead of a second row being silently created:

```json
{ "error": { "code": "CONFLICT", "message": "A company with this website already exists (id 42, \"Acme Corp\")" } }
```

On a `409` here, `GET`/`PUT` the existing id rather than retrying Create; that's almost certainly the same real-world company your system already has under a different name/spelling. A Company with no `website` (or one whose domain doesn't already exist elsewhere) is unaffected.

**Tax ID + branch.** The same check runs on the `tax_id` + `branch_code` pair, which also catches companies with no website. One tax ID can have several Companies, one per branch, but not two with the same branch:

```json
{ "error": { "code": "CONFLICT", "message": "A company with this tax ID and branch already exists (id 42, \"Acme Corp\")" } }
```

- Spaces and dashes are ignored (`0-1055-55555-55-5` clashes with `0105555555555`).
- A Company with a tax ID but no `branch_code` clashes only with another that also has no branch. `null` and `"00000"` (head office) are treated as different.
- A Company with no `tax_id` is never checked.
- On `PUT`, the check only runs when you change the pair. Records that already share a pair can still be edited, as long as you resend their current `tax_id` and `branch_code`.

Unlike the website check, this one has no database constraint behind it, so two Creates sent at exactly the same moment can both succeed. Look up with `GET /open/companies?tax_id=…&branch_code=…` first, and `POST` (with an `Idempotency-Key`, §12a) only when nothing matches.

### 12c. Contact, Prospect and Lead duplicates on Create: email or phone

`POST /open/contacts`, `/open/prospects` and `/open/leads` each check the new record's `email` and `phone` against the existing, non-deleted records of the same type (Contacts across every Company). Emails match case-insensitively; phones match on digits only, with a leading `+66` read as `0`, so `+66 81-234-5678` and `0812345678` are the same number. A match is `409 Conflict` naming the matching fields and records:

```json
{ "error": {
    "code": "CONFLICT",
    "message": "A contact with the same email already exists",
    "fields": { "email": ["duplicate"] },
    "duplicate_of": [101]
} }
```

`duplicate_of` lists up to 10 matching ids. If it really is a different person, resend the same request with `?allow_duplicate=true` and the check is skipped. Update (`PUT`) never runs this check.

**Projects and Products have no dedupe**: only the Idempotency-Key safeguard above protects those from a retried Create.

## 13. Error reference

Every error follows the same envelope:

```json
{ "error": { "code": "VALIDATION_ERROR", "message": "name is required", "fields": { "name": ["required"] } } }
```

`fields` is only present on `422` responses. A `400` (wrong JSON type / unparseable body) looks like this instead: no `fields` map, and the message doesn't name the offending field, so double-check every field's type against §6-§11's field tables when you see it:

```json
{ "error": { "code": "BAD_REQUEST", "message": "Invalid request body" } }
```

| Status | `code` | When |
|---|---|---|
| 400 | `BAD_REQUEST` | Request body isn't valid JSON, or a field's JSON type doesn't match what's expected (e.g. `revenue_size` sent as a number instead of a string, `company_id` sent as a string instead of a number, `tags` sent as a single string instead of an array). This happens *before* any field-level validation runs, so the response has no `fields` map: check every field's type against the tables in [§6](#6-companies) through [§11](#11-leads). |
| 401 | `UNAUTHORIZED` | Missing/invalid/revoked API key |
| 403 | `FORBIDDEN` | The key lacks the endpoint's scope (§2c); or the key's owner is a Production user calling Companies, Contacts, Leads, Prospects or Deals; or a report needs an Admin/Sales Manager owner (§11f); or the key's owner (a Sales Rep or Marketing user) tried to create/update/assign a Prospect or Lead they don't own; see §1's ownership note; or read a payment schedule on a Deal assigned to someone else, or the owner is a Production user (§11a) |
| 404 | `NOT_FOUND` | The record id doesn't exist, or, on Project Create, `company_id` doesn't reference an existing Company, or on a payment schedule read, the Deal doesn't exist, or an external ref names a record that doesn't exist (§11g) |
| 409 | `CONFLICT` | A Company's website domain, or its `tax_id` + `branch_code` pair, already belongs to a different Company (§12b); a new Contact/Prospect/Lead's email or phone matches an existing one (§12c, with `fields` and `duplicate_of`); or an `Idempotency-Key` was reused with a different body, or while its original request is still in flight (§12a); or an `external_id` is already mapped to another record (§11g) |
| 422 | `VALIDATION_ERROR` | An unparseable `updated_since` (any list, §11i), missing required field, invalid `website`/`email`/`phone` format, a Company `branch_code`/`postal_code` that isn't 5 digits, invalid `status`, a `size`/`revenue_size`/`role_title`/`category`/`source`/`business_unit` that isn't a valid/active option, a Contact `company_id` naming no Company, or an `assigned_to` that isn't an active sales-role user |
| 429 | `TOO_MANY_REQUESTS` | Over 300 requests/minute on this key |
| 500 | `INTERNAL_ERROR` | Unexpected server error: safe to retry (pair with an `Idempotency-Key`, §12a, on a Create so a retry after a `500` can't double-create) |
| 503 | `SERVICE_UNAVAILABLE` | Our database couldn't be reached to check your key: safe to retry after a short wait |

## 14. Quick start (curl)

```sh
API_KEY="sk_live_..."
BASE="https://<your-domain>/api/v1"

# See what size/revenue_size/role_title/industry values are currently valid
curl -sS "$BASE/open/options" -H "X-API-Key: $API_KEY"

# Create a Company (Idempotency-Key makes this retry-safe)
curl -sS -X POST "$BASE/open/companies" \
  -H "X-API-Key: $API_KEY" -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" \
  -d '{"name":"Acme Corp","industry":"Retail"}'

# Create a Contact under it
curl -sS -X POST "$BASE/open/contacts" \
  -H "X-API-Key: $API_KEY" -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" \
  -d '{"company_id":42,"name":"Jane Doe","email":"jane@acme.example.com"}'

# Look one up
curl -sS "$BASE/open/companies/42" -H "X-API-Key: $API_KEY"

# Create a Project under the Company (company_id in the body, not the path)
curl -sS -X POST "$BASE/open/projects" \
  -H "X-API-Key: $API_KEY" -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" \
  -d '{"company_id":42,"name":"Website Revamp"}'

# Create a Prospect
curl -sS -X POST "$BASE/open/prospects" \
  -H "X-API-Key: $API_KEY" -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" \
  -d '{"name":"Riley Chen","source":"Social Media"}'

# Create a Lead
curl -sS -X POST "$BASE/open/leads" \
  -H "X-API-Key: $API_KEY" -H "Content-Type: application/json" \
  -H "Idempotency-Key: $(uuidgen)" \
  -d '{"name":"Jordan Lee","source":"Referral"}'

# Read the payment schedule of a Project's Deal (use the Project's deal_id)
curl -sS "$BASE/open/deals/19/payment-installments" -H "X-API-Key: $API_KEY"

# What can this key do?
curl -sS "$BASE/open/me" -H "X-API-Key: $API_KEY"

# Deals won since the start of the month (deals:read)
curl -sS "$BASE/open/deals?status=won&updated_since=2026-12-01&sort=updated_at" -H "X-API-Key: $API_KEY"

# Remember your own id for Deal 19 (external_refs:write)
curl -sS -X PUT "$BASE/open/external-refs" \
  -H "X-API-Key: $API_KEY" -H "Content-Type: application/json" \
  -d '{"system":"expense","resource_type":"deal","resource_id":19,"external_id":"EXP-2026-0042"}'

# Record an opt-out (leads:write)
curl -sS -X PUT "$BASE/open/leads/88/consent" \
  -H "X-API-Key: $API_KEY" -H "Content-Type: application/json" \
  -d '{"marketing_consent":false,"source":"unsubscribe_link"}'
```

## 15. FAQ

**Does a Project have work milestones?** A Project is a summary record (status and dates), by design (FR-CRM-071). Track the work as Tasks on the Project's Deal (`related_type: "deal"`) or Company (§11d), and map your own work items to them with external refs (§11g); payment milestones are per Deal, §11a.

**Can I delete a record through this API?** No CRM record can be deleted through the Open API. Ask an Admin to do it through the staff app. (Only your own external id mappings can be removed, §11g.)

**Which routes accept a key?** Only `/open/*` (listed in §2c and the swagger spec's `open` tag); every other route requires the staff Bearer-JWT login. Prospect→Lead convert is available (§10a); Lead→Deal convert, deal writes, quotes/contracts/payments writes and deletes stay staff-app only.

**Can my key see/modify records another integration created?** Within its scopes, yes for Company/Contact/Project/Product; see §1: there's no per-key data partition. For Prospect/Lead, every key can *see* all of them, but a key acting as a Sales Rep can only *create/update* records assigned to that rep or unassigned (§1); a key acting as Admin/Sales Manager can modify any of them. Deal payment schedules are the one read that is owner-scoped (§11a).

**What happens if the staff user my key acts as gets deactivated?** The key stops working immediately (within the 30s cache window): reactivate that user or point the key at a different `owner_user_id` (issue a new key; a key's owner can't be changed after creation).

**Is there a sandbox/test key?** Not currently; every key acts against the same live data as the staff app it's paired with.

**How do I tell which requests came from a given key?** `GET /admin/api-keys/:id/logs` (Admin, staff login: §2) lists that key's write history.

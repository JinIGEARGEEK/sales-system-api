# Open API — User Manual

A guide for external/partner integrations that need to create, read, or update **Company**, **Contact**, **Project**, **Product**, **Prospect**, and **Lead** records without a staff login, and to read a Deal's **payment schedule** (read-only). If you're working inside this repo on the main resource API instead, see [`biz_spec/api-system-spec.md`](../biz_spec/api-system-spec.md) — this document only covers the `/open/*` routes and the `/admin/api-keys` credentials that unlock them (§8.9 there).

This CRM is meant to be the **source of truth** for this data across our internal systems — several of them create, update, and read the same records here. Two things follow from that, both covered in detail below: every Company Create is deduped by website domain and by tax ID + branch, so the same real-world company never ends up as two rows (§12b's `409 Conflict`), and every Create across every resource supports an `Idempotency-Key` header so a retried call can't accidentally create a duplicate either (§12a).

---

## 1. How it works

- Every call is authenticated with an **API key** sent in the `X-API-Key` header — not the `Authorization: Bearer <JWT>` staff login flow used elsewhere in this API.
- A key **acts as** one specific staff user (its "owner"). Anything you create or update through the Open API is attributed to that person (`created_by`/`updated_by`), exactly as if they'd made the change themselves.
- Six resources are exposed this way — **Company**, **Contact**, **Project**, **Product**, **Prospect**, and **Lead** — and only four operations per resource: **list, create, get, update**. There is no delete, trash, restore, bulk, or convert endpoint on the Open API, regardless of what the owner's own staff account could otherwise do.
- One more read-only endpoint returns a **Deal's payment schedule** (§11a) — reach it from a Project's `deal_id`. Deals themselves (and their quotes, payments and contracts) aren't exposed.
- **A key can read/write every record of these types in the system, not just ones its owner created.** There's no per-key or per-owner data partition — if you issue keys to more than one external partner, each one can see and modify every other partner's records too. Plan key issuance accordingly (§2) if that matters for your integration.
- **Prospect/Lead's ownership rule (`CanWrite`) applies to create/update only, not list/get.** A key acting as a Sales Rep can only *create or update* a Prospect/Lead that's unassigned or already assigned to that same rep (a key acting as Admin or Sales Manager can write any of them) — but `GET /open/prospects`, `GET /open/leads`, and their `/:id` counterparts return every Prospect/Lead in the system regardless of who it's assigned to, for every key, the same "no per-row ownership filter on reads" behavior the staff app's own `/prospects`/`/leads` List and Get already have. Pick your key's `owner_user_id` (§2) with the write-side restriction in mind — it doesn't limit what that key can read.
- **The owner's role gates whole resources.** A key whose owner is a **Production** user gets `403` on Companies, Contacts, Prospects, Leads and the Deal payment schedules, the same as that user in the staff app; Projects and Products stay open. Admin, Sales Manager, Sales Rep and Marketing owners can reach every resource here.
- **`assigned_to` must name an active Admin, Sales Manager, Sales Rep or Marketing user** (`422` on `assigned_to` otherwise; Production and deactivated users can't own records). On update this is only checked when the value changes.
- Only an **Admin** can issue or revoke keys (§2 below). If you're an external integrator, get your key from whoever administers this CRM for your organization — you cannot self-serve one.

## 2. Getting a key (Admin only)

Only an Admin can issue a key — if you're an external integrator, ask whoever administers this CRM for your organization to create one for you and hand you the raw key out of band (Slack DM, a password manager share, etc.). There's no self-serve signup.

### 2a. Via the CRM UI (recommended)

The `sales-system` frontend has a dedicated screen for this:

1. Log in as an Admin.
2. Open the sidebar's **Settings** group → **API Keys** (`/admin/api-keys`).
3. Click **Add key**, fill in a **Name** (anything descriptive, e.g. "Acme Marketing Sync") and pick an **Acts as** owner from the dropdown — only active staff accounts are selectable, and this is the identity every one of this key's calls will be attributed to (`created_by`/`updated_by`).
4. Submit. A **"reveal" dialog pops up showing the raw key exactly once**, with a copy-to-clipboard button — copy it into your secrets manager *before* clicking Done. The dialog can't be dismissed by clicking outside it, only by the Done button, so you don't accidentally close it before copying.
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

`owner_user_id` must be an existing, active staff user — the identity this key will act as on every Open API call.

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

> **`key` is shown exactly once, right here.** Only its hash is stored — there is no "forgot my key" recovery. Save it in your secrets manager immediately; if it's lost, revoke it and issue a new one.

**List keys** (metadata only — the raw key is never returned again):

```
GET /api/v1/admin/api-keys
Authorization: Bearer <admin's JWT>
```

**Revoke a key** (immediate; instance caches catch up within 30s at the latest):

```
POST /api/v1/admin/api-keys/3/revoke
Authorization: Bearer <admin's JWT>
```

Revoking sets `is_active: false` and records `revoked_at`/`revoked_by` — the row (and its history) is kept, not deleted. Same effect as clicking **Revoke** on that key's row in the UI table.

**See a key's write history** (Admin only — who/what changed via this specific key, distinct from `/audit-log`'s per-*owner* view since one owner can hold several keys):

```
GET /api/v1/admin/api-keys/3/logs
Authorization: Bearer <admin's JWT>
```

Returns a paginated list of this key's `POST`/`PUT`/`PATCH` calls against every `/open/*` resource — method, path, resource type/id, status code, timestamp. Read-only (`GET`) calls aren't logged.

## 3. Authenticating your requests

Send your key on every Open API call:

```
X-API-Key: sk_live_<REDACTED-64-HEX-CHARS-SHOWN-ONLY-ONCE-HERE>
```

| Situation | Response |
|---|---|
| Header missing | `401 Unauthorized` — `{"error":{"code":"UNAUTHORIZED","message":"Missing X-API-Key header"}}` |
| Key unknown, malformed, or revoked | `401 Unauthorized` — `{"error":{"code":"UNAUTHORIZED","message":"Invalid API key"}}` |
| Owner account since deactivated | Same as above — a key stops working the moment its owner is deactivated |

## 4. Rate limits

**300 requests/minute per key.** Past that, every endpoint returns:

```
429 Too Many Requests
{"error":{"code":"TOO_MANY_REQUESTS","message":"Too many requests — try again shortly"}}
```

The limit is per-key (keyed on the authenticated key's own id, not the raw header text), not per source IP — safe to call from a shared egress IP (a server, a serverless function pool, etc.) without one integration's traffic capping another's. Authentication is checked *before* the rate limit, so an invalid/unknown key is always rejected with `401` rather than ever counting against (or being limited by) anyone's `300`/minute budget.

## 5. Discovering valid option values

`size`, `revenue_size`, and `role_title` (§6/§7 below) must each match one of this account's admin-configured active options — and since those are tuned per-deployment, don't hardcode the seeded defaults shown later in this doc as if they were fixed. Rather than asking an Admin out of band every time the list changes, read them straight from the API:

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
    "job_titles": ["CEO", "Director", "Manager", "Owner", "Staff", "Other"]
  }
}
```

`industries` is shown for reference only — `industry` is free text (§6) and any value is still accepted, auto-registering itself as a new option if it isn't one of these already. `sizes`/`revenue_sizes`/`job_titles` are strictly enforced: a Create/Update with a value not in this list is rejected (§13's `422`).

## 6. Companies

### `GET /api/v1/open/companies` — List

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

### `POST /api/v1/open/companies` — Create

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

Every field below is a **JSON string** unless noted otherwise — `tags` is an array of strings, and `legal_name`/`address`/`tax_id`/`branch_code`/`postal_code` additionally accept explicit `null`. Sending the wrong JSON type (a number for `revenue_size`, an object for `tags`, etc.) fails to parse at all and returns `400 Bad Request` — see [§13](#13-error-reference) — not the `422` used for a missing/invalid value.

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | ✅ | |
| `industry` | string | | Free text, matched case-insensitively on `?industry=` — a new value (in any casing) is auto-registered rather than rejected. See §5 for the current list. |
| `website` | string | | A lenient domain/URL check — "not a website", empty text, or similar obvious garbage is rejected (`422`); real-world quirky-but-valid domains are not. **Deduped**: Create/Update reject (`409 Conflict`) a website whose domain already belongs to a different Company — see §12. |
| `tags` | string[] | | e.g. `["vip", "renewed"]`. Normalized on write (trimmed, lowercased, de-duplicated) and matched case-insensitively on `?tag=` — sending `"VIP"` and `"vip"` on different calls results in one stored tag, not two. |
| `size` | string | | Must exactly match one of this account's active company-size options — see §5 for the current list. |
| `revenue_size` | string | | Same rule as `size` — see §5. **Common mistake:** sending a number (e.g. `3`) or a bare numeric string instead of one of the label strings §5 returns — that's a type/value mismatch, not a valid shorthand. |
| `notes` | string | | |
| `status` | string | | `"active"` or `"archived"`, matched/stored case-insensitively (`"Active"` is accepted and normalized to `"active"`); defaults to `active`. |
| `legal_name`, `address`, `tax_id` | string \| null | | Printed on Quote and Contract PDFs if present. `tax_id` is saved with spaces and dashes removed (`"0-1055-55555-55-5"` is stored as `"0105555555555"`); a value with nothing left is stored as `null`. There's no other format check. **Deduped** together with `branch_code` (§12b). |
| `branch_code` | string \| null | | Branch number: exactly 5 digits, e.g. `"00000"` = head office. Send it as a string: a JSON number loses the leading zeros and is rejected with `400`. Surrounding spaces are trimmed, and `""` is stored as `null`. |
| `postal_code` | string \| null | | Exactly 5 digits, kept separate from `address`. Same string, trimming and blank rules as `branch_code`. |

`201 Created` returns the new Company (same shape as List's rows, minus `last_activity_at`). `422 Unprocessable Entity` for a missing `name`, an invalid `website`, a `branch_code`/`postal_code` that isn't 5 digits, or a `size`/`revenue_size`/`status` that doesn't match an active option/allowed value. `409 Conflict` if the website's domain, or the `tax_id` + `branch_code` pair, already belongs to a different Company (§12b). `400 Bad Request` for a field sent as the wrong JSON type — see [§13](#13-error-reference).

### `GET /api/v1/open/companies/:id` — Get

```
GET /api/v1/open/companies/42
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted — the Open API can't restore it; ask an Admin).

### `PUT /api/v1/open/companies/:id` — Update

Same body shape and validation as Create (`name` is required here too — an update can't blank it out). **Almost every field is replaced outright — an omitted field is cleared, not left unchanged.** There are two exceptions:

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

## 7. Contacts

### `GET /api/v1/open/contacts` — List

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

### `POST /api/v1/open/contacts` — Create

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

Every field is a **JSON string** except `company_id` (integer), `tags` (array of strings), and `is_primary` (boolean) — see [§6's note on wrong-type requests](#6-companies).

| Field | Type | Required | Notes |
|---|---|---|---|
| `company_id` | integer | ✅ | Must reference an existing Company's numeric `id` — not a string, not the company name. An id that names no Company is `422` (`fields.company_id: ["not_found"]`). |
| `name` | string | ✅ | |
| `email` | string | | A lenient email-format check (`someone@somewhere.tld`) — empty is fine, garbage is rejected (`422`). |
| `phone` | string | | A lenient check — digits, spaces, `+`, `-`, `(`, `)`, 6-20 chars; empty is fine. |
| `tags` | string[] | | Normalized/matched the same way as Company tags (§6). |
| `role_title` | string | | Must exactly match one of this account's active job-title options — see §5 for the current list. |
| `status` | string | | `"active"` or `"archived"`, matched/stored case-insensitively; defaults to `active`. |
| `is_primary` | boolean | | `true`/`false` JSON boolean. At most one Contact per Company can be primary — setting this on one automatically un-sets it on any other Contact of the same Company. |

`201 Created` on success. `422` if `company_id`/`name` is missing, `company_id` names no Company, `email`/`phone` isn't a valid format, or `role_title`/`status` doesn't match an active option/allowed value. `409 Conflict` if another Contact (in any Company) has the same email or phone; resend with `?allow_duplicate=true` to create it anyway (§12c). `400 Bad Request` for a field sent as the wrong JSON type (a string for `company_id`, a number for `is_primary`, etc.).

### `GET /api/v1/open/contacts/:id` — Get

```
GET /api/v1/open/contacts/101
X-API-Key: sk_live_...
```

### `PUT /api/v1/open/contacts/:id` — Update

Same body shape and validation as Create (`name` is required here too), with the same general rule as Company Update (an omitted field is cleared, not preserved) and **two exceptions** worth calling out explicitly:

- `company_id` — omit it (or send `0`) and the Contact keeps its current Company; it cannot be blanked out this way. A *changed* `company_id` must name an existing Company (`422`); resending the current one always works.
- `status` — same as Company: omit it (or send `""`) and the current status is kept.

Everything else, including **`is_primary`, is a true full replace** — this is the field most likely to bite you: omitting it (or sending `false`) on an update to an already-primary Contact will un-set `is_primary`, since the field has no "leave unchanged" default. Always send the Contact's current `is_primary` value explicitly if you're not deliberately changing it.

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

A Project belongs to a Company — unlike the staff app's own nested `POST /companies/:companyId/projects`, the Open API's Create takes `company_id` in the body instead of the path, since there's no company-scoped route segment here.

### `GET /api/v1/open/projects` — List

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
      "created_at": "2026-09-01T10:00:00Z",
      "updated_at": "2026-09-01T10:00:00Z",
      "created_by": 7,
      "updated_by": 7
    }
  ],
  "page": 1, "per_page": 20, "total": 1, "total_page": 1, "next": null, "prev": null
}
```

### `POST /api/v1/open/projects` — Create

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
| `status` | string | | One of `Not Started`, `In Progress`, `On Hold`, `Completed`, `Cancelled`. Defaults to `Not Started` when omitted. |
| `start_date` | string (RFC3339) | | Defaults to the current time when omitted. |
| `target_end_date`, `expected_proposal_date`, `expected_start_date` | string (RFC3339) \| null | | |
| `production_reference` | string \| null | | |
| `notes` | string | | |

`201 Created` on success. `404 Not Found` if `company_id` doesn't reference an existing Company. `422 Unprocessable Entity` if `company_id` or `name` is missing. `400 Bad Request` for a field sent as the wrong JSON type.

### `GET /api/v1/open/projects/:id` — Get

```
GET /api/v1/open/projects/7
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted).

### `PATCH /api/v1/open/projects/:id` — Update

Unlike Company/Contact's full-replace `PUT`, this is a **partial update** — only the fields you include in the body are changed; anything omitted is left as-is. `company_id` cannot be changed via Update.

```
PATCH /api/v1/open/projects/7
X-API-Key: sk_live_...
Content-Type: application/json

{ "status": "In Progress" }
```

`200 OK` on success. `404 Not Found` if the id doesn't exist.

## 9. Products

Products form a flat catalog — not scoped to any Company (the Company↔Product link, `CustomerProduct`, isn't exposed on the Open API).

### `GET /api/v1/open/products` — List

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

### `POST /api/v1/open/products` — Create

```
POST /api/v1/open/products
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "CRM Pro License", "category": "Software", "price": 12000 }
```

| Field | Type | Required | Notes |
|---|---|---|---|
| `name` | string | ✅ | |
| `category` | string | ✅ | Must exactly match one of this account's active product-category options. |
| `description` | string | | |
| `price` | number | | |
| `is_active` | boolean | | Defaults to `true` when omitted. |

`201 Created` on success. `422 Unprocessable Entity` if `name` is missing or `category` isn't an active option. `400 Bad Request` for a field sent as the wrong JSON type.

### `GET /api/v1/open/products/:id` — Get

```
GET /api/v1/open/products/3
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted).

### `PATCH /api/v1/open/products/:id` — Update

**Full replace of the catalog entry's own fields** (not a partial update like Project's above) — resend `name`/`category`/`description`/`price`/`is_active` even for fields you aren't changing. Deactivating a Product (the "remove from catalog" action) is just `is_active: false` here — there's no separate deactivate endpoint on the Open API.

```
PATCH /api/v1/open/products/3
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "CRM Pro License", "category": "Software", "price": 15000, "is_active": true }
```

`200 OK` on success. `404 Not Found` if the id doesn't exist. `422 Unprocessable Entity` if `name` is missing or `category` isn't an active option.

## 10. Prospects

The pre-Lead marketing funnel entity — not necessarily linked to a Company yet.

### `GET /api/v1/open/prospects` — List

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

### `POST /api/v1/open/prospects` — Create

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
| `source` | string | | Must exactly match one of this account's active Prospect-source options (a *separate* list from Lead's own sources — see §5-style discovery via `GET /admin/prospect-sources`, staff login only; not currently mirrored under `/open/options`). |
| `status` | string | | Must be an active Prospect stage. Defaults to `New` when omitted. **`"Converted"` can never be set directly** — that's system-managed via the staff app's Convert action, which isn't exposed on the Open API. |
| `notes` | string | | |
| `assigned_to` | integer \| null | | See §1's ownership note — a key acting as a Sales Rep can only assign to themselves. |
| `tags` | string[] | | |
| `business_unit` | string \| null | | `"Project"` or `"Product"`. |
| `business_unit_item` | string \| null | | |

`201 Created` on success. `422 Unprocessable Entity` for a missing `name`, an invalid `email`, a `source`/`status`/`business_unit` that isn't valid, an `assigned_to` that isn't an active sales-role user (§1), or an attempt to set `status: "Converted"` directly. `403 Forbidden` if `assigned_to` names someone other than the key's own owner while acting as a Sales Rep or Marketing user. `409 Conflict` if another Prospect has the same email or phone, unless `?allow_duplicate=true` (§12c).

### `GET /api/v1/open/prospects/:id` — Get

```
GET /api/v1/open/prospects/55
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted).

### `PUT /api/v1/open/prospects/:id` — Update

Same body shape and validation as Create — a **full replace**, same as Company/Contact's Update: an omitted field is cleared, not left unchanged.

```
PUT /api/v1/open/prospects/55
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "Riley Chen", "email": "riley@example.com", "source": "Social Media", "status": "Engaging" }
```

`200 OK` on success. `403 Forbidden` if the key's owner doesn't own this Prospect (Sales Rep) or is reassigning it to someone else. `404 Not Found` if the id doesn't exist.

## 11. Leads

Leads are Sales's own pipeline entity — created directly, or via a Prospect conversion in the staff app (not exposed here).

### `GET /api/v1/open/leads` — List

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

### `POST /api/v1/open/leads` — Create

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
| `source` | string | | Must exactly match one of this account's active Lead-source options — see §5's `GET /open/options` for `industries`/`sizes`/`revenue_sizes`/`job_titles` only; Lead source itself isn't in that list yet, use `GET /admin/lead-sources` (staff login) to discover it. |
| `status` | string | | Defaults to `New` when omitted. |
| `notes` | string | | |
| `assigned_to` | integer \| null | | See §1's ownership note. If omitted entirely, the Lead is auto-assigned round-robin among active Sales Reps by current open-record load — same as the staff app's own Create. |
| `classification` | string | | Only `"sql"` is honored as an explicit override; any other value (including omitted) is auto-computed from the Lead's score. |
| `business_unit` | string \| null | | `"Project"` or `"Product"`. |
| `business_unit_item` | string \| null | | |

`201 Created` on success. `422 Unprocessable Entity` for a missing `name`, invalid `email`, invalid `source`/`business_unit`, or an `assigned_to` that isn't an active sales-role user (§1). `403 Forbidden` if `assigned_to` names someone other than the key's own owner while acting as a Sales Rep or Marketing user. `404 Not Found` if `company_id` names no Company. `409 Conflict` if another Lead has the same email or phone, unless `?allow_duplicate=true` (§12c).

### `GET /api/v1/open/leads/:id` — Get

```
GET /api/v1/open/leads/88
X-API-Key: sk_live_...
```

`404 Not Found` if the id doesn't exist (or was soft-deleted).

### `PUT /api/v1/open/leads/:id` — Update

Same body shape and validation as Create — a **full replace**, except the lead-scoring fields `job_title`, `is_decision_maker`, `location`, `budget_identified` and `sales_ready`, which keep their stored values when omitted. `classification: "sql"` (or `sales_ready: true`) marks the Lead Sales Ready; `sales_ready: false` clears the mark. `score`, `score_band` and the other score fields are computed by the server and ignored if sent. Resending the Lead's current `source` is always accepted, even when it isn't an active Lead source (a Lead converted from a Prospect can carry a Prospect source); only a changed `source` must be an active one.

```
PUT /api/v1/open/leads/88
X-API-Key: sk_live_...
Content-Type: application/json

{ "name": "Jordan Lee", "email": "jordan@example.com", "source": "Referral", "status": "Contacted" }
```

`200 OK` on success. `403 Forbidden` if the key's owner doesn't own this Lead (Sales Rep) or is reassigning it to someone else. `404 Not Found` if the id doesn't exist.

### `POST /api/v1/open/leads/:id/events` — Record a signal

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

## 11a. Deal payment schedules (read-only)

A Deal's payment schedule is its list of planned **installments** (payment milestones): an amount and a due date each, defined before the money arrives. Each one comes back with a `status` worked out from the payments actually recorded on the Deal. Payments are applied to the earliest-due installments first, and no status is stored.

To get a customer's payment milestones: list their Projects (`GET /open/projects?company_id=42`, §8), then call this endpoint with each Project's non-null `deal_id`.

### `GET /api/v1/open/deals/:dealId/payment-installments` — List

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

## 12. Avoiding duplicates (idempotent retries + Company dedupe)

This CRM is the source of truth other internal systems sync this data through, so an accidental duplicate isn't just clutter here — it propagates to everything reading from it. Three independent safeguards:

### 12a. `Idempotency-Key` — safe retries

A network timeout or a dropped response leaves you not knowing whether your `POST` actually went through. Send an `Idempotency-Key` header (any string you generate — a UUID per logical operation is typical) on any `POST /open/*` Create endpoint (companies, contacts, projects, products, prospects, leads), and retrying with the *same* key + the *same* request body replays the original response instead of creating a second row:

```
POST /api/v1/open/companies
X-API-Key: sk_live_...
Idempotency-Key: 6b1b6e6a-2f7a-4b3e-9c1a-7e8f2a1b9c3d
Content-Type: application/json

{ "name": "Acme Corp" }
```

- **Same key, same body, retried** → the original `201` (or `422`/etc.) response is returned again verbatim; no new row is created.
- **Same key, a DIFFERENT body** → `409 Conflict` — you've reused a key for two different requests, which is rejected outright rather than silently picking one.
- **A request with that key still in flight** (you fired two copies at once) → `409 Conflict` on whichever one loses the race, rather than both proceeding.
- **No `Idempotency-Key` header at all** → no replay protection; it's opt-in.

Idempotency keys are scoped per API key and stay valid for replay for 24 hours after the original attempt — a truly new call should use a fresh key value (don't reuse one across unrelated operations).

### 12b. Company dedupe on Create/Update: website domain, tax ID + branch

Independent of idempotency keys: `POST /open/companies` (and `PUT` when changing `website`) checks whether the website's domain already belongs to a *different*, existing Company — `https://acme.com`, `http://www.acme.com/about`, and `acme.com` all normalize to the same domain. If it does, you get `409 Conflict` naming the existing Company's id instead of a second row being silently created:

```json
{ "error": { "code": "CONFLICT", "message": "A company with this website already exists (id 42, \"Acme Corp\")" } }
```

On a `409` here, `GET`/`PUT` the existing id rather than retrying Create — that's almost certainly the same real-world company your system already has under a different name/spelling. A Company with no `website` (or one whose domain doesn't already exist elsewhere) is unaffected.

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

**Projects and Products have no dedupe** — only the Idempotency-Key safeguard above protects those from a retried Create.

## 13. Error reference

Every error follows the same envelope:

```json
{ "error": { "code": "VALIDATION_ERROR", "message": "name is required", "fields": { "name": ["required"] } } }
```

`fields` is only present on `422` responses. A `400` (wrong JSON type / unparseable body) looks like this instead — no `fields` map, and the message doesn't name the offending field, so double-check every field's type against §6-§11's field tables when you see it:

```json
{ "error": { "code": "BAD_REQUEST", "message": "Invalid request body" } }
```

| Status | `code` | When |
|---|---|---|
| 400 | `BAD_REQUEST` | Request body isn't valid JSON, or a field's JSON type doesn't match what's expected (e.g. `revenue_size` sent as a number instead of a string, `company_id` sent as a string instead of a number, `tags` sent as a single string instead of an array). This happens *before* any field-level validation runs, so the response has no `fields` map — check every field's type against the tables in [§6](#6-companies) through [§11](#11-leads). |
| 401 | `UNAUTHORIZED` | Missing/invalid/revoked API key |
| 403 | `FORBIDDEN` | The key's owner is a Production user calling Companies, Contacts, Leads, Prospects or Deals; or the key's owner (a Sales Rep or Marketing user) tried to create/update/assign a Prospect or Lead they don't own — see §1's ownership note; or read a payment schedule on a Deal assigned to someone else, or the owner is a Production user (§11a) |
| 404 | `NOT_FOUND` | The record id doesn't exist — or, on Project Create, `company_id` doesn't reference an existing Company, or on a payment schedule read, the Deal doesn't exist |
| 409 | `CONFLICT` | A Company's website domain, or its `tax_id` + `branch_code` pair, already belongs to a different Company (§12b); a new Contact/Prospect/Lead's email or phone matches an existing one (§12c, with `fields` and `duplicate_of`); or an `Idempotency-Key` was reused with a different body, or while its original request is still in flight (§12a) |
| 422 | `VALIDATION_ERROR` | An unparseable `updated_since`, missing required field, invalid `website`/`email`/`phone` format, a Company `branch_code`/`postal_code` that isn't 5 digits, invalid `status`, a `size`/`revenue_size`/`role_title`/`category`/`source`/`business_unit` that isn't a valid/active option, a Contact `company_id` naming no Company, or an `assigned_to` that isn't an active sales-role user |
| 429 | `TOO_MANY_REQUESTS` | Over 300 requests/minute on this key |
| 500 | `INTERNAL_ERROR` | Unexpected server error — safe to retry (pair with an `Idempotency-Key`, §12a, on a Create so a retry after a `500` can't double-create) |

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
```

## 15. FAQ

**Does a Project have work milestones?** No. A Project is a summary record (status and dates) with no tasks or milestones, by design (FR-CRM-071). Payment milestones are available per Deal, §11a.

**Can I delete a record through this API?** No — Open API scope is create/read/update only, on Company/Contact/Project/Product/Prospect/Lead. Ask an Admin to do it through the staff app.

**Can my key see other resources (Deals, Customer-Products, …)?** No — only `/open/companies`, `/open/contacts`, `/open/projects`, `/open/products`, `/open/prospects`, `/open/leads`, `/open/deals/:dealId/payment-installments` (read-only, §11a), and `/open/options` accept `X-API-Key`; every other route still requires the staff Bearer-JWT login. There's also no Convert endpoint (Prospect→Lead, Lead→Deal) on the Open API — that's staff-app only.

**Can my key see/modify records another integration created?** Yes for Company/Contact/Project/Product — see §1: there's no per-key data partition. For Prospect/Lead, every key can *see* all of them, but a key acting as a Sales Rep can only *create/update* records assigned to that rep or unassigned (§1); a key acting as Admin/Sales Manager can modify any of them. Deal payment schedules are the one read that is owner-scoped (§11a).

**What happens if the staff user my key acts as gets deactivated?** The key stops working immediately (within the 30s cache window) — reactivate that user or point the key at a different `owner_user_id` (issue a new key; a key's owner can't be changed after creation).

**Is there a sandbox/test key?** Not currently — every key acts against the same live data as the staff app it's paired with.

**How do I tell which requests came from a given key?** `GET /admin/api-keys/:id/logs` (Admin, staff login — §2) lists that key's write history.

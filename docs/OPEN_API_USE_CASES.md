# Open API — Use cases by system

How to connect the three systems this CRM feeds: the **expense system**, the **marketing system** and the **operations team's project management system**. For each one: what to set up, which endpoints and webhooks it uses, and the flows step by step.

The CRM calls Prospects **Potential Customers**; the API keeps the `prospect` names (`/open/prospects`, `prospects:write`, `prospect.converted`), so the steps below use those.

The reference for every endpoint (fields, errors, limits) is [`OPEN_API_GUIDE.md`](OPEN_API_GUIDE.md); section numbers below (§…) point there.

---

## Before you start (every system)

1. **One key per system.** An Admin issues it with the system's preset (§2b, §2c):

   ```
   POST /api/v1/admin/api-keys
   Authorization: Bearer <admin's JWT>

   { "name": "Expense system", "owner_user_id": 7, "preset": "expense" }
   ```

   Store the returned `key` in that system's secret store. Check it with `GET /open/me`.

2. **Choose the owner deliberately.** The key acts as its owner, and the owner's role still applies on top of the scopes:

   | Owner role | Can | Can't |
   |---|---|---|
   | Admin / Sales Manager | Everything the scopes allow, including all reports and every Deal's payment schedule | — |
   | Sales Rep / Marketing | Read all records in scope; write Prospects/Leads/Tasks that are the owner's own or unassigned | Six of the seven reports; payment schedules of other people's Deals |
   | Production | Projects (status and production reference only), Products (read), Tasks, Activities | Companies, Contacts, Prospects, Leads, Deals |

   Product catalog writes (`products:write`) also need an **Admin** owner.

   Use a dedicated staff account per integration (e.g. "Expense Integration", role Sales Manager) so its changes are easy to tell apart in the CRM's history.

3. **Register webhooks** for the events the system reacts to (§11j), and verify every delivery's signature.

4. **Map ids with external refs** (§11g) instead of keeping a mapping table: `PUT /open/external-refs` with your system name.

5. **Creating a Company from a Thai tax ID?** Call `GET /open/companies/registry-lookup?tax_id=` first (§6). It returns the official DBD registry record to fill the Company with, and `existing_companies` to link to instead of creating a duplicate.

6. **Keep a nightly catch-up sync** with `updated_since` (§11i) in case a webhook was missed while your receiver was down.

| | Expense | Marketing | Operations |
|---|---|---|---|
| Preset | `expense` | `marketing` | `operations` |
| Suggested owner | Sales Manager (finance integration user) | Marketing user, or Sales Manager for all reports | Sales Manager (needs Deal data) |
| Writes to CRM | External refs only | Prospects, Leads, Contacts, Companies, consent, lead events, Campaigns | Projects, Tasks, Activities, customer-product status |
| Key webhooks | `deal.won`, `payment.*`, `contract.updated`, `project.created` | `prospect.converted`, `lead.converted`, `deal.won`, `deal.lost` | `deal.won`, `project.*`, `contract.updated`, `task.*` |

---

## 1. Expense system

The expense system keeps the expenses; the CRM supplies the revenue side (Deals, quotes, contracts, payments) so costs can be booked against a sale and compared with what it earns. The CRM stores no expense records.

**Key:** preset `expense` — read-only Companies, Contacts, Projects, Products, Deals (with quotes and contracts), payments and schedules, users, reports; external refs.
**Owner:** an Admin or Sales Manager account, so it can read every Deal's payment schedule and the outstanding-balance report.
**Webhooks:** `deal.won`, `deal.updated`, `contract.updated`, `payment.created`, `payment.updated`, `payment.deleted`, `project.created`.

### 1.1 Open a cost centre when a Deal is won

*Trigger:* `deal.won` webhook.

1. Read the Deal: `GET /open/deals/:id` — company, value, owner, business unit.
2. Read what was sold: `GET /open/deals/:id/quotes` — the accepted quote's line items and totals are the budget.
3. Read the contract term: `GET /open/deals/:id/contracts` — status and end date.
4. Create the cost centre / job in the expense system, then remember the link:

   ```
   PUT /open/external-refs
   { "system": "expense", "resource_type": "deal", "resource_id": 19, "external_id": "JOB-2026-0042" }
   ```

5. If operations opens a Project for it (`project.created` with that `deal_id`), map the Project too so costs can be split by project.

### 1.2 Book an expense against a sale

1. The user picks the customer or job in the expense system. To search CRM records directly: `GET /open/deals?search=<title>&status=won` or `GET /open/companies?search=<name>`.
2. Resolve the CRM Deal from your job id: `GET /open/external-refs?system=expense&resource_type=deal&external_id=JOB-2026-0042`.
3. Attribute the claimant: `GET /open/users` and match by email to get the CRM user (e.g. to check they are the Deal's `assigned_to`).

### 1.3 Profitability: revenue vs cost per Deal

For each mapped Deal:

- Contracted revenue: the Deal's `value` (or the accepted quote's total).
- Received so far: `GET /open/deals/:id/payments` → `total_paid`, `total_wht`, `total_settled`.
- Still to come: `GET /open/deals/:id/payment-installments` → each installment's `status` (`paid`, `partial`, `overdue`, `upcoming`).
- Compare with expenses booked against that job in the expense system.

### 1.4 Keep receivables in step

*Triggers:* `payment.created`, `payment.updated`, `payment.deleted`.

Update the job's received amount from the payload (or re-read `GET /open/deals/:id/payments`). For a company-wide view, `GET /open/reports/outstanding-balance` lists every won Deal with money still owed.

### 1.5 Nightly catch-up

```
GET /open/deals?updated_since=<last run start>&sort=updated_at&per_page=100
GET /open/projects?updated_since=<last run start>&sort=updated_at&per_page=100
```

Page through both, refresh anything mapped, and save this run's start time.

---

## 2. Marketing system

The marketing system captures and nurtures people as Potential Customers (Prospects) before they are sales-ready, then hands them to Sales and learns which channels produce revenue.

**Key:** preset `marketing` — read/write Companies, Contacts, Prospects, Leads, Campaigns; read Products, users, reports; external refs.
**Owner:** a Marketing account. It can create Prospects and Leads and edit those assigned to it or unassigned. Use a Sales Manager account instead if the marketing system needs the Lead-source and source-performance reports (Marketing can only read Prospect-source conversion).
**Webhooks:** `prospect.converted`, `lead.created`, `lead.updated`, `lead.converted`, `deal.won`, `deal.lost`, `campaign.created`.

### 2.1 Capture a form submission

1. Read valid values once a day: `GET /open/options` → `prospect_sources` (same as `lead_sources`), `prospect_stages`, `lead_sources`.
2. Create the Prospect, with an `Idempotency-Key` so a retry can't duplicate it:

   ```
   POST /open/prospects
   Idempotency-Key: <form submission id>
   { "name": "Riley Chen", "email": "riley@example.com", "source": "Marketing Campaign", "tags": ["webinar-dec"] }
   ```

3. `409` with `duplicate_of` means the person is already there: update that record instead (`GET` then `PUT /open/prospects/:id`).
4. Map your contact id: `PUT /open/external-refs { "system": "marketing", "resource_type": "prospect", ... }`.
5. Record the consent given on the form (§2.2).

Sales-ready submissions (e.g. "talk to sales") can go straight to `POST /open/leads`. Leave `assigned_to` out and the Lead is auto-assigned to a Sales Rep.

### 2.2 Keep opt-ins and opt-outs in sync

- On opt-in or unsubscribe in the marketing system:

  ```
  PUT /open/prospects/:id/consent   (or /open/leads/:id/consent, /open/contacts/:id/consent)
  { "marketing_consent": false, "source": "unsubscribe_link" }
  ```

- Before building an audience, only take people who agreed: `GET /open/leads?marketing_consent=true`, `GET /open/contacts?marketing_consent=true`.
- Consent moves with the person when a Prospect becomes a Lead, and a later edit of the record can't overwrite it.

### 2.3 Feed engagement into lead scoring

When a known Lead opens an email, visits pricing or requests a demo:

```
POST /open/leads/:id/events
Idempotency-Key: <your event id>
{ "type": "pricing_page_visit", "occurred_at": "2026-12-01T09:30:00+07:00" }
```

The Lead is rescored at once. Read the result with `GET /open/leads/:id` (`score`, `score_band`) or `GET /open/leads/:id/score-breakdown`. Event types are in `lead_event_types` in `/open/options`.

### 2.4 Nurture Potential Customers and hand them to Sales

1. Move the Potential Customer along as it engages: `PATCH /open/prospects/:id/status { "status": "Nurturing" }`.
2. When it qualifies, hand it to Sales:

   ```
   POST /open/prospects/:id/convert
   Idempotency-Key: <id>
   { "lead": { "assigned_to": 7 } }
   ```

   The response has the new Lead, Company and Contact; map the Lead's id. (`prospects:write` and `leads:write`, both in the preset.)

### 2.5 Run a campaign with sales follow-ups

1. `POST /open/campaigns { "name": "Q1 win-back", "type": "win_back" }`.
2. Choose targets, e.g. dormant customers: `GET /open/companies?stale_days=180&has_won_deal=true`.
3. Create the follow-up Tasks for Sales: `POST /open/campaigns/:id/tasks { "targets": [...], "title": "Win-back call", "due_date": "...", "assigned_to": 7 }`. This needs `tasks:write`, which the marketing preset doesn't include; add it when issuing the key: `{ "preset": "marketing", "scopes": ["tasks:write"] }`.
4. Track it: `GET /open/campaigns/:id/progress`.

### 2.6 Closed-loop attribution

- `lead.converted` → the Lead became a Deal: mark the contact as an opportunity.
- `deal.won` / `deal.lost` → record revenue or loss against the original source and campaign (follow `lead.converted`'s `lead_id` → Lead → `prospect_id`).
- Periodic reports: `GET /open/reports/prospect-source-conversion`, and with a Sales Manager owner `GET /open/reports/lead-source-conversion` and `/source-performance`.

---

## 3. Operations team project management

Operations delivers what Sales sold. It needs the scope, contract and payment plan of each won Deal, and Sales needs to see delivery progress back in the CRM.

**Key:** preset `operations` — read Companies, Contacts, Products, Deals (with quotes and contracts), payment schedules, attachments; read/write Projects, Tasks, Activities, customer-product status; users, reports; external refs.
**Owner:** a Sales Manager account, so the key can read Deals, Companies and Contacts. A Production-owned key gets `403` on those and can only change a Project's status and production reference. Use one only if operations never needs Deal data.
**Webhooks:** `deal.won`, `project.created`, `project.updated`, `contract.updated`, `task.created`, `task.updated`, `task.completed`.

### 3.1 Kick off delivery when a Deal is won

*Trigger:* `deal.won` (or `project.created` if Sales creates the Project).

1. `GET /open/deals/:id` — customer, value, owner.
2. `GET /open/deals/:id/quotes` — the accepted quote's line items are the scope of work.
3. `GET /open/deals/:id/contracts` — signed status and term; `GET /open/attachments?related_type=deal&related_id=:id` for the signed document and specs.
4. `GET /open/companies/:companyId` and `GET /open/contacts?company_id=:companyId` — site and people (the primary contact has `is_primary: true`).
5. `GET /open/deals/:id/payment-installments` — payment milestones, to line delivery milestones up with billing.
6. Find or create the CRM Project: `GET /open/projects?company_id=:companyId`, else

   ```
   POST /open/projects
   Idempotency-Key: <deal id>
   { "company_id": 42, "deal_id": 19, "name": "Website revamp", "target_end_date": "2027-03-31T00:00:00+07:00" }
   ```

7. Create the project in the operations tool and map it: `PUT /open/external-refs { "system": "ops", "resource_type": "project", "resource_id": 7, "external_id": "OPS-118" }`.

### 3.2 Report progress back to Sales

- Status changes: `PATCH /open/projects/:id { "status": "In Progress" }` (`On Hold`, `Completed`, `Cancelled`). Sales sees it on the Project, and a `project.updated` webhook goes to anyone subscribed.
- Notable events (site visit, go-live, issue): `POST /open/activities { "type": "note", "subject": "Go-live done", "related_type": "deal", "related_id": 19 }` — it shows on the Deal's timeline in the CRM.
- Per-product delivery or installation status: `GET /open/companies/:companyId/products`, then `PATCH /open/customer-products/:id { "status": "...", "end_date": "..." }`.

### 3.3 Share action items with Sales

- When operations needs something from the salesperson (sign-off, change request): `POST /open/tasks { "related_type": "deal", "related_id": 19, "title": "Get sign-off on phase 1", "due_date": "...", "assigned_to": <deal owner> }`. Find user ids with `GET /open/users`.
- Mark it done when resolved: `PATCH /open/tasks/:id/toggle`.
- Follow tasks Sales assigns to operations with the `task.*` webhooks, or `GET /open/tasks?assigned_to=<ops user>&status=pending`.
- Map tasks to your tickets with external refs (`resource_type: "task"`).

### 3.4 Watch for late projects

`GET /open/reports/projects-at-risk` lists Projects past their target end date that aren't completed or cancelled, with days overdue.

### 3.5 Nightly catch-up

```
GET /open/projects?updated_since=<last run start>&sort=updated_at
GET /open/tasks?updated_since=<last run start>&sort=updated_at
GET /open/deals?status=won&updated_since=<last run start>
```

---

## What the Open API doesn't do

- **No deletes** of CRM records, and no trash/restore or bulk actions.
- **No Deal writes**: creating or editing Deals, quotes, contracts or payments stays in the staff app. Lead → Deal conversion too.
- **No expense data** in the CRM: expenses stay in the expense system, linked to CRM records through external refs.
- **No per-key data partition**: a key sees every record of the types its scopes cover, not only ones it created (§1).

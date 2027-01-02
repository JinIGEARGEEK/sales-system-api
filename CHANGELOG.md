# Changelog

Notable changes to this API, newest first. Dates are merge dates on `main`. See `biz_spec/api-system-spec.md` for the current contract these changes feed into.

Entries before this file existed are reconstructed from git/PR history: going forward, add an entry here in the same PR that ships the change.

## Unreleased: from brief to quote, and changes after Won

- **Added:** a project brief shared by a Lead and the Deal it becomes, `GET`/`PUT /leads/:id/brief` and `/deals/:id/brief`. Merging Leads keeps it. Spec §7.11.
- **Added:** a man-day estimate per Deal, `GET`/`PUT /deals/:id/estimate`, priced from the Admin's rate card, `/estimate-roles`. A saved estimate keeps its rates until asked for the new ones. What a day costs goes only to Admins and Sales Managers.
- **Added:** change requests on a Won Deal, `/deals/:dealId/change-requests` and `/change-requests/:id` with `approve` and `cancel`. An approved one adds its installment.
- **Added:** case studies, `/case-studies`, and the ones that fit a Deal, `GET /deals/:id/case-studies`.
- **Changed:** what a customer owes includes approved change requests: the outstanding balance report (new `change_request_amount`), the payment schedule limit and the overpayment check. Deal value and won revenue are unchanged.
- **Rules contract:** new `scoping` section.
- **Migration:** five new tables, by `AutoMigrate`. **Deploy this API before the frontend.** Estimates need day rates first (CRM Settings, Day rates).
- **Tests:** `tests/scoping_test.go`. `tests/dashboard_date_validation_test.go` no longer depends on the year being 2026.

## Unreleased: signals you can trust

- **Added:** activity type `line` (a LINE chat), also on `/open/activities`. It counts as first contact with a Lead (`lead_status`), and lead scoring has the field `activity_line` with a default criterion, "LINE chat logged" (+5). An existing install keeps its own criteria: add one there to give it points. Chats logged as notes before this stay notes.
- **Added:** `pipeline_coverage` in `GET /dashboard/summary`: this quarter's open Deals against what is left of the target, judged by the last 12 months' win rate (3x while fewer than 10 Deals have closed). Company-wide, whatever the filters. The old `pipeline_coverage_ratio` is unchanged. Spec §9.
- **Changed:** the weekly pipeline digest no longer needs SMTP. Active Admins and Sales Managers get it in the bell (new notification kind `weekly_digest`, figures in the new `data`), and by email too when SMTP is configured. `POST /admin/weekly-digest/test` works without SMTP and then answers `sent_to: ""` instead of `422`. Spec §7.8, §8.7.
- **Rules contract:** `activity_line` in the lead scoring fields.
- **Migration:** nullable `notifications.data`, by `AutoMigrate`. **Deploy this API before the frontend.** Where the digest was never sent for lack of SMTP, the first hourly check after the deploy sends last week's.
- **Tests:** `internal/handlers/dashboard_coverage_internal_test.go`, `tests/dashboard_coverage_forecast_test.go`, `tests/weekly_digest_test.go`, `tests/lead_first_contact_test.go`, `internal/scoring/scoring_test.go`.

## Unreleased: Marketing mode, less work by hand

- **Added:** alerts, in-app only (spec §7.10 "Alerts"): `content_idea_received` (Sales sent an idea in), `content_request_dropped` (your idea was dropped, `body` is the reason), `content_card_ready` (the maker handed in the file), and three from a new background job: `content_post_due` (a post's time has come), `content_card_overdue` (once per due date, from 09:00) and `content_results_due` (one a week per person, from Monday 09:00). Who hears is decided in `internal/contentalert`.
- **Added:** `drop_reason` on a content card, sent with `stage: "dropped"`, cleared when it is restored, and shown to the sender in `GET /marketing/idea-requests`.
- **Added:** `repeat` on a content card (`none`, `weekly`, `biweekly`, `monthly`): once it is posted the next one is added at script and carries the repeat on.
- **Added:** `caption_ending` per channel in `/marketing/settings` (omitted on `PUT` = kept).
- **Added:** `work.posts_due` in `GET /marketing/insights`, and `open_posts=true` on `GET /marketing/contents` (cards with a post still to go out or failed).
- **Rules contract:** `marketing.repeats`, `max_reason_length`, `max_caption_ending_length`, and `caption_ending` in `default_channels`.
- **Migration:** nullable or defaulted columns only, by `AutoMigrate`. **Deploy this API before the frontend.** On the first run the job announces only posts due in the last 48 hours and cards late by up to 7 days, and sends that week's results reminder.
- **Tests:** `internal/notifier/content_reminders_test.go`, `tests/marketing_automation_test.go`.

## 2026-12-30: First contact with a Lead, and alerts that clean up after themselves

- **Added:** alert Tasks close themselves. A Task created by a notification rule becomes `done` with the new `auto_closed_at` once its reason is gone (the Deal moved, the quote was accepted, the installment was paid), checked on the 15-minute rules pass and right after the write that settles it (`internal/alerts`). It sends `task.updated` and `task.completed` and marks its notification read, like a manual completion. Reopening such a Task clears `auto_closed_at` and keeps it open. Spec §7.6.
- **Added:** rule type `lead`: a new Lead with nothing logged on it. The owner gets a Task, and with `owner_and_managers` the Sales Managers get the new notification kind `lead_uncontacted` 2 days later (straight away for a Lead without an active owner). Spec §8.8.
- **Added:** rule type `deal_close_date`: an open Deal whose expected close date has passed, once per date.
- **Added:** both are seeded, active, at 1 day ("New lead not contacted", "Close date passed") when no rule of that type exists. They only look back 14 and 30 days past the threshold, so the first start doesn't alert on everything old.
- **Changed:** the `deal` idle rule counts activities logged on the Deal, not only stage changes, and can fire again in the same stage after another activity. Alerts already sent still hold for Deals nothing has happened on since.
- **Changed:** the `quote` rule skips a Deal that isn't open, and the `contract` and `payment_installment` rules skip a Lost Deal.
- **Changed:** `POST /activities` (and `/open/activities` when the key also has `leads:write`) with a call, email or meeting on a Lead in its first status moves it to the next one, under the same access rules and with the same side effects as `PATCH /leads/:id/status`. The `201` body then has `lead_status`.
- **Added:** `lead_id`/`lead_name` on `GET /notification-log` rows of the `lead` type.
- **Added:** optional `status` in the `PATCH /tasks/:id/toggle` body (also on `/open/tasks`): go to that status, and do nothing when the Task is already there. Without it the call flips as before.
- **Migration:** `tasks.notification_log_id`, `tasks.auto_closed_at` (nullable) and `notification_logs.entity_type` (defaulted), by `AutoMigrate`. Alert Tasks from before this aren't linked and stay open until someone completes them. **Deploy this API before the frontend.**
- **Tests:** `internal/alerts/alerts_test.go`, `internal/notifier/follow_up_rules_test.go`, `tests/alert_tasks_test.go`, `tests/lead_first_contact_test.go`, `cmd/api/seed_rules_test.go`.

## 2026-12-30: Marketing mode, working with Sales

- **Added:** an idea sent to Marketing from a record, `POST /marketing/idea-requests` (`GET` lists the caller's own). It lands on the content board with `requested_by`, `related_type`/`related_id`, and the sender gets `content_request_posted` when its first post goes live. Spec §7.10 "With Sales".
- **Added:** `GET /marketing/shared-content` (live posts with an address, for passing on to a customer) and `GET /marketing/post-options` (the "came from this post" picker). Both for Sales roles too.
- **Added:** `GET /marketing/handover` (what became of the Potential Customers Marketing converted: open, won, turned down and why) and `GET /marketing/content-leads` (leads, deals and won value by post).
- **Added:** notification kind `lead_assigned` (`lead_id`, `related_type: "lead"`): someone else gave you a Lead, by converting a Potential Customer, creating it or changing its owner. A bulk reassign and giving yourself a Lead don't send it.
- **Added:** `content_card_id` on Prospect, Lead and Deal, next to `ad_campaign_id` and with the same rules: optional, omitted on `PUT` = kept, copied by both conversions. A `utm_campaign` of `post-<card id>` links the record by itself, on the Open API too (`docs/OPEN_API_GUIDE.md` §10, §11).
- **Added:** `PUT /marketing/posts/:id/results` records a post's numbers on its card. They are the same `social_posts` row Analytics reads (`content_post_id`), and an import or a typed-in result with the same address finds the card. `ContentPost` gains `results` and `results_due` (7 to 60 days after going out with no numbers), `GET /marketing/contents` takes `results_due=true`, and insights gain `work.results_due`.
- **Added:** `website_url` in `/marketing/settings`, the page tracked links open.
- **Rules contract:** `marketing.results` gains `results_due_days` and `results_due_until_days`; new `marketing.links`.
- **Migration:** nullable or defaulted columns only, by `AutoMigrate`. **Deploy this API before the frontend.**
- **Tests:** `tests/marketing_sales_test.go`.

## 2026-12-30: Marketing mode

- **Added:** `/marketing/*` for the frontend's Marketing mode: a content board (`/marketing/contents`, stages idea to posted, hand-off to a video or graphics maker, due dates per stage), a post schedule per social channel (`PUT`/`DELETE .../schedule`, `PATCH /marketing/posts/:id`), social results typed in or imported (`/marketing/social-posts`, `/marketing/social-stats`), one endpoint for the overview and analytics (`GET /marketing/insights`), and research (`/marketing/competitors`, `/trends`, `/hooks`). Nothing calls or publishes to a social platform. Spec §7.10.
- **Roles:** Admin, Sales Manager and Marketing; Operation reads the content board and works on its own cards in production (`models.MarketingRoles`, `models.MarketingContentRoles`).
- **Added:** `ad_spends` gains nullable `impressions`, `reach` and `clicks`, accepted by `PUT /ad-campaigns/:id/spend` and the spend import (both optional: older callers work unchanged). `GET /reports/ad-performance` adds them with `ctr`, `cpc`, `cpm` and `frequency`; its CSV export gains the same columns at the end. New `GET /reports/ad-performance/monthly`.
- **Added:** notification kind `content_card_assigned` (`content_card_id`, `related_type: "content_card"`).
- **Rules contract:** new `marketing` section, `roles.marketing` and `roles.marketing_content`.
- **Migration:** ten new tables and four nullable columns, all by `AutoMigrate`; nothing existing changes. **Deploy this API before the frontend.** A fresh development database also gets sample marketing data.
- **Tests:** `internal/marketing/marketing_test.go`, `tests/marketing_content_test.go`, `tests/marketing_results_test.go`.

## Unreleased: A database failure is no longer a 401

- **Fixed:** when the database couldn't answer, the token check returned `401 Invalid or expired token`, so the frontend signed the user out although their token was fine. `RequireAuth`, the forced-password-change gate and `RequireAPIKey` now answer `503 SERVICE_UNAVAILABLE`; so do `POST /auth/login` (was `401 Invalid email or password`), `POST /auth/google` (was `403 GOOGLE_ACCOUNT_NOT_REGISTERED`), `GET /auth/me` and `POST /auth/change-password` (were `404`). A missing user or key is unchanged.
- **Effect on integrations:** an outage no longer counts as refused API keys, so it can't get a caller's IP blocked for 10 minutes.
- **Tests:** `internal/middleware/auth_outage_test.go`.

## Unreleased: Rich-text notes on Lead, Potential Customer and Company

- **Changed:** `notes` on **Lead**, **Potential Customer (Prospect)** and **Company** now accepts and stores sanitized HTML in the existing column/JSON key (no migration), through the same sanitizer as Task `description` (`cleanRichField`, generalized from `cleanDescription`). It applies to `POST`/`PUT /leads|prospects|companies` and so to `PATCH` (which runs the PUT). Optional field: an empty editor body (`<p></p>`) stores `""`; only the 20000-byte raw cap applies (`422 notes too_long`); resending the unchanged stored value is always accepted, so an old long plain note never blocks another edit. Older rows stay plain text; reads return stored values unchanged.
- **Unchanged:** Deal, Contact, Quote (`notes` print on the PDF), Project and Ad Campaign `notes` stay plain text.
- **Export:** the Companies CSV `Notes` column is the plain-text view (`utils.HTMLToText`).
- **Merge:** Lead and Company merge fill `notes` from a duplicate by copying the stored value as is (already sanitized). Conversions (Prospect to Lead, Lead to Deal) do not copy `notes`.
- **Frontend:** render these notes with the rich-text component (plain text still shows with line breaks) and edit them with the editor. **Deploy this API before the frontend** change that switches the editor on.
- **Tests:** `tests/rich_text_notes_test.go` (`TestRichText_RecordNotes`).

## Unreleased: Rich-text notes (sanitized HTML)

- **Changed:** two description fields join them: `Task.description` (`POST /tasks`, `PATCH /tasks/:id`, `POST /campaigns/:id/tasks`, `POST /open/tasks`) and Team Board card `description` (`POST`/`PATCH /team-board/cards`; a recurrence copy carries the stored value). Same sanitizer; they are optional, so an empty editor body (`<p></p>`) stores `""`, and there is no plain-text limit, only the 20000-byte raw cap (422 `description` `too_long`; resending the unchanged stored value is always accepted). `GET /tasks?search=` and `GET /team-board/cards?q=` strip tags before matching. Every other `description` (product, tag, quote line, lane/stage) stays plain text.
- **Changed:** three note fields now accept and store **sanitized HTML** in their existing column/JSON key (no new column, no migration): `Activity.notes` (`POST`/`PUT /activities`, `POST /open/activities`), Team Board comment `body` (`POST /team-board/cards/:id/comments`, `PUT /team-board/comments/:id`) and Outcome note `content` (`POST /deals|leads/:id/outcome-notes`, `PUT /outcome-notes/:id`). Everything else (record `notes` on Deal/Lead/Company/Contact, Task and card descriptions, the free-text fields of an Outcome review) stays plain text and untouched. Older rows stay plain text; reads return stored values unchanged.
- **Sanitizer:** `utils.SanitizeRichText` (bluemonday allow-list): elements `p br strong b em i u s strike ul ol li blockquote code pre a h2 h3 hr span`; `a` keeps only `href` (http, https, mailto, tel; relative and other schemes drop the attribute) and always gets `target="_blank" rel="noopener noreferrer nofollow"`; `span` keeps only `data-mention` (digits only). Every other element loses its tag but keeps its text (`script`/`style` lose their content too); all other attributes (class, style, on*) are removed. Idempotent. A value with no `<` is legacy plain text and is stored unchanged (newlines kept); a stray `<` in text is escaped to `&lt;`.
- **Validation:** raw body over 20000 bytes is 422 `too_long` (also on Activity notes, which had no limit before); the existing plain-text limits (comment 4000, Outcome note 2000) now count the plain-text rendering of the sanitized HTML (`utils.HTMLToText`). A body with no text and no `<hr>` (`<p></p>`, `<p><br></p>`) is empty: still 422 `required` where the field is required; Activity create stores `""`.
- **Mentions:** the editor sends `<span data-mention="<userId>">@First Last</span>`. `mentioned_user_ids` is read and validated as before; when the request omits it (or sends none) the ids come from the `data-mention` attributes. The name check (`@First Last` still in the text) runs on the plain-text view, so legacy text mentions work unchanged.
- **Plain text where HTML would leak:** notification `body` excerpts (`mention`, `team_card_mention`) are built from `HTMLToText`; `GET /activities?search=` matches the text, not tag names (tags are stripped in SQL before matching). Open API responses and webhook payloads carry the stored HTML as is (see `docs/OPEN_API_GUIDE.md` §11d).
- **Frontend:** render a value as HTML only when it contains `<` (it is already sanitized, but still render through the editor's/your own HTML component, never trust other fields); otherwise show it as plain text with line breaks. Send the editor's HTML in the same fields (Task and Team Board card `description` included, rendered by the same rule); keep sending `mentioned_user_ids` (optional now).
- **Docs:** `docs/swagger.*` regenerated, spec §7.1a, §7.2, §7.9, Open API guide §11d. Tests: `internal/utils/richtext_test.go`, `tests/rich_text_notes_test.go`.

## Unreleased, Team Board: multiple assignees

- **Added:** a card can have several equal assignees (no owner). New table `team_board_card_assignees` (`card_id`, `user_id`, unique per pair, ordered by id = order added), filled once at startup from the old `assigned_to` column for cards with no rows yet (`database.BackfillTeamBoardAssignees`, idempotent). The `assigned_to` column stays as a mirror of the first assignee.
- **Changed:** card JSON gains `assignee_ids: number[]` (never null, `[]` when none, order added, stable); `assigned_to` stays as the first id or `null`. `POST`/`PATCH` accept `assignee_ids` (max 10, unique, each an active user in the task-assignee roles; 422 `fields.assignee_ids` `invalid`/`too_many`/`duplicate`); `PATCH` omitted keeps, `[]` clears. The legacy `assigned_to` still works when `assignee_ids` is absent (`id` = `[id]`, `null` = `[]`; its errors stay on `fields.assigned_to`); `assignee_ids` wins when both are sent. Only newly added users are validated. Trash rows, `GET /:id`, list and restore carry `assignee_ids` too.
- **Changed:** `GET /team-board/cards?assigned_to=<id>` matches any card with that user among its assignees, `assigned_to=unassigned` = no assignees, `mine=true` = the caller is among them.
- **Changed:** `team_card_assigned` notifications go to every user newly added to a card (create, `PATCH`, recurrence spawn) except the actor; nobody is re-notified for staying on a card. Recurrence copies the whole list.
- **Changed:** an assignee change writes one `reassigned` audit entry (`after: {assignee_ids, added, removed}`); `GET /team-board/cards/:id/history` shows `details: {added: number[], removed: number[]}`. Entries written earlier keep `details: {from, to}`.
- **Changed:** deactivating or deleting a user does not touch Team Board cards (same as the old `assigned_to`, and Team Board cards are not in the reassign hand-off): they stay on the card and it stays editable.
- **Changed:** the rules contract `team_board.limits` gains `max_assignees` (10); `contracts/rules.json` regenerated.
- **Frontend:** send `assignee_ids` instead of `assigned_to`; read `assignee_ids` (resolve names from the team members store; a deactivated user may still be listed). History `reassigned` details are `{added, removed}` for new entries and `{from, to}` for old ones. Filters work as above.
- **Docs:** `docs/swagger.*` regenerated, spec §7.9. Tests: `tests/team_board_assignees_test.go`, `tests/team_board_v2_test.go`.

## Unreleased: Team Board v2 (lanes, labels, checklist, recurrence, comments, attachments, history, trash, notifications)

- **Changed:** the Team Board lanes are configurable. New table `team_board_lanes` (`{id, key, name, description, color, sort_order, is_done, is_active, created_at, updated_at}`, plus `card_count` on list responses), seeded when empty with `todo`/`in_progress`/`review`/`done` (`To do`/`In progress`/`In review`/`Done`, `done` is_done). A card's `status` is a lane key (`team_board_cards.status` widened to `varchar(32)`); existing cards are untouched. `models.ValidTeamBoardStatuses`/`TeamBoardStatus` are gone; validation, `completed_at`, `due=overdue`, `due=soon`, `done_within_days` and recurrence use the lanes (a done lane = `is_done`). A new card without `status` goes to the first active non-done lane. Changing `is_done` on a lane that already has cards re-derives nothing (their `completed_at` stays).
- **Added:** `GET /team-board/lanes` (active lanes, every role; Admin may add `include_inactive=true`) and Admin CRUD `/admin/team-board-lanes` (`GET` every role incl. inactive, `POST {name, description?, color?, is_done?, is_active?, sort_order?}`, `PUT`/`PATCH /:id`, `DELETE /:id` hard-deletes an empty lane). Keys are generated from the name (`lane_<id>` when there is no usable slug or it is taken) and never change. 422 `fields.name`/`description`/`color`; 409 `LANE_NOT_EMPTY` (deleting or deactivating a lane with cards), `LAST_DONE_LANE` / `LAST_OPEN_LANE` (the change would leave no active done / non-done lane).
- **Added:** `GET /team-board/cards?done_within_days=N` (integer >= 1, else 422; drops done-lane cards completed more than N days ago, `total` follows), `due=soon` (today through today+3, not done), `label=` (exact, case-insensitive), `GET /team-board/cards/:id`, `GET /team-board/labels` (`{data: string[]}`).
- **Added:** card fields `labels` (max 5, 1..30 chars, unique ignoring case), `checklist` (`{id, text, done}`, max 30 items, ids assigned by the server), `recurrence` (`none|daily|weekly|monthly`, needs `due_date`), `comment_count`, `attachment_count`; accepted on `POST`/`PATCH` (`labels`/`checklist`/`recurrence`). 422 `fields.labels` `invalid|too_many|duplicate|too_long`, `fields.checklist` `invalid|too_many|too_long`, `fields.recurrence` `invalid|due_date_required`.
- **Added:** recurrence. When a card with `recurrence != none` enters a done lane (`PATCH` status or `/move`), the same transaction creates the next card (same title/description/priority/labels/assignee/recurrence, checklist unticked, default lane, end of lane, same `created_by`, due date advanced one period and then past today; monthly clamps to month end), audited `created` with a "Recurred from card #N" note, notifies the assignee, and sets the original's recurrence to `none` (so it never spawns twice). The response is still the moved card.
- **Added:** comments: new table `team_board_comments` (soft delete). `GET`/`POST /team-board/cards/:id/comments`, `PUT`/`DELETE /team-board/comments/:id` (edit: author only; delete: author, Admin or Sales Manager). `@mentions` work like Activity notes (`mentioned_user_ids`, `mentions.go`).
- **Added:** attachments: `team_card` is a new `related_type` for `/attachments` (attachments only; Operation may upload to it as well as to Projects). Tasks and Activities do not validate `related_type` against a list, so nothing changes for them.
- **Added:** `GET /team-board/cards/:id/history` (any role; deleted cards for Admin/Sales Manager): `{id, action, user_id, user_name, details, created_at}` from the card's audit entries. `PATCH` now writes an `updated` audit entry only when title/description/priority/due_date/labels/checklist/recurrence changed, with the changed field names in `after.changed`.
- **Added:** Trash: `GET /team-board/cards/trash` and `POST /team-board/cards/:id/restore` (Admin/Sales Manager; entity key `team_card`; a card whose lane is gone or inactive is restored into the default lane; audit `restored`).
- **Added:** notifications: kinds `team_card_assigned` (assigned to you on create/reassign by someone else, or a recurring card created for you) and `team_card_mention` (mentioned in a comment). New column `notifications.team_card_id`; `GET /notifications` rows carry `related_type: "team_card"`, `related_id` (the card id), `related_name` (its title), `team_card_id`. A deleted card hides its notifications. Never sent to the actor.
- **Changed:** the rules contract `team_board` drops `statuses` and gains `recurrences` and `limits` (still `version: 1`); `contracts/rules.json` regenerated.
- **Frontend:** lanes come from `GET /team-board/lanes` (use `key` as `status`, `is_done` for the done styling; `/move` and `PATCH status` take lane keys, 422 `fields.status` for an inactive or unknown key). Card JSON adds `labels`, `checklist`, `recurrence`, `comment_count`, `attachment_count`. After moving a recurring card into a done lane refetch the board to see the new card. Bell links: `related_type === 'team_card'` opens card `related_id`. Admin lane screen: `/admin/team-board-lanes` with `card_count` (409 codes above).
- **Docs:** `docs/swagger.*` regenerated, spec §7.9. Tests: `tests/team_board_test.go`, `tests/team_board_v2_test.go`, `internal/rulescontract`.

## Unreleased: Team Board

- **Added:** `TeamBoardCard` (`team_board_cards`, new table via AutoMigrate; `models/team_board.go`): a standalone team Kanban, unrelated to any CRM record, open to every role including Operation. Lanes `todo`, `in_progress`, `review`, `done` (`models.ValidTeamBoardStatuses`), priorities `low`/`medium`/`high`, `due_date` as a `YYYY-MM-DD` string, `position` per lane (same scheme as Deal, `teamBoardLanes` in `card_position.go`), `completed_at` set on entering `done` and cleared on leaving it. Soft-deleted (no Trash view yet). Spec §7.9.
- **Added:** `GET`/`POST /team-board/cards`, `PATCH /team-board/cards/:id` (true partial; `null` clears `assigned_to`/`due_date`), `PATCH /team-board/cards/:id/move` (`{status, position?}` with the Deal drag-move semantics and `X-Lane-Rebalanced`), `DELETE /team-board/cards/:id` (creator, Admin or Sales Manager; else 403). `assigned_to` must be an active user in `TaskAssigneeRoles`. Audit entries for `team_board_card`: `created`, `updated`, `moved`, `reassigned`, `deleted`.
- **Added:** the rules contract gains `team_board: { statuses, priorities }` (still `version: 1`); `contracts/rules.json` regenerated.
- **Not done:** no in-app notification on assignment (the `Notification` model only points at a Task or an Activity).
- **Frontend:** list `GET /team-board/cards?status=&assigned_to=<id|unassigned>&priority=&q=&due=overdue&mine=true&sort=&page=&per_page=` (default order `position`, `per_page` up to 500; envelope `{data,total,page,per_page,total_page}`). A card is `{ id, title, description, status, priority, assigned_to, due_date, position, completed_at, created_by, created_at, updated_at }` plus `updated_by` once edited (no `assignee_name`). Create with `POST` `{title, description?, status?, priority?, assigned_to?, due_date?}` (appended to its lane). Edit with `PATCH /:id` (any subset; a `status` change appends to the new lane). Drag with `PATCH /:id/move` `{status, position?}`; refetch the lane when the response header `X-Lane-Rebalanced` is `true`. 422 `error.fields` names `title`/`status`/`priority`/`assigned_to`/`due_date`/`position`.
- **Docs:** `docs/swagger.*` regenerated. Tests: `tests/team_board_test.go`, `internal/rulescontract`.

## Unreleased: Outcome notes take tags

- **Changed:** a post-closure `OutcomeNote`'s single required `note_type` is now `note_types`: zero or more unique tags from `outcomes.note_types` (`text[]`, `[]` when none), so a note can be saved untagged and tagged later. `POST /deals|leads/:id/outcome-notes` and `PUT /outcome-notes/:id` take `note_types` (omitted = none); `422 fields.note_types` is `invalid` or `duplicate`. Spec §7.1a.
- **Migration:** startup step `migrateOutcomeNoteTypes` (idempotent) copies each note's `note_type` into `note_types`, then drops `outcome_notes.note_type`.
- **Docs:** `docs/swagger.*` regenerated. Tests: `tests/outcome_reviews_test.go`.

## Unreleased: Deal Outcome Factors (closure reviews, post-closure notes, outcome reports)

- **Added:** `OutcomeReview` (`outcome_reviews`) and `OutcomeNote` (`outcome_notes`), new tables added by AutoMigrate (`models/outcome.go`): why a Deal was Won/Lost or a Lead Qualified/Disqualified, and notes added after it closed. Endpoints: `GET`/`POST /deals/:id/outcome-reviews`, `GET`/`POST /leads/:id/outcome-reviews`, `PUT /outcome-reviews/:id`, `GET`/`POST /deals|leads/:id/outcome-notes`, `PUT`/`DELETE /outcome-notes/:id`. A review's `result` must be the record's current outcome (`422 fields.result`); writing needs `CanWrite` on the parent, a note's edit/delete its author or a manager. Creating a review writes an `outcome_reviewed` audit entry. The newest review of a lost Deal / disqualified Lead keeps `lost_reason` (mapped) / `disqualified_reason` in step (on `POST` and `PUT`). Spec §7.1a.
- **Added:** optional `outcome_review` on `PATCH /deals/:id/stage` (move into Won/Lost) and `PATCH /leads/:id/status` (move into the Qualified/Disqualified-flagged stage, also `/open/leads/:id/status`): validated (`422`, fields prefixed `outcome_review.`) and created in the same transaction. Into Lost it makes `lost_reason` optional (derived from the review); into Disqualified an omitted `disqualified_reason` defaults to the review's `primary_reason`. Without it nothing changes.
- **Added:** `GET /reports/outcomes` and `GET /reports/outcome-competitors` (Admin/Sales Manager; `win-loss-reasons`' filters and window). Spec §8.4.
- **Added:** the rules contract gains `outcomes` (still `version: 1`); `contracts/rules.json` regenerated. Spec §1.8.
- **Changed:** `POST /leads/:id/merge` also moves the sources' outcome reviews/notes (`moved.outcome_reviews`, `moved.outcome_notes`).
- **Docs:** `docs/swagger.*` regenerated. Tests: `tests/outcome_reviews_test.go`, `tests/outcome_reports_test.go`, `internal/rulescontract`.

## Unreleased: Lead↔Contact link, duplicates across the funnel, "Not a duplicate", Lead merge

- **Added:** `Lead.contact_id` (nullable, indexed; new `leads.contact_id` column added by AutoMigrate; always in the JSON, `null` when unset). Server-written only: ignored on `POST`/`PUT`/`PATCH /leads` (and `/open/leads`). `POST /prospects/:id/convert` sets it to the Contact it resolved or created. `POST /leads/:id/convert` without `contact_id` now reuses that Contact when it is live and in the resolved Company, before matching/creating by email. Spec §3/§3a.
- **Migration:** startup backfill (`database.BackfillLeadContactIDs`, idempotent): a Lead with `prospect_id` and `company_id` set and no `contact_id` gets the lowest-id non-deleted Contact at its Company with the same email (trimmed, lowercased), else the same phone (`utils.NormalizePhone`). Only matched rows are written.
- **Changed:** `GET /leads/:id/duplicates` also returns `prospects: [{ id, name, email, phone, status, converted_lead_id, matched }]` and leaves out the Lead's linked Contact (`contact_id`) and Prospects it came from, that converted into it, or at its Company.
- **Added:** `GET /contacts/:id/duplicates` and `GET /prospects/:id/duplicates` (each its resource's read roles, `salesPipelineRoles`), same `{ data: { leads, contacts, prospects } }` shape. Shared rule: the record itself is left out; same-type records are always candidates; another type's record is left out when it is this person's linked record or at the same Company. Spec §3/§3a/§5.
- **Added:** "Not a duplicate": `POST /leads|contacts|prospects/:id/duplicates/dismiss` with `{ kind: "lead"|"contact"|"prospect", id }` (same roles as the GETs). New `duplicate_dismissals` table (`models.DuplicateDismissal`, pair normalized by (type, id) with a unique index), so a dismissal is symmetric and a repeat is a no-op. `422` `fields.kind: ["invalid"]`, `fields.id: ["required"]` or `["self"]`; `404` for a missing record on either side. `200 { data: { dismissed: true } }`. The first dismissal of a pair writes a `duplicate_dismissed` audit row on `:id`'s record. Dismissed pairs drop out of all three duplicates endpoints.
- **Added:** `POST /leads/:id/merge` (Admin/Sales Manager), `{ source_ids }` 1–20 like the Contact merge, same response. Moves lead activities, tasks (incl. campaign targets), attachments, lead events and `prospects.converted_lead_id` to the target (`moved` keys `activities`, `tasks`, `attachments`, `prospects`, `lead_events`, `total`), drops the sources' dismissals, fills the target's empty fields (email/phone that differ are `conflicts`), unions tags, re-scores the target, soft-deletes the sources and audits `lead`/`merged` + `merged_into`, in one transaction. A converted source is `422` (`fields.source_ids: ["converted"]`). Spec §4 "Merging duplicates".
- **Changed:** `POST /contacts/:id/merge` repoints `leads.contact_id` from each source to the target (`moved.leads_linked`).
- **Docs:** `docs/swagger.*` regenerated. Tests: `tests/lead_duplicates_test.go`, `tests/duplicates_link_test.go`.

## Unreleased: Lead duplicates leave out the Lead's own Contact

- **Fixed:** `GET /leads/:id/duplicates` no longer lists Contacts at the Lead's own Company (`leads.company_id`). Converting a Potential Customer creates the Lead and a Contact with the same email/phone at the same Company, so every converted Potential Customer's Lead flagged its own Contact as a possible duplicate. Spec §3. Test: `tests/lead_duplicates_test.go`.

## Unreleased: Lead disqualification reason and possible duplicates

- **Added:** `Lead.disqualified_reason` (nullable; new `leads.disqualified_reason` varchar(32) column, added by AutoMigrate): `no_budget`, `no_need`, `no_authority`, `bad_timing`, `competitor`, `unreachable`, `not_a_fit`, `duplicate`, `other` (`models.ValidLeadDisqualifyReasons`). Accepted on `PUT`/`PATCH /leads/:id` and `PATCH /leads/:id/status` (and `POST /leads`, same rule), applied once the final status is known: an unknown non-empty value is `422` (`fields.disqualified_reason: ["invalid"]`); outside the disqualified stage it is always cleared (leaving Disqualified wipes it); in it, a sent value is stored, `null`/`""` clears it and an omitted key keeps it (`PUT` included). Not required: the Kanban drag and bulk tools don't send it. `POST /leads/:id/convert` clears it (the Lead moves to the qualified stage). Spec §3.
- **Added:** `GET /leads/:id/duplicates` (`salesPipelineRoles`): other non-deleted Leads and Contacts with the same email or phone as this Lead, matched like the create-time duplicate `409`. `{ data: { leads: [{ id, name, email, phone, status, converted_deal_id, matched }], contacts: [{ id, name, company_id, email, phone, matched }] } }`, `matched` ⊆ `["email","phone"]`, at most 10 of each by id, never `null`. Leaves out the Lead itself and, for a converted Lead, the Contact on its Deal. `404` for a missing Lead. Spec §3.
- **Added:** the rules contract gains `lead_disqualify_reasons` (still `version: 1`); `contracts/rules.json` regenerated. Spec §1.8.
- **Refactored:** `rejectDuplicate`'s email/phone match conditions are shared helpers (`whereSameEmail`/`whereSamePhone`, `handlers/duplicates.go`); same queries.
- **Docs:** `docs/swagger.*` regenerated. Tests: `tests/lead_disqualified_reason_test.go`, `tests/lead_duplicates_test.go`, `internal/rulescontract`.

## Unreleased: Partial updates (PATCH) and the rules contract

- **Added:** `PATCH /leads/:id`, `/prospects/:id`, `/deals/:id`, `/companies/:id`, `/contacts/:id`: partial updates. Only the keys in the body change; an absent key keeps the stored value, an explicit `null` clears a nullable field, `custom_fields` merges by key as on `PUT`. The body (a JSON object, else `400`) is laid over the stored record's `PUT` body and the `PUT` handler runs on it (`handlers/patch.go`), so permissions, `404`, `422` (`error.fields`), `409`s (Company duplicates, Deal `WON_DEAL_PROTECTED`/`REASON_REQUIRED` with `?reason=`), audit entries (`reassigned`, `stage_changed`, `won_reversed`, `updated`), `stage_entered_at` on a real status/stage change, the Accepted-quote value lock (`422 synced_from_quote`), ad attribution auto-link, webhooks and the response are identical to `PUT`. `PUT` is unchanged. Spec §1.6.
- **Changed:** `PATCH /tasks/:id` (staff and `/open`) is now a true partial update: an omitted `title`/`description`/`due_date`/`priority`/`assigned_to` keeps its value (it used to be written as empty: description cleared, priority reset to medium, due date zeroed, a missing title `422`). Sending every field behaves as before; `assigned_to: null` still unassigns.
- **Added:** the rules contract. `internal/rulescontract` builds one versioned JSON document (`version: 1`) from the real constants the frontend mirrors: VAT percent, upload limits, campaign types (offered and retired) and the `campaign_max_targets` bounds/default, the quote status transitions and locked statuses, the role lists (`models.*Roles`), and the lead scoring parts, bands, default model settings, criterion field specs, event types and tracks. Committed as `contracts/rules.json` (`go run ./cmd/rules-contract > contracts/rules.json`; `TestCommittedContractIsCurrent` fails while it is stale) and served to any signed-in user at `GET /api/v1/meta/rules` (`{ data: ... }`, cacheable for an hour). Spec §1.8.
- **Refactored:** `utils.VATPercent` (was the unexported `quoteVatPercent`) and `models.MinCampaignTargetsLimit` (was a literal `1` in the settings handler), so the contract reads them. Same values.
- **Docs:** `docs/swagger.*` regenerated (the five new `PATCH` routes, `PATCH /tasks/{id}`, `GET /meta/rules`). Tests: `tests/patch_endpoints_test.go`, `tests/meta_rules_test.go`, `internal/rulescontract`.

## Unreleased: Potential Customers share the Lead source list

- **Changed:** `POST`/`PUT /prospects` (and `/open/prospects`) validate `source` against the Lead source list (`/admin/lead-sources`), the same list Lead `source` and Deal `channel` use. An unchanged source on update isn't re-checked, so a Prospect saved with an old value ("LINE OA", ...) stays editable.
- **Removed:** `/admin/prospect-sources` (GET/POST/PATCH/DELETE) and its seeding. The `prospect_source_options` table is no longer migrated or read; existing rows stay in the database untouched.
- **Changed:** `GET /open/options` keeps `prospect_sources`, now the same values as `lead_sources`.

## Unreleased: 20 MB per uploaded file

- **Changed:** the per-file upload limit is 20 MB (was 10 MB) for attachments, job-closure evidence, quote PDFs and signed contracts (`utils.MaxUploadSize`). Still up to 5 files per request where several are taken. The request body limit follows: 5 × 20 MB + 1 MB = 101 MB. A reverse proxy in front of the API needs to allow that body size too (e.g. nginx `client_max_body_size 101m`). CSV/XLSX imports keep their own 10 MB limit.

## Unreleased: Production merged into Operation

- **Changed:** the Production role is retired. Operation could already do everything Production could (a Project's status/reference, closing jobs) plus Tasks and Project attachments, so the two are now one role. `POST`/`PUT /users` with `role: "Production"` is a `422` (`fields.role`).
- **Migration:** on startup, every Production user becomes Operation and is signed out once (`token_version + 1`) so the app reloads the role. Idempotent (`database.MergeProductionIntoOperation`).

## Unreleased: Upload up to 5 files at once

- **Changed:** `POST /attachments` (multipart) takes 1–5 files as repeated `file` parts. `related_type`/`related_id`/`category`/`caption` apply to every file. One file still returns the attachment object; several return an array in upload order. All or nothing: if one file is rejected (type/size), none are saved. More than 5 is `422` (`fields.file`).
- **Changed:** `POST /projects/:id/complete` takes 0–5 evidence files the same way. New Project column `completion_files` (jsonb list of `{url, name}`; AutoMigrate adds it, and startup copies an existing single `completion_file_url` into it). `completion_file_url`/`completion_file_name` keep mirroring the first file. Closing again with new files replaces and deletes the earlier ones.
- **Changed:** request body limit raised to 51 MB (5 × 10 MB + 1 MB), read timeout to 5 minutes. The 10 MB per-file limit is unchanged.
- **Fixed:** job-closure evidence files couldn't be downloaded (`GET /uploads/:key` was `404`: no record lookup for Projects). They now download with the Project's attachment access rule.
- **Fixed:** `./api storage-cleanup` didn't count Project evidence files as referenced, so it would have deleted them once older than 24 hours.
- **Docs:** `docs/swagger.*` regenerated (also picks up earlier annotation changes that were never regenerated: campaign types, `campaign_max_targets`, the Operation role, `promptpay`/`cheque`, `quarterly`/`half_yearly`, and `POST /projects/{id}/complete`). The Open API guide now lists a Project's completion fields and no longer offers `Completed` as a settable status (it has been `422` since job closure shipped). Tests: `tests/multi_upload_test.go`, `internal/models/project_test.go`.

## Unreleased: Ad attribution and ad spend

- **Added:** ad attribution on Prospects, Leads and Deals: `ad_campaign_id`, `utm_source`, `utm_medium`, `utm_campaign`, `utm_content`, `utm_term`, `click_id` (AutoMigrate adds the columns; strings default `""`). Optional on create (also on `/open`); trimmed, at most 255 characters (`422 too_long`). On the full `PUT` an omitted key keeps the stored value; `""`/`null` clears. A non-null `ad_campaign_id` must be a live ad campaign (`422 fields.ad_campaign_id: ["invalid"]`). With no `ad_campaign_id`, a `utm_campaign` matching exactly one live campaign's `utm_campaign` (case-insensitive) links it. Both conversions copy all seven fields (a key sent in Prospect Convert's `lead` or Lead Convert's `deal` object wins). `GET /prospects`, `/leads`, `/deals` (and their exports) filter by `ad_campaign_id`.
- **Added:** ad campaigns (`ad_campaigns`, soft delete) with monthly spend (`ad_spends`, unique per campaign and month): `GET/POST /ad-campaigns`, `GET/PUT/DELETE /ad-campaigns/:id`, `PUT /ad-campaigns/:id/spend`, `DELETE /ad-campaigns/:id/spend/:month`, `POST /ad-campaigns/spend/import` (rows matched by `utm_campaign` then name, summed per month, each sum replaces that month, so re-importing is idempotent). Read: Admin, Sales Rep, Sales Manager, Marketing; write: `models.AdCampaignWriteRoles` (Admin, Sales Manager, Marketing). `utm_campaign` is unique case-insensitively among live campaigns (`409`, `fields.utm_campaign: ["duplicate"]`). Audited (`ad_campaign`: `created`/`updated`/`deleted`/`spend_updated`/`spend_deleted`/`spend_imported`).
- **Added:** `GET /reports/ad-performance` (+ `/export` CSV with a Total line): per campaign spend, leads (Prospects + Leads not converted from a Prospect), qualified leads (the source-performance "reached Qualified" rule, now shared as `leadQualifiedSQL`), deals, won deals, won value, cost per lead, cost per won deal and ROAS. Admin, Sales Manager, Marketing. Tests: `tests/ad_attribution_test.go`.
- **Fixed:** `GET /reports/prospect-source-conversion` (+ `/export`) answered `403` to Marketing and Sales Rep, its intended users: it was registered after the manager-only `/reports` group, whose middleware covers every later `/reports/*` path. Now registered before it. Test: `TestProspectSourceReport_OpenToMarketing`.

## Unreleased: Operation role, more flexible rules

- **Changed:** hand-offs. Whoever may edit a Deal, Lead, Prospect or Task may assign it to another user (or unassign it) on create and update, and a campaign run's tasks may go to any active sales user; this used to be Admin/Sales Manager only (`403`). Every owner change writes a `reassigned` audit row, including a record created for someone else; the campaign run's audit row now records `assigned_to`. Tests: `tests/assignee_validation_test.go`, `tests/tasks_bulk_test.go`, `tests/operation_role_test.go`.
- **Changed:** catalog Products can be created, edited and deactivated by Admin, Sales Manager and Marketing (`models.ProductCatalogRoles`; was Admin only), on the staff and `/open` routes.
- **Added:** `AppSettings.campaign_max_targets` (1 to 5000, default 200; AutoMigrate adds the column): `POST /campaigns/:id/tasks` is `422` (`targets: too_many`) above it.
- **Changed:** Lead and Prospect status names may be up to 25 characters (were 16); `leads.status`/`prospects.status` are widened to `varchar(25)` at startup.
- **Changed:** `POST /projects/:id/complete` no longer requires a `file`; the note is still required. Without a file, evidence from an earlier closure of the job is kept.

- **Added:** role `Operation` (internal delivery staff). Like Production it may `PATCH` only a Project's `status`/`production_reference`, and it may close a job (`POST /projects/:id/complete`) and attach files, but only to a Project (`POST /attachments` with another `related_type` is `403`). Unlike Production it can be assigned a Task (`models.TaskAssigneeRoles`) and works its own Tasks. It can't own a Deal/Lead/Prospect (`422` on `assigned_to`) and has no pipeline access. Demo user `operation@igeargeek.com`. Tests: `tests/operation_role_test.go`, `tests/assignee_validation_test.go`.
- **Added:** payment methods `promptpay` and `cheque`; customer-product billing cycles `quarterly` and `half_yearly`.
- **Changed:** a website on a shared platform host (Facebook, LINE OA, Shopee/Lazada, Wix, Blogspot, Linktree...) no longer counts as the company's domain, so two companies with Facebook pages aren't duplicates (`409`) and import/merge don't match on it. Stored `domain` values on those hosts are cleared at startup.
- **Changed:** contact phone accepts an extension and more than one number ("02-123-4567 ต่อ 101", "ext. 12", "02-xxx, 081-xxx"); still needs 6+ digits, max 40 characters.
- **Fixed:** a record still holding an option an Admin has since deactivated can be edited again: an unchanged Lead status, Prospect source/status, Contact job title and Company size/revenue size are no longer re-checked against the active list (a changed one still is). Tests: `tests/retired_option_test.go`.
- **Fixed:** the older quote PDF layout printed a fractional quantity (0.5) rounded; it now prints it as entered.

## Unreleased: Close a job with evidence

- **Added:** `POST /projects/:id/complete` (multipart `note` required, `file` optional): marks a Project Completed with a closing note and an evidence file, and records `completed_at`/`completed_by`. Open to the Sales roles, Production and Operation, so a team without Production users can close its own jobs. New Project columns `completion_note`, `completion_file_url`, `completion_file_name`, `completed_at`, `completed_by` (AutoMigrate adds them).
- **Changed:** creating or `PATCH`ing a Project straight to `Completed` is now `422` (`fields.status: ["requires_completion_evidence"]`). Reopening (any other status) clears `completed_at`/`completed_by`; the last note and file stay. Projects already Completed are untouched. Swagger annotations added; `docs/swagger.*` not regenerated (swag isn't installed here). Tests: `tests/project_completion_test.go`.

## Unreleased: Edit activity notes

- **Added:** `PUT /activities/:id`; the author (only) edits an activity's type, subject, notes and @mentions; the record it's on and its date stay. A newly @mentioned teammate is notified; one already mentioned isn't notified again. Activities now return `created_by_id` and `edited_at` (new column, `null` until edited; AutoMigrate adds it). Tests: `tests/activity_edit_test.go`.

## Unreleased: Google-only sign-in in production

- **Added:** `PASSWORD_LOGIN_ENABLED` (default `true` in development, `false` elsewhere). When off: `POST /auth/login` and `POST /auth/change-password` → `403 PASSWORD_LOGIN_DISABLED`; `POST`/`PUT /users` refuse a `password` (`422`) and new users get no password and `must_change_password: false`; the `PASSWORD_CHANGE_REQUIRED` gate is skipped; `/auth/me` and sign-in responses report `must_change_password: false`.
- **Added:** `GET /auth/google/config` also returns `password_login_enabled`, so the login page can hide the email + password form.
- **Removed:** the seeded `admin@igeargeek.com` account and `ADMIN_INITIAL_PASSWORD`. **Added** `INITIAL_ADMIN_EMAIL`: on an empty `users` table that Google account becomes the first Admin, with no password. Development's demo data adds `dev.admin@igeargeek.com` (password `Password123!`) instead. Existing databases are untouched: deactivate an existing `admin@igeargeek.com` row in Users if it isn't a real Workspace account.
- The server warns at boot when no sign-in method is on (password off and no `GOOGLE_CLIENT_ID`). Tests: `tests/password_login_disabled_test.go`.
- **Added:** sign-ins are audited. Every attempt on `/auth/login` and `/auth/google` writes a `user`/`signed_in` or `user`/`sign_in_failed` audit row with method, IP, user agent, email and the failure reason (spec §1.2). Admin → Activity log shows them. `googleauth.Verify` now returns the identity along with `ErrDomainNotAllowed`/`ErrEmailNotVerified`, so a refused Google account's email is recorded. Tests: `tests/sign_in_audit_test.go`.
- **Added:** a boot warning on every start while `PASSWORD_LOGIN_ENABLED=true` outside development (the emergency way back in), so it isn't left on by accident.
- **Changed:** sign-ins last 24 hours by default (`JWT_EXPIRY_HOURS`, was 720 = 30 days), so a stolen token stops working within a day. `JWT_EXPIRY_HOURS=0` now falls back to the default instead of issuing already-expired tokens.

## Unreleased: Storage review

- **Refactored:** `internal/utils/storage.go` split per backend (`storage_local.go`, `storage_s3.go`, `storage_memory.go`); every backend's `Save` is now the shared `saveUpload` over its `PutKey`, which moved into the `Storage` interface (`utils.KeyWriter` and `uploads.BackupTarget` are gone, a backup target is any `Storage`).
- **Refactored:** downloads of uploaded Quotes and signed Contracts use the same access rule as attachments (`attachmentParentAccess` with a `quote` / `deal` parent) instead of a separate copy of it; same responses as before. Simpler `Content-Disposition` building.
- **Fixed:** a missing `S3_*` / `BACKUP_S3_*` variable now names every missing one, in a fixed order (it named one at random).
- **Docs:** README deploy step 4 rewritten (S3 or a volume) plus a new "Uploaded files" section; `s3-migration-plan.md` status brought up to date; spec §6 storage bullets refreshed.

## Unreleased: Configurable Lead statuses

- **Added:** `GET/POST /admin/lead-stages`, `PATCH/DELETE /admin/lead-stages/:id`; Admins add, rename, reorder and deactivate Lead statuses (`LeadStage`, seeded with New/Contacted/Qualified/Nurturing/Disqualified). Flags carry the meaning that used to come from the names: `is_qualified_stage` (Convert target, "qualified" in reports), `is_disqualified_stage` (closed), `is_parked_stage` (not active work, like Nurturing).
- **Changed:** Lead status validation, the default status, Convert, rep load for auto-assign, the Lead dashboard summary, Source Performance, open-record counts, the Overview Pipeline's Lead lanes (now with per-status `stale_days`) and `sort=status` all read the configured statuses. A rename carries Leads and status-matching scoring rules along. Tests: `tests/lead_stage_test.go`.
- **Refactored (2026-12-04):** the Deal/Potential Customer/Lead stage handlers share `checkStageBody` (name taken, `stale_days`, `description`) instead of three copies; a stage name already in use now answers `422` with the message "Name already in use" (same `fields.name`). The default Lead status falls back to the first active status when none is plain. Test: `TestLeadStages_DefaultStatus`.

## Unreleased: Sign in with Google

- **Added:** `POST /auth/google` `{ credential }`; signs in with a Google ID token (Google Identity Services). The token is verified locally against Google's published keys (`internal/googleauth`: signature, issuer, audience = `GOOGLE_CLIENT_ID`, expiry, verified email, `hd` = `GOOGLE_HOSTED_DOMAIN`). Only an existing, active user with that email (case-insensitive) gets in: no accounts are created; roles stay Admin-managed. Same response and rate limit as `/auth/login`. Refusals: `403 GOOGLE_ACCOUNT_NOT_REGISTERED` / `GOOGLE_DOMAIN_NOT_ALLOWED` / `GOOGLE_EMAIL_NOT_VERIFIED`, `401` for a bad token or inactive account, `503 GOOGLE_SIGNIN_DISABLED` when unset.
- **Added:** `GET /auth/google/config` (no auth) → `{ enabled, client_id, hosted_domain }`, so the client ID is configured once, on the API.
- Email + password login is unchanged. Tests: `tests/google_login_test.go`.

## Unreleased: LINE ID on Leads and Contacts

- **Added:** `Lead.line_id` and `Contact.line_id`; the same rules as `Prospect.line_id` (trimmed, blank = `null`, ≤ 64 → `422 too_long`, kept when a `PUT` omits it).
- **Changed:** converting a Potential Customer copies its `line_id` onto the new Lead and Contact; both conversions fill it on a reused Contact that has none (never overwriting). A Contact merge fills a blank `line_id` from a source. Tests: `TestLeadAndContactLineID`, `TestConvertCarriesLineID`.

## Unreleased: Safer downloads, S3 timeouts, bucket backup, bad-key guard

- **Changed (security):** `GET /uploads/:key` now checks access to the record the file belongs to (attachment parent; quote/contract: sales-pipeline roles + non-deleted Deal) → `403`; a file no record points to is `404`. Before, any logged-in user with the link could download it.
- **Added:** downloads carry the original file name (Thai names RFC 5987-encoded); PNG/JPEG open inline for preview; `nosniff`, sandbox CSP and `no-store` on every download (`handlers.FileHandler`).
- **Added:** S3 calls time out (upload 1 min, download 2 min, delete 15 s) instead of hanging; objects are stored with their content type.
- **Added:** `./api storage-backup [-mirror]` copies uploads missing from a second bucket (`BACKUP_S3_*`), for a scheduled job. Never removes from the backup unless `-mirror`.
- **Added:** `/open` failed-key guard: after `OPEN_API_KEY_FAILURE_LIMIT` (default 20) refused keys from one IP in 10 minutes, `429` + `Retry-After` without a database lookup.
- **Docs:** the up-to-30 s delay for revokes/scope changes on other API servers is now spelled out in the Open API guide.
- Tests: `tests/file_download_test.go`, `tests/open_api_key_gate_test.go`, `internal/uploads/backup_test.go`.

## Unreleased: Warn when uploads aren't durable

- **Added:** a boot-log `WARNING` when uploads are stored on local disk outside `APP_ENV=development` and no Railway Volume (`RAILWAY_VOLUME_MOUNT_PATH`) covers the upload directory, such files are wiped on every redeploy. Not a boot failure (`newStorageBackend`'s reasoning stands). Test: `cmd/api/main_test.go`.

## Unreleased: Deleting a record deletes its stored file

- **Fixed:** `DELETE /attachments/:id` and `DELETE /quotes/:id` left the uploaded file in storage (S3 or disk) forever: the record went, the file didn't. They now delete it too. A contract upload that replaces an earlier signed file deletes the old one, and an upload whose record fails to save deletes its own file. Storage deletes are best-effort (logged on failure). Soft-deleted parents keep their files for restore.
- **Added:** `utils.Storage` gains `Delete(key)` (idempotent) and `List(ctx, fn)`, for local disk, S3 and the in-memory test store; `utils.UploadURL` / `utils.UploadKeyFromURL`.
- **Added:** `./api storage-cleanup [-apply] [-min-age 24h] [-v]` (`internal/uploads`): reports, or with `-apply` deletes, stored files no Attachment, Quote or Contract points to. It only touches API-made keys older than `-min-age`. Run it once after deploying to clear files orphaned before this fix.
- Tests: `tests/storage_delete_test.go`, `internal/utils/storage_delete_test.go`.

## Unreleased: Uploaded files download again

- **Fixed:** `GET /uploads/:key` dropped the connection mid-response for every real file (Railway answered **502 Application failed to respond**): the route closed the file with `defer f.Close()` before fasthttp, which reads a body stream only after the handler returns, had sent it. fasthttp closes the stream itself; the route no longer does. The response now also carries the file's `Content-Type` from its extension. Tests: `TestUploadedFile_ServedFromDisk` runs on a real `LocalStorage` (new `testutil.AppWithStorage`), since `MemoryStorage`'s no-op close hid the bug.

## Unreleased: Province, LINE ID, attachment caption, Lead Nurturing

- **Added:** `Company.province` (free text, ≤ 64, blank = `null`, kept when omitted on `PUT`; merge fill; CSV export column after Business Category).
- **Added:** `Prospect.line_id` (≤ 64, blank = `null`, kept when omitted on `PUT`).
- **Added:** `Attachment.caption` on `POST /attachments`, both the upload (multipart `caption`) and link shapes (≤ 255, blank = `null`).
- **Added:** Lead status `Nurturing`; open, an Overview lane between Qualified and Disqualified, sorted between them by `sort=status`, and not counted as active load in round-robin assignment.
- New helper `optionalText` (`internal/handlers/optional_text.go`) for trimmed, length-capped optional text fields. Tests: `tests/crm_optional_fields_test.go`.

## Unreleased: Stage subtitles

- **Added:** `PipelineStage.description` and `ProspectStage.description`; the short subtitle under a stage's name on the Kanban lanes (nullable, trimmed, blank = `null`, at most 100 characters → `422` `description: too_long`). Like `stale_days`, an update that omits the key keeps the saved value; explicit `null`/`""` clears. Tests: `tests/stage_description_test.go`.

## Unreleased: Registry lookup hardening, Open API product gate

- **Added:** `GET /companies/registry-lookup` also returns `existing_companies` (`[{id, name, branch_code, status}]`, every non-deleted Company with that tax ID, head office first; `[]` when none), so the form can link to an existing Company before Create would `409`. The snapshot fields stay at the top level.
- **Added:** `GET /open/companies/registry-lookup` (`companies:read`, same answer) for "look up, then create" integrations.
- **Added:** registry lookups and refreshes are limited to 30/minute per user (staff and `/open` together; a key counts as its owner) → `429 TOO_MANY_REQUESTS`. A lookup that would wait more than 5 s for the registry's global 250 ms spacing is refused with `429 REGISTRY_BUSY` + `Retry-After: 5` instead of queueing (`registry.ErrBusy`, `Cached.MaxWait`).
- **Changed (security):** `POST /open/products` and `PATCH /open/products/:id` now need an Admin key owner, like the staff catalog writes. Before, `products:write` alone let a non-Admin's key edit the catalog.
- Tests: `internal/registry/cached_test.go`, `tests/company_registry_test.go`, `tests/open_api_test.go`.

## Unreleased: Company business category (หมวดธุรกิจ)

- **Added:** `Company.business_category` (nullable text, trimmed, blank = `null`, at most 255 characters, `422` `business_category: too_long`). On `PUT /companies/:id` an omitted key keeps the saved value (like `branch_code`/`postal_code`); explicit `null`/`""` clears. The frontend fills it from the DBD lookup's registered objective. Merge fills an empty one from the sources; the Companies CSV export gains a Business Category column after Postal Code. Tests: `tests/company_business_category_test.go`, `tests/merge_test.go`.

## Unreleased: Official company registry lookup (DBD)

- **Added:** `GET /companies/registry-lookup?tax_id=`; looks a juristic person up in the Department of Business Development's open data registry (`openapi.dbd.go.th`, public, no key) by its 13-digit tax ID, for prefilling the Company form. `422` for a tax ID without a valid check digit (new `utils.IsValidThaiTaxID`), `404 REGISTRY_NOT_FOUND`, `503 REGISTRY_UNAVAILABLE`.
- **Added:** `POST /companies/:id/registry/refresh` and `Company.registry` (jsonb snapshot: names TH/EN, type, status/`operating`, registration date, capital, head office, objective, address, `checked_at`), written only by refresh; `PUT` keeps it, merge fills it for the same juristic ID.
- **Added:** `internal/registry`; DBD client (server-side only, 8 s timeout) behind a cache (24 h found / 1 h not found), shared in-flight lookups and a 250 ms global spacing. Config `DBD_REGISTRY_URL` (default the DBD endpoint; empty switches lookups off).
- Spec §4 "Official company registry". Tests: `internal/registry` (parsing DBD's real response for PTT, address formatting, cache/rate limit), `tests/company_registry_test.go`.

## Unreleased: In-app notifications (task due/overdue, @mentions)

- **Added:** `models.Notification` (`notifications` table); a per-user in-app alert with `kind` `task_due` / `task_overdue` / `mention`, a `task_id` or `activity_id` source, `actor_id`, `title`, `body`, `read_at` (spec §7.8).
- **Added:** `GET /notifications` (caller's own, newest first, paginated, `?unread=true`), `GET /notifications/unread-count`, `PATCH /notifications/:id/read` (`404` for another user's), `PATCH /notifications/read-all`. Any authenticated role. Rows carry the record to open (`related_type`/`related_id`/`related_name`), resolved from the Task/Activity at list time; a deleted source hides its notification.
- **Changed:** the 15-minute task reminder pass now writes a `task_due` notification for the active assignee in the same transaction as its `notified_at` claim (still at most once); the email still follows only when SMTP is configured. New one-time `task_overdue` notification for a task still pending 24 h after its due date, claimed on the new `tasks.overdue_notified_at` (tasks already overdue at migration are stamped, so no backlog fires). A workflow rule's alert Task also notifies its owner in-app when created.
- **Changed:** `PATCH /tasks/:id` with a different `due_date` clears `notified_at`/`overdue_notified_at`, so a snoozed task reminds again.
- **Added:** `POST /activities` (and `/open/activities`) take `mentioned_user_ids`; each id whose user is active, isn't the author and is still written as `@First Last` in `notes` gets a `mention` notification, in the same transaction as the activity. `Activity.mentioned_user_ids` (`bigint[]`) records them. Unknown/stale ids are dropped, not a `422`.
- Tests: `internal/notifier/in_app_notifications_test.go`, `tests/notifications_test.go`.

## Unreleased: Custom fields on Deals, Companies and Contacts (FR-CRM-081)

- **Added:** `models.CustomFieldDefinition` (`custom_field_definitions`; entity `deal`/`company`/`contact`, key, label, type `text`/`long_text`/`number`/`date`/`select`/`checkbox`, options, required, sort_order, is_active) with `GET /admin/custom-fields` (every role; `?entity=`, `?active=true`) and Admin-only `POST`, `PATCH /:id`, `DELETE /:id` (deactivates). Entity, key and type are fixed after create (`422 immutable`).
- **Added:** `custom_fields` (jsonb, `NOT NULL DEFAULT '{}'`, always an object in responses) on Deals, Companies and Contacts, validated on `POST`/`PUT` against the definitions with 422 `fields["custom_fields.<key>"]` (`unknown_field`, `invalid`, `too_long`, `not_an_option`, `inactive_field`, `required`). Lead Convert takes an optional `deal.custom_fields`.
- **PUT semantics:** an omitted `custom_fields` keeps the stored values (no validation); a present one merges by key (`null`/`""` clears a key). Required definitions are enforced on create and on a `PUT` that sends `custom_fields`, never for Open API keys or Lead Convert. Unchanged stored values are never re-validated, so a removed option or deactivated field doesn't block a save.
- **Changed:** Company/Contact merge fills custom values the target lacks from the sources (`filled` lists `custom_fields.<key>`); Deal/Company/Contact CSV exports append a column per active definition.
- Spec §8.8 "Custom fields". Tests: `tests/custom_fields_test.go` (definition CRUD/roles, create validation, PUT keep/merge, Kanban stage move, new required field on an existing record, deactivated definitions and removed options, Company/Contact, merge, export, Open API, Lead Convert).

## Unreleased: Generic column-mapped Company/Contact import

- **Added:** `POST /companies/import/rows` (FR-CRM-014): JSON rows already mapped onto Company (`name`, `website`, `industry`, `address`) and optional Contact (`name`, `email`, `phone`, `role_title`) fields by the frontend's generic CSV/XLSX import. Per-row validation with error codes (`company_name_required`, `contact_name_required`, `invalid_website`, `invalid_email`, `invalid_phone`, `invalid_role_title`, `nul_character`; `company_save_failed`/`contact_save_failed` for rolled-back writes); response counts companies and contacts created/updated plus `skipped`/`failed`. Spec §6.2.
- Refactor with no contract change: the per-row create-or-update of `POST /companies/import` and `POST /contacts/import` moved into `saveImportCompany`/`saveImportContact`, which the new endpoint reuses, so all three dedupe alike.
- Tests: `tests/import_mapped_test.go` (dedup across stored rows and the same file, per-row validation codes, savepoint per write, body limits, Production 403).

## Unreleased: Quote PDF company template (FR-CRM-042)

- **Changed:** `GET /quotes/:id/export-pdf` renders a bilingual Thai/English company quotation (`utils.RenderQuotePDF`): letterhead, number/date/validity panel, status stamp unless Sent, customer and sales-contact panels, a paginated line-item table, totals taken only from `ComputeQuoteTotals` (`utils.QuoteSummaryRows`), the grand total in Thai words, notes, standard terms and signature blocks. Same path, content type and file name. Tested by `TestRenderQuotePDF`, `TestQuoteSummaryRows_MatchComputeQuoteTotals`, `TestQuoteExportPDF`.
- **Added:** company letterhead fields on the settings row (`company_name`, `company_name_en`, `company_address`, `company_tax_id`, `company_branch_code`, `company_phone`, `company_email`, `company_website`, `quote_terms`), optional on `PATCH /admin/settings` (kept when omitted; branch code 5 digits, email format and lengths checked). New columns default to `''`. Tested by `TestSettingsUpdate_CompanyProfile`.
- **Added:** `utils.BahtText` (amount in Thai words, matching Excel's BAHTTEXT), `utils.WrapText` (wraps Thai between character clusters) and `utils.ThaiText`, which places stacked Thai marks (ที่, ปี่, น้ำ) from Sarabun's GPOS anchors, since fpdf does no shaping. The Contract PDF still uses plain fpdf cells, so stacked tone marks there can still overlap their vowel.

## Unreleased: Open API review follow-ups

- **Added:** finished webhook deliveries (delivered or failed) are deleted after 30 days, checked hourly by the delivery worker (`webhooks.Prune`); pending ones are kept. Tested by `TestWebhooks_PruneKeepsPendingAndRecent`.
- **Changed:** a scope `403` names every scope that would have worked, e.g. "This API key lacks the payments:read or payment_schedules:read scope" on `/open/deals/:dealId/payment-installments` (it named only the first). Tested by `TestOpenAPI_ScopeErrorNamesEveryAcceptedScope`.
- Open API Swagger text and the consent endpoint docs say "potential customer", matching the wording change; routes, scopes, `resource_type` values and webhook event names keep `prospect`.
- Refactors with no contract change: `models.NormalizeScopes` is now `models.SortedUnique` (it also normalizes webhook event lists); webhook subscription validation is one rule per field.
- Docs: the guide and use-cases doc explain the Potential Customer / `prospect` naming; the guide and spec §8.9 describe what deactivating a subscription does to pending deliveries and the 30-day retention; the Swagger intro and routes comment no longer call the spec a three-route scaffold.

## Unreleased: "Potential Customers" wording

The product now calls Prospects **Potential Customers**; the API's own user-facing text follows. API values, routes, fields and database names are unchanged (`/prospects`, `related_type: "prospect"`, `prospect_id`, …).

- Stale reminder (workflow rule): task title "Potential Customer stale N days: …", email subject "Potential Customer stale: …" and body.
- Weekly pipeline email: "New Potential Customers" and "… new Potential Customers became Leads"; the summary labels are padded to one width so the figures stay aligned (`TestRenderDigest_PotentialCustomersWording`).
- Potential Customer source report CSV: column "Total Potential Customers".
- Company activity entries: "Potential Customer status changed: A → B", "Potential Customer converted to Lead". Entries written before this keep their old text.
- Error messages on the Potential Customer, stage and source endpoints (e.g. "Potential Customer not found", "Potential Customer has already been converted") and their Swagger docs.
## Unreleased: Open API for the expense, marketing and operations systems

- **Added:** API key **scopes** (`api_keys.scopes`). Every `/open` route now checks a scope (`<resource>:read`/`:write`, `deals:read`, `payments:read`, `payment_schedules:read`, `attachments:read`, `users:read`, `reports:read`, `external_refs:*`) on top of the owner's role gate. `POST /admin/api-keys` takes `preset` (`expense`, `marketing`, `operations`, `legacy`) and/or `scopes` (`422` if unknown); `PUT /admin/api-keys/:id/scopes` replaces them; `GET /admin/api-keys/scopes` lists them. Keys with `scopes: null` (all keys issued before this) get the legacy set (exactly the previous Open API) so nothing existing gains or loses access.
- **Added:** `GET /open/me` (the key's id, owner, role, scopes).
- **Added (Open API):** read-only `GET /open/deals`, `/open/deals/:id`, `/open/deals/:dealId/{quotes,contracts,payments}`, `/open/quotes/:id`; `/open/campaigns` (list, create, `/:id/tasks`, `/:id/progress`); `/open/tasks` (list, create, `PATCH /:id`, `/:id/toggle`); `/open/activities` (list, create); `GET /open/attachments`; `GET /open/users`; `GET /open/companies/:companyId/products` and `PATCH /open/customer-products/:id`; `PATCH /open/{prospects,leads}/:id/status`; `POST /open/prospects/:id/convert`; `GET /open/leads/scoring-model` and `/open/leads/:id/score-breakdown`; `GET /open/reports/{outstanding-balance,lead-source-conversion,source-performance,projects-at-risk,stalled-deals,win-loss-reasons,prospect-source-conversion}` (staff role gates kept). All reuse the staff handlers.
- **Added:** `GET /open/options` also returns `lead_sources`, `prospect_sources`, `prospect_stages`, `pipeline_stages`, `product_categories`, `tags`, `project_statuses`, `task_priorities`, `campaign_types`, `lead_event_types`.
- **Added:** `?updated_since=` (`422` if unparseable) on the Contacts, Projects, Products, Prospects, Leads, Deals, Campaigns, Tasks and Activities lists (staff and Open API), and `sort=updated_at` where those lists sort.
- **Added:** external id mapping; `models.ExternalRef` (`external_refs`), `GET`/`PUT /open/external-refs`, `DELETE /open/external-refs/:id`. Upsert on (system, resource_type, resource_id); `409` when the external id already maps to another record; `403` without the record type's read scope.
- **Added:** marketing consent on Contacts, Prospects and Leads (`marketing_consent`, `consent_updated_at`, `consent_source`, `unsubscribed_at`), set only via `PUT /open/{contacts,prospects,leads}/:id/consent`, copied from Prospect to Lead on convert, filterable with `?marketing_consent=true|false|unknown`.
- **Added:** outbound webhooks; `models.WebhookSubscription`/`WebhookDelivery`, Admin CRUD at `/admin/webhooks` (plus `/events`, `/:id/rotate-secret`, `/:id/test`, `/:id/deliveries`, `/:id/deliveries/:deliveryId/redeliver`). 26 events (`company.*`, `contact.*`, `prospect.*`, `lead.*`, `deal.created/updated/stage_changed/won/lost`, `contract.*`, `payment.*`, `project.*`, `task.*`, `campaign.created`) fired from staff and Open API writes. Deliveries are HMAC-SHA256 signed (`X-Webhook-Signature`), retried with backoff for ~2 days, sent by `notifier.StartWebhookDelivery` every 5s (`FOR UPDATE SKIP LOCKED`). Outside development, URLs must be https and private/loopback addresses are refused at connect time (`WEBHOOK_ALLOW_PRIVATE_URLS`).
- **Changed:** the Open API write log also records `DELETE` and tags campaign/task/activity/deal/customer-product/external-ref paths.
- Docs: `docs/OPEN_API_GUIDE.md` §2c, §10a, §11b–§11j; new `docs/OPEN_API_USE_CASES.md`; spec §8.9 rewritten; swagger now documents every `/open` route (50 paths). Tests: `tests/open_api_integrations_test.go`; `tests/open_api_key_gate_test.go` checks every `/open` route rejects a missing/bogus key and is documented in swagger.
- Known gap (unchanged): Open API product create/update have no Admin-only check, unlike the staff catalog routes.

## Unreleased: Weighted lead scoring (Fit / Behavior / Intent / Recency)

- **Changed:** a Lead's `score` is now `Fit × 40% + Behavior × 35% + Intent × 15% + Recency × 10%` (weights configurable, sum 100), each part normalized to 0–100 first (`internal/scoring`): criteria points ÷ the part's full points (default 75/100/60). Per-occurrence engagement points decay (default −10% every 30 days). Recency is a step table (default within 1 day 100, 7 days 75, 30 days 50, 60 days 25, else 0). Existing Leads are rescored at boot, so scores and `mql`/`sql` classifications change.
- **Added:** bands; `Lead.score_band` (`cold`/`warm`/`mql`/`sql`/`hot` at 30/50/70/85, or grades `d`/`c`/`b`/`a` at 40/60/80), and `marketing_score`/`sales_score` (engagement points split by each criterion's `track`). `classification` is kept: `sql` for a Sales Ready mark or an sql/hot (a/b) band, `mql` for mql (c), else `none`, so `sql` can now come from the score.
- **Added:** `Lead.sales_ready` (manual Sales Ready, backfilled once from `classification = 'sql'`; `PUT` with `sales_ready: false` clears it) and Fit inputs `job_title`, `is_decision_maker`, `location`, `budget_identified` (optional on `PUT`: omitted keeps the stored value).
- **Added:** lead events (`lead_events`): `GET/POST /leads/:id/events`, `DELETE /leads/:id/events/:eventId`, and `POST /open/leads/:id/events` for website/email/marketing tools; 16 signal types (email open/click, website and pricing visits, downloads, webinar, demo request, contact sales, trial, enterprise plan, competitor comparison, integration docs, category search, unsubscribe, bounced email).
- **Added:** criterion fields `personal_email`, `company_revenue`, `job_title`, `decision_maker`, `location`, `budget_identified`, `event`, `no_activity_days`, `company_lead_count` (plus the earlier `has_email`, `company_industry`, `company_size`, `business_unit`, `activity_*`, `status`, `has_tag`, `has_interest_item`); criteria gain stored `category` (for `event`/`has_tag` a choice), `threshold` and `track`. Negative points are penalties. Create/Update `422` an unknown field/event type, a disallowed category or an out-of-range threshold. 29 default criteria from the B2B benchmark are seeded per category that has none.
- **Added:** `GET /leads/scoring-model` (sales pipeline roles) and `PUT /admin/lead-scoring-model` (Admin; full replace of weights, full points, recency tiers, decay, band style and thresholds).
- **Changed:** `GET /leads/:id/score-breakdown` returns `score_exact`, `band`, `band_style`, `sales_ready`, per-part `points`/`full_points`/`score`/`weight`/`weighted`/`items`, `marketing_score`, `sales_score`, `last_engaged_at`, `days_since_engaged` (the flat `matched` list is gone).
- **Added:** `GET /leads?sort=-score`; score, then most recent engagement, then newest id.
- **Fixed:** scores follow every input: status moves, bulk tagging, activities and events created/deleted, Company edits, a Lead joining or leaving a Company (its colleagues' "same company" count), criteria/model changes. A Lead converted from a Prospect is scored on creation. A daily pass (`notifier.StartLeadScoreRefresh`) keeps Recency and decay current; converted Leads keep their score from conversion.
- Docs: `docs/OPEN_API_GUIDE.md` §11 documents `POST /open/leads/:id/events` and the scoring fields on `PUT /open/leads/:id`. Tests: `internal/scoring/scoring_test.go`, `tests/lead_scoring_test.go`.

## Unreleased: Lead list status handling

- **Fixed:** `PUT /leads/:id` (and `PUT /open/leads/:id`) answered `422` `fields.source: ["invalid"]` on every save of a Lead converted from a Prospect, because the Lead kept its Prospect-only source (e.g. `Marketing Campaign`) and Update re-checked it against the active Lead sources. An unchanged `source` is no longer re-checked; a changed one still must be active. `PUT /deals/:id` does the same for an unchanged `channel`. Regression-guarded: `TestLeadUpdate_KeepsUnchangedInactiveSource`, `TestDealUpdate_KeepsUnchangedInactiveChannel`.
- **Added:** `GET /leads/status-counts`; Lead counts per status under `GET /leads`' filters (status itself ignored), in one grouped query, for the Leads list's status-pill counts. `salesPipelineRoles`. `applyLeadLikeFilters` is now the status filter plus `applyLeadLikeScopeFilters` (everything else), which the new endpoint uses. Tested by `TestLeadStatusCounts`.
- Swagger: the `assigned_to` param descriptions no longer cut off at an escaped quote.

## Unreleased: Refactor and docs pass

**People and records.**
- **Fixed:** `POST /companies/:id/restore` returned `500` when a live Company had since taken the deleted one's website domain (unique index). It now returns the same `409` as Create.
- **Fixed:** `POST /contacts` (and a `PUT /contacts/:id` that changes `company_id`) accepted a `company_id` naming no Company and saved a Contact attached to nothing. It is now `422` with `fields.company_id: ["not_found"]`, as `POST /contacts/import` already answered. Resending a Contact's current `company_id` isn't re-checked, so Contacts of a deleted Company stay editable. Regression-guarded: `TestContact_CompanyIDMustExist`.
- **Fixed:** `POST /companies/import` wiped a matched Company's `industry`, `size` and `website` (with its derived domain) when those CSV cells were empty. An empty cell now keeps the stored value, as the contacts import does. Regression-guarded: `TestImportCompanies_BlankCellsKeepStoredValues`.
- **Fixed:** the company import's name fallback matched a Company whose website was on a different domain from the row's, then moved that Company's website. It now applies only when the row or the Company has no website, as the spec says; a same-named row on another domain creates a new Company. Regression-guarded: `TestImportCompanies_SameNameOtherDomainIsNewCompany`.
- **Fixed:** a contacts-import `company_id` such as `12abc` was read as `12`. It is now an `invalid company_id` skipped row. Regression-guarded: `TestImportContacts_RejectsNonNumericCompanyID`.
- Refactors with no contract change: one `checkNewAssignee` helper for the task and bulk-reassign assignee checks; shared merge snapshot/field helpers; the import handlers split into parse, lookup and save steps; `managerRoles` names the Admin/Sales Manager gate once in `routes.go` (it was built inline for Deal reassign and `/reports`, and `prospectRoles` was a copy of `salesPipelineRoles`). Comments that told the history of a change now describe current behaviour.
- Docs: spec §1.7 gains a route-gate table and an accurate Production row; §2 lists the real role enum; Company/Contact `DELETE` are described as soft deletes (not `status: archived`); `is_primary` and FR-CRM-012 are documented as built; §6.2 describes the CSV-only import and its matching rules. `docs/OPEN_API_GUIDE.md` now documents the Contact/Prospect/Lead duplicate `409` with `?allow_duplicate=true` (it said those had no dedupe), the Production-owner `403`s and the `assigned_to` `422`. Swagger: Contact validation failures are listed as `422`, not `400`.

**Money and lifecycle.**
- `PATCH /deals/:id/stage` and `PATCH /deals/:id/reassign` no longer write `value`, so a quote accepted between the read and the save can't have its synced value overwritten by the stale row.
- Fix: a quote's `discount_total` cap is now the subtotal the quote prints (`utils.ComputeQuoteTotals`, each line rounded to satang). It used to be the unrounded sum, so a discount equal to the printed subtotal could be refused with a `422` (e.g. three lines of 100 at 33.333% off: 200.01 printed, 200.001 unrounded). Regression-guarded by `TestQuoteLifecycle_DiscountCapUsesRoundedSubtotal`.
- The quote and contract "changed meanwhile" re-check is one helper (`lockStatusUnchanged`). The moves that take a Deal out of Won share `guardLeavingWon`, and the stage-change company Activity shares `logDealStageActivity`. `dealReceivable` moved to `deal_money.go`.
- The Deal value an Accepted quote syncs is `utils.DealValueFromQuote`, used by both the quote handlers and the boot backfill (`database.BackfillDealValueQuotes`), along with `utils.SameMoney`.
- `GET /payments/export` pages through the shared `exportStream` and no longer has its own loop. New test: an export longer than one page holds every payment exactly once, in order.
- `GET /dashboard/summary` loads open Deals' close dates once for both `forecast_trend` and the coverage/overdue/undated figures, not twice.
- Swagger: the Deal, Quote and stage-move endpoints now document their validation errors as `422`, which is what they return (several said `400`). The `409` notes include the "changed meanwhile" conflict. Quote `PUT` no longer lists `422` twice. Regenerating also picked up the `/team-members` `role` field from #81. Response bodies are unchanged.
- Spec: §7.1 Deals, §7.4 quote lifecycle (adds `POST /quotes/:id/duplicate`), §7.5 Payments (adds the full `Payment` shape and the list totals), §8.1 Contracts and the §9 coverage/forecast notes now describe current behaviour, with the history notes removed. New §6.3 covers how CSV exports page and stream.
- Trimmed history-narrating comments in the quote, contract and dashboard code.

## Unreleased: Review follow-ups

**Payment schedule cap under concurrency.**
- **Fixed:** `POST /deals/:dealId/payment-installments/bulk` checked the receivable cap outside its transaction, without a lock, so batches sent at the same moment that each fit alone could together schedule more than the Deal's receivable. The check now runs in the insert transaction under the Deal row lock (the lock payment saves already take). Regression-guarded: `TestPaymentInstallmentBulkCreate_ConcurrentBatchesStayWithinReceivable`.
- `GET /quotes/:id` now shares `GET /quotes`' single joined query (quote + live Deal title). Responses are unchanged, and it now answers `500`, not `404`, on a real database error.

**Go 1.26.** `go.mod` is `go 1.26.8` (Dependabot's `golang.org/x/crypto` v0.57.0 needs Go 1.26). CI's `setup-go` and the Dockerfile's build stage (`golang:1.26-alpine`) moved to 1.26, and `govulncheck` to v1.8.0. Go 1.25 is out of support. Install golangci-lint with Go 1.26 too, since a binary built with an older Go refuses the module.

**Quotes priced before the tax-inclusive VAT fix keep their totals.**
- The 2026-10-01 fix (#77) stopped `incl_tax` quotes from adding VAT on top of their prices, but it also recalculated quotes made before it, so a quote a customer had already received showed a lower total and receivable. A one-time boot migration (`KeepLegacyInclTaxQuoteTotals`, `data_migrations` row `legacy_incl_tax_quote_totals`) switches every sent/accepted/rejected `incl_tax` quote with VAT on, created before the fix merged (2026-10-01 04:43 UTC), to `excl_tax`. That is exactly the old calculation (prices + 7% VAT), so the total, PDF and receivable return to what the customer saw. Drafts and quotes created after the fix keep the corrected tax-inclusive calculation.
- A Deal whose value was linked to one of those quotes is unlinked with its value unchanged (the boot never rewrites revenue); it links again the next time one of its quotes is accepted. No audit rows. Regression-guarded: `TestKeepLegacyInclTaxQuoteTotals`.

**CSV exports past 500 rows.**
- **Fixed:** the companies, contacts, deals, products and projects exports skipped and repeated rows once they had more than one 500-row page. The later pages used `FindInBatches`, which pages by id and kept the first page's offset, while the export sorts by `created_at`. Exports now page with LIMIT/OFFSET in their own order, with an `id` tie-breaker. Regression-guarded: `TestExport_PagesNeitherSkipNorRepeatRows`.

**Task owners, reassign audit, contract gate.**
- `GET /team-members` rows now include `role`, so assignee pickers can leave out Production users.
- Task `assigned_to` must be an active user in a sales-pipeline role (Admin/Sales Rep/Sales Manager/Marketing), else `422` on field `assigned_to`. This applies to `POST /tasks`, `PATCH /tasks/bulk-reassign` and `POST /campaigns/:id/tasks`, and to `PATCH /tasks/:id` only when `assigned_to` changes (so a task whose owner was deactivated can still be edited). `null` is still allowed. Production can't own Tasks: the spec limits it to Projects, and moving a user to Production already hands their pending Tasks to someone else.
- Reassigning a deactivated, deleted or Production-bound user's records (`reassign_to` on `PUT /users/:id`, `DELETE /users/:id`, `PATCH /users/bulk-deactivate`) now also writes a `deal`/`reassigned` audit row for each moved Deal (before/after `assigned_to`, same as `PATCH /deals/:id/reassign`), in the same transaction and in one batched insert. The `user`/`records_reassigned` summary row is unchanged. Leads, Prospects and Tasks get no per-record row, since they have no single-record reassign audit anywhere else.
- When "require a signed contract before Won" is on, a contract now counts only if it is stored as `signed` **and** has a `signed_file_url` and `signed_date` (set by `POST /contracts/:id/upload`). Older contracts marked `signed` by hand with no file no longer count (accepted by the product owner).
- No change needed to `computeOutstandingRow`: it already uses `utils.DealReceivable`, and no duplicate receivable code is left.

**Frontend:** task assignee pickers shouldn't offer Production or inactive users, and should show the `assigned_to` `422`. Deals whose only "signed" contract has no uploaded file now get `422` `fields.stage: ["requires_signed_contract"]` when moved to Won with the gate on. Upload the signed file to fix this.

Regression-guarded: `tests/task_assignee_test.go`, `TestUserBulkDeactivate_ReassignAuditsEveryDeal` and new checks in `TestUserDeactivate_ReassignTo`, `TestUpdateStage_LegacySignedContractWithoutFileDoesNotSatisfyGate`.

**Deal value follows the Accepted quote**
- New nullable `deals.value_quote_id` (FK `quotes`, `ON DELETE SET NULL`), JSON `value_quote_id`. Single-Deal responses (`GET`/`PUT /deals/:id`, also `PATCH /deals/:id/stage`, `PATCH /deals/:id/reassign`, `POST /deals/:id/restore`) add read-only `value_quote_number` (string or null). Lists don't include it.
- When a quote with priced items (subtotal > 0) becomes Accepted (created as `accepted`, or `PUT /quotes/:id` to `accepted`), the same transaction sets the Deal's `value` to the quote's pre-VAT taxable amount rounded to satang (revenue is the taxable amount, spec §7.4) and `value_quote_id` to the quote. It writes a `deal` audit row `value_synced`: before `{value, value_quote_id}`, after `{value, value_quote_id, quote_number}`. An Accepted quote with no priced items (an uploaded PDF) changes nothing.
- When that quote is rejected, `value_quote_id` is cleared and `value` stays as it is. Audit: `value_unsynced`, before `{value, value_quote_id, quote_number}`, after `{value, value_quote_id: null}`. Only drafts can be deleted, so a synced quote can't be deleted through the API. If the row is ever removed, the FK clears the link.
- While `value_quote_id` is set, `PUT /deals/:id` with a `value` that differs from the stored one (by more than `utils.MoneyEpsilon`) is `422` with `fields.value: ["synced_from_quote"]`, and the message names the quote number. Resending the stored value is fine. The check is repeated under the Deal row lock, so a quote accepted at the same moment can't be overwritten. A full-row Deal save never writes `value_quote_id` (GORM create-only field). Lead/Prospect convert is unchanged.
- Boot backfill (runs once, `deal_value_quotes_backfill`): each non-deleted Deal whose latest Accepted quote has priced items is linked **only when its value already equals that quote's rounded taxable amount** (within `utils.MoneyEpsilon`). A Deal whose value differs is left unlinked and unchanged, and is only counted in the boot log, so the boot never rewrites revenue. No audit rows are written.

**Payments export**
- New `GET /payments/export`, Admin/Sales Manager only, the same gate as the other CSV exports. It uses the same CSV helpers: formula-injection guard and no BOM. Filename `payments-YYYYMMDD.csv`. Rows run oldest `paid_at` first.
- Columns: Paid At (YYYY-MM-DD, server-local), Document Number, Deal ID, Deal, Company, Amount, WHT Amount, Total (amount + WHT), Method, Installment ID, Installment Due Date, Note, Created By.
- Filters: `date_from`/`date_to` on `paid_at` (inclusive server-local days, `422` on a bad or reversed range), `deal_id`, `company_id`, `method` (`422` when invalid).
- Leaves out soft-deleted Payments and Payments on soft-deleted Deals.

**Frontend:**
- Show the Deal value as synced (read-only, "from quote QT…" via `value_quote_number`) while `value_quote_id` is set, and handle the `synced_from_quote` 422 on `fields.value`. Refetch the Deal after accepting or rejecting a quote, since its `value` may have changed.
- Add a payments CSV download for Admin/Sales Manager that passes the filters above.

Regression-guarded: `tests/deal_value_sync_test.go`, `tests/payments_export_test.go`. Swagger regenerated.

**Merge duplicate companies and contacts.**
- New `POST /companies/:id/merge` and `POST /contacts/:id/merge`, body `{ "source_ids": [...] }` (1–20 ids). `:id` is the record that survives. Admin/Sales Manager only (`403` otherwise). `422` on `fields.source_ids` when the list is empty, over 20, contains the target, or repeats an id. `404` when the target or a source doesn't exist or is deleted, with the missing ids in the message.
- One transaction. Target and sources are locked in id order, so concurrent merges wait for each other instead of deadlocking.
- Every reference to a source moves to the target, soft-deleted rows included. For a Company: Contacts, Deals, Leads (`company_id` and `referred_by`), Prospects, Projects, Customer Products, company Activities/Attachments/Tasks, and dormant-company notification logs. For a Contact: Deals, contact Activities/Tasks, and Lead `referred_by`. Contacts can be merged across Companies; the target keeps its `company_id` and a moved Deal keeps its own Company.
- The target keeps its non-empty fields. Empty ones take the first non-empty value from the sources, in `source_ids` order, and tags are unioned (lowercased, deduped). A source value for a field that identifies the record isn't copied if it differs from the target's; it's reported in `conflicts` instead. Those fields are Company `website` (by domain), `tax_id` and `branch_code`, and Contact `email` and `phone`. A Company merge keeps at most one Primary Contact.
- Sources are soft-deleted, so they're in Trash and no longer count as duplicates for the `409 duplicate_of` check. Restoring one gives back a record with nothing attached. A Company source's derived domain is cleared, so restoring it can't hit the unique domain index.
- Audit: `merged` on the target (`before` snapshot; `after` has `source_ids`, `moved`, `filled`, `conflicts`) and `merged_into` on each source (`after.target_id`).
- Response `200 { data: { target, moved: { <table>: n, ..., total }, filled: [field], conflicts: [{ field, source_id, value }] } }`.
- The dormant-company rule now skips soft-deleted Companies. It read `companies` without the soft-delete filter, so a deleted or merged Company could still raise "Company gone quiet".

**Frontend:** the natural entry point is the `409` duplicate envelope (`error.duplicate_of`) on Contact create, plus a "Merge into…" action on the Company/Contact detail page, shown to Admin/Sales Manager only. Show a confirmation with the list of sources. Afterwards, show `conflicts` (values that were not kept) and `moved.total`, then navigate to the target. Merged sources appear in Trash. Warn that restoring one brings back an empty record.

Regression-guarded: `tests/merge_test.go`, `TestCompanyDormantRule_SkipsDeletedCompany`. Swagger regenerated.

## 2026-10-01: Pipeline coverage and forecast

`GET /dashboard/summary` (spec §9) now counts coverage and the forecast trend by when open Deals are expected to close. Days are server-local (`calendar.ParseLocalDay`, `calendar.Today`, new `calendar.QuarterStart`).

- **`pipeline_coverage_ratio` is this quarter's pipeline over this quarter's target.** The numerator is open Deals with `expected_close_date` in the current calendar quarter (new field `quarter_pipeline_value`), including ones earlier in the quarter that are now overdue. It used to be all open pipeline, including Deals past their close date and Deals due in later quarters. Deals with no `expected_close_date` are left out.
- **New `overdue_pipeline_value` / `overdue_pipeline_count`**: open Deals whose `expected_close_date` is before today.
- **New `undated_pipeline_value` / `undated_pipeline_count`**: open Deals with no `expected_close_date` (or one that isn't a readable date), so the pipeline coverage leaves out is still shown.
- **`forecast_trend` keeps overdue Deals.** An open Deal past its close date goes into the current month's point instead of being dropped. Each point gains `overdue`: the part of its `value` from overdue Deals (`0` on every point but the first).
- **`forecast_trend` applies the dashboard filters** (`business_unit`, `business_unit_item`, `channel`, `assigned_to`, `company_tag`). It used to ignore them all.
- The new figures and `forecast_trend` don't apply the date window (`date_from`/`date_to`/`period`, which counts by `created_at`). They're defined by close date, and the window would drop an older Deal still due this quarter. Existing fields keep their names. `open_pipeline_value` is unchanged.

**Frontend:** new fields on `GET /dashboard/summary`: `quarter_pipeline_value` (coverage numerator), `overdue_pipeline_value`, `overdue_pipeline_count`, `undated_pipeline_value`, `undated_pipeline_count`, and `overdue` on each `forecast_trend` point. Coverage numbers will usually drop. Show the overdue and undated amounts next to the coverage card, and the current month's `overdue` on the forecast chart (it's part of that month's `value`, not extra).

Regression-guarded: `tests/dashboard_coverage_forecast_test.go`, `TestQuarterStart`. Swagger regenerated.

## 2026-10-01, Quote search; `GET /quotes/:id` registered

- **New `GET /quotes`** (`search`, `page`, `per_page`) for the frontend's global search: matches quote `number`, `reference_number` or the Deal title (case-insensitive), newest first, in the `GET /deals` envelope. Rows are the Quote plus `deal_title`; quotes on soft-deleted Deals are left out. Sales-pipeline roles only (Production `403`), no per-rep scoping (same as `GET /deals`).
- **Fixed: `GET /quotes/:id` was never registered.** The spec listed it and the frontend's full-page Quote editor calls it, but every request was a `404`. It now returns the Quote (effective status) plus `deal_title`. Sales-pipeline roles only; `404` for a missing Quote or a soft-deleted Deal.

Regression-guarded: `tests/quote_search_test.go`. Swagger regenerated.

## 2026-10-01: Review round 2

**Access.**
- Production is now `403` on every `/companies*` and `/contacts*` route (including `/companies/:companyId/products|projects` and `PATCH /customer-products/:id`) and on the top-level `/quotes/:id*`, `/payments/:id`, `/payment-installments/:id` and `/contracts/:id*` routes, including both `export-pdf` (spec §1.7). Its Projects page is unaffected: `GET /projects` already returns `company_name`. **Frontend:** hide the Projects page's "View company" action for Production.
- Marketing keeps Sales Rep access to all of the above.
- `DELETE /companies/:id` and `DELETE /contacts/:id` are Admin/Sales Manager only (`403` for Sales Rep/Marketing), like trash/restore. **Frontend:** hide the delete action for other roles.
- `DELETE /companies/:id` returns `409` while the Company has an open or Won Deal that isn't deleted.
- Single Company/Contact delete and restore write `company`/`contact` audit entries (`deleted`, `restored`).
- The Open API `/open/companies`, `/open/contacts`, `/open/leads` and `/open/prospects` routes are `403` for a key owned by a Production user, like `/open/deals`. `/open/projects` and `/open/products` are unchanged.

**Users and ownership.**
- Deactivating a user (`PUT /users/:id` with `status: "inactive"`, `PATCH /users/bulk-deactivate`), deleting one (`DELETE /users/:id`), or moving one to a role that can't own pipeline records (Production) accepts an optional `reassign_to`: an active Admin/Sales Rep/Sales Manager/Marketing user, not one of the users being removed (`422` on field `reassign_to` otherwise). Their open Deals (status `open`), Leads and Prospects (not converted or disqualified) and pending Tasks move to that user in the same transaction, with one `records_reassigned` audit row per user giving the counts. Closed records keep their owner. On `DELETE`, `reassign_to` can be a query param or a JSON body.
- Those responses now report `open_records` (`{deals, leads, prospects, tasks, total}` still owned), and `reassigned` (same counts plus `user_id`, `reassign_to`) when `reassign_to` was given, so the UI can offer a reassign. **`DELETE /users/:id` and `PATCH /users/bulk-deactivate` now return `200` with a body instead of `204`.** `PUT` adds the two fields to the user object. Bulk returns arrays: `open_records` per listed user (with `user_id`) and `reassigned` per user that had records moved. `bulk-activate` still returns `204`.
- An Admin can't change their own role or deactivate or delete themselves (`422`, on field `role`/`status`/`id`/`ids`). Nobody can demote, deactivate or delete the last active Admin (`409`). The check locks the active Admin rows, so two Admins removing each other at the same time can't both succeed.
- `PUT /users/:id` writes `role_changed` and `activated`/`deactivated` audit rows (bulk was already audited).
- Deal `assigned_to` must be an active user in a sales-pipeline role (`422` on field `assigned_to`) on `POST /deals` (and Lead Convert, which shares the check), `PATCH /deals/:id/reassign`, and the deal/lead/prospect `bulk-reassign`. `PUT /deals/:id` checks it only when it changes, so a deal whose owner was deactivated can still be edited.
- On `PUT /deals/:id` a Sales Rep or Marketing user can keep their deal or claim an unassigned one, but not unassign it or give it to someone else (`403`).
- `PUT /deals/:id` audits `value`/`company_id` changes (`updated`) and `assigned_to` changes (`reassigned`, the same shape as `PATCH /deals/:id/reassign`, so Sales Managers see them), with before/after.

**Quote and contract lifecycle.**
- Supersedes the 2026-10-01 Accepted-quote pricing lock: an Accepted or Rejected quote is now fully read-only, so any change other than an allowed status move is `409` (it was a `422` with `fields` code `accepted_locked` for pricing fields only). Nothing in the frontend read `accepted_locked`.
- Quote status moves follow a fixed table (`models.CanTransitionQuoteStatus`): draft → sent/accepted/rejected, sent → draft/accepted/rejected, accepted → rejected, rejected → nothing. A Sent quote past its validity date (shown as `expired`) can't be accepted; move it back to draft with a new `validity_date`, or duplicate it. Anything else is `409`.
- An Accepted or Rejected quote is read-only: a `PUT` that would change any field other than `status` is `409`. Resending the stored values, or sending only `{"status": "rejected"}`, is fine.
- One Accepted quote per Deal. Accepting (or creating as accepted) while another quote of the Deal is Accepted is `409` naming that quote's number; reject it first. The Deal row is locked, so two concurrent accepts can't both win. Every quote save also re-checks the stored status under a row lock, so a stale full-row `PUT` can't overwrite a concurrent status change (`409`, reload).
- `DELETE /quotes/:id` only deletes drafts (`409` otherwise).
- `POST /quotes/:id/duplicate` sets the new `revision_of_id` (the chain's root quote, FK, `ON DELETE SET NULL`) and `revision_no` (chain max + 1; `0` on an original). The original is not changed.
- Quote Create/Update return `422` with `error.fields` for: item `qty` ≤ 0, `price` < 0, `discount_percent` outside 0–100 (keys `items[i].qty` etc.), `discount_total` above the items' subtotal, `wht_rate` outside 0–100, and an `issue_date`/`validity_date` that isn't a date.
- A contract becomes `signed` through `POST /contracts/:id/upload`. Create with `status: "signed"` is `422`, and so is `PUT` unless the contract already has a signed file and `signed_date`.
- A contract whose stored status is `signed` is locked: any `status`/`quote_id`/`end_date` change is `409`, and a second signed upload is `409`. Further files go on as Attachments. A signed contract past its `end_date` stays locked.
- Quote and contract status changes write a `status_changed` audit entry (`entity_type` `quote`/`contract`, before/after `status`).

Regression-guarded: `tests/quote_lifecycle_test.go`, `tests/contract_lock_test.go`.

**Duplicates, convert and import.**
- `POST /leads`, `POST /prospects` and `POST /contacts` return `409` when a non-deleted record of the same kind has the same email (case-insensitive) or phone (digits only, `+66` read as a leading `0`; `utils.NormalizePhone`). The body is the usual `CONFLICT` envelope plus `error.fields` (`{"email": ["duplicate"]}` and/or `{"phone": ["duplicate"]}`) and `error.duplicate_of` (matching ids, at most 10). **The frontend should show the match and offer to resend with `?allow_duplicate=true`**, which skips the check. Contacts are checked across all Companies. Updates are not checked.
- Lead and Prospect Create/Update: `assigned_to` must be an active user in a sales-pipeline role (`422` on `assigned_to`, `validateAssignee`). Update only checks an owner that changed, so resending a since-deactivated owner still saves.
- Both convert endpoints reuse a Contact already in the target Company with the same email (case-insensitive) instead of always creating one. A Company they create is never nameless: new optional body field `company_name`, else the source record's soft-deleted Company's name, else the Lead/Prospect's name. With none of those it's a `422` asking for `company_id` or `company_name`.
- `POST /contacts/import` matches on lower(email) **within the row's Company** only, so a Contact is never moved to another Company (a same-email row for another Company creates a new Contact). An empty phone/role_title cell keeps the stored value. A `company_id` that names no Company is a `422` before anything is written.
- Both imports save each row under a savepoint. A row Postgres rejected used to abort the transaction, so every later row failed and the import was a `500`. Now that row is reported in `errors` and skipped. A row with a NUL byte is skipped while parsing, since it failed the batched lookup query for the whole file.

Regression-guarded: `tests/duplicate_detection_test.go`, new cases in `tests/import_test.go` and `tests/lead_company_test.go`, `internal/utils/contact_match_test.go`.

**Won deals and payments.**
- A Won Deal with money attached (a non-deleted Payment, any Payment Installment, or a Contract stored as `signed`) is protected. `DELETE /deals/:id` and any move out of Won (`PUT /deals/:id` or `PATCH /deals/:id/stage`, to an open stage or Lost) are `409` with `error.code` `WON_DEAL_PROTECTED` for anyone but Admin/Sales Manager. A manager must pass `?reason=` (query string, max 500 chars). Without it the answer is `409` `REASON_REQUIRED`, so the frontend can ask for a reason and retry.
- **`PATCH /deals/bulk-archive` now returns `200 { archived: [...], skipped: [{ id, reason: "won_deal_with_money" }] }`** (was `204`). Protected Deals are skipped, not archived, and the rest of the batch still goes through. Lead/Prospect bulk archive is unchanged (`204`).
- Audit log: a Deal `DELETE` writes `deleted` (with the manager's `reason` when forced) and Restore writes `restored`. A forced un-win writes `won_reversed` with the reason, on top of the usual `stage_changed`.
- `PATCH /deals/:id/stage` into a Lost stage requires `lost_reason` (`422`, `fields.lost_reason`), like `PUT`. A Deal that is already Lost with a stored reason can still be repositioned without one.
- Payments are soft-deleted now (`AuditedModel`; AutoMigrate adds `deleted_at`/`created_by`/`updated_by`/`deleted_by`). A deleted Payment drops out of the Payments list and totals, installment statuses, the outstanding-balance report and the payment-installment rule, all through GORM's default scope.
- Payment Create/Update/Delete write `payment` audit entries (`created`/`updated`/`deleted`, before/after). Payment-installment Update/Delete write `payment_installment` entries.
- New payment checks:
  - Create on a Lost Deal is `422` (`fields.deal_id`).
  - `paid_at` later than today (server-local) is `422` (`fields.paid_at`).
  - A non-empty `document_number` already used by another non-deleted Payment, on any Deal, is `409`. Update only checks this when the number changes.
  - If cash + WHT would pass the Deal's receivable (the Outstanding Balance rule: latest Accepted Quote incl. VAT when it has priced items, else Deal value) by more than `utils.MoneyEpsilon`, the request is `422` `fields.amount: ["exceeds_receivable"]` unless the body sends `allow_overpayment: true`. Update only checks this when the payment's own cash + WHT goes up.
  - Saves lock the Deal row, so concurrent payments are checked one at a time.
- Deleting an installment also unlinks deleted Payments that pointed at it.
- `utils.ErrBulkSkip` lets a `BulkUpdate` apply leave one row alone without failing the batch.

Regression-guarded: `tests/won_deal_protection_test.go`, `tests/payment_guards_test.go`. Swagger regenerated.

## 2026-10-01, Quote money fixes: tax-inclusive VAT, satang rounding, Accepted lock, schedule cap

- **Tax-inclusive quotes no longer charge VAT twice.** With `price_type: "incl_tax"` and VAT on, `ComputeQuoteTotals` backs VAT out of the prices (taxable = net × 100/107, VAT = net − taxable) instead of adding 7% on top. Affects the quote PDF, the Outstanding Balance receivable and expiring-soon `total_value`. `excl_tax` and VAT-off quotes are unchanged. WHT stays on the pre-VAT amount.
- **Totals round to satang at every step** (line, subtotal, net, taxable, VAT, WHT; grand total from the rounded parts), half up like the frontend, so the PDF's printed lines add up exactly. A receivable can move by a satang.
- **Accepted quotes' pricing is locked.** Superseded the same day by Review round 2 above: an Accepted or Rejected quote is now fully read-only, and any change other than an allowed status move is `409`. (As first merged, this was a `422` with `fields` code `accepted_locked` for pricing fields only.)
- **Generated payment schedules can't exceed the receivable.** `POST /deals/:dealId/payment-installments/bulk` returns `422` (`exceeds_receivable`) when existing + new installments would total more than the Deal's receivable (skipped when it's 0).
- **`Deal.won_at`** (new nullable, indexed column): when the Deal became Won. A `BeforeSave` hook on `Deal` sets it on the way into status `won` (Kanban stage move, `PUT`, create, Lead convert), keeps it on later re-saves, and clears it when the Deal reopens or is lost. On boot, `database.BackfillDealWonAt` fills it for won Deals that don't have one (from `stage_entered_at`, else `updated_at`) and clears it on Deals that aren't won. It only touches rows that are out of step, so it runs again on every boot.
- **`GET /dashboard/summary`**: `won_value`, `win_rate`, the Won/Lost bars in `stage_breakdown`, and the won/lost numbers in `industry_breakdown` and `team_performance` now count Deals **won or lost inside the window**: won by `won_at`, lost by `stage_entered_at`. Before, they counted Deals created in the window. `revenue_trend` and `annual_revenue_trend` now bucket by `won_at`. Open-pipeline figures still go by `created_at`. `avg_deal_size` is now the average of Deals won in the window (FR-CRM-057), not of every Deal. New fields: `deals_count` (Deals matching the filters) and `total_deals_count`.
- **`GET /reports/win-loss-reasons`** (and its CSV export): the date range now filters on when the Deal closed, not on `created_at`.
- **`PipelineStage.default_probability`** (read-only, on every `/admin/pipeline-stages` response): the probability a Deal gets in that stage when none is sent (`utils.DefaultProbabilityFor`). The frontend uses this in place of its own table.
- **`Contract.effective_status`** (read-only, on every contract response): `expired` once a `signed` contract's `end_date` has passed, using the server-local day. `status` stays `signed`, so the signed-contract Won gate still counts the contract.

Regression-guarded: `tests/quote_money_test.go`, `tests/dashboard_won_metrics_test.go`, `tests/contract_effective_status_test.go`, `internal/utils/quote_totals_test.go`, `internal/models/contract_test.go`.

## 2026-09-28, Review pass: sessions, access, deal states, report dates, deploy hardening

Fixes from a full review of auth, handlers, reports and infrastructure.

**Sessions and access.**
- The caller's role now comes from the DB on every request (cached with `is_active`/`token_version`), not the login token's claim. A role change, Admin password reset, deactivation (single or bulk) or delete bumps `token_version`, so the user's existing tokens stop working immediately.
- `POST /auth/change-password` also revokes the caller's older tokens and returns a fresh one in `data.access_token`. **The frontend must store it**, or the user is signed out after changing their password.
- `POST`/`PUT /users` return `422` for an empty or unknown `role`. Creating a user with `status: "inactive"` now really stores them inactive.
- Login checks the password before reporting "Account is inactive".
- `GET /attachments` requires `related_type` + `related_id` (`422`) and checks access to the parent record. Deal, quote and prospect attachments are `403` for Production, and a missing parent is `404`. `POST /attachments` checks the parent exists and the caller may write to it (`404`/`403`) before storing a file. `external_url` must be http(s). `/uploads/:key` now also requires a changed password.
- The login rate limit keys on the real client: `X-Forwarded-For` is only read from `TRUSTED_PROXIES` peers, right to left, so a client-sent value can't pick a fresh bucket.

**Explicit `false` on Create.** Products, quote templates, option-list items, pipeline/prospect stages and lead scoring criteria now keep `is_active`/`vat_enabled: false` (`utils.CreateKeepingFalse`), like users above.

**Deals, Leads, Prospects.**
- Moving a Won/Lost deal to an open stage (Kanban `PATCH /deals/:id/stage` or `PUT`) sets status `open` and clears `lost_reason`. A `PUT` that omits `stage`/`status` keeps the stored values instead of blanking them.
- `POST /leads/:id/convert` runs Deal Create's checks: value/date, stage/channel/business unit, `lost_reason` for Lost (new optional `deal.lost_reason`), the signed-contract gate for Won, `CanWrite` on `assigned_to`. The status follows the stage.
- Both convert endpoints lock the row, so a concurrent second convert is `409` instead of a duplicate Deal/Company/Contact. A missing explicit `company_id`/`contact_id` is `404` (was `500`); a contact from another Company is `422`.
- Lead `status` must be New/Contacted/Qualified/Disqualified (`422`; over 16 chars was a `500`). A Lead or Prospect `PUT` without `status` keeps it.
- Searched Lead/Prospect lists keep their sort order (they had no `ORDER BY` with the Company join).

**Reports and dates.**
- `date_from`/`date_to` on the lead/prospect source-conversion, top-referrers, win/loss, sales-cycle, dashboard summary, lead/prospect summaries and `/audit-log` (and their CSV exports) are inclusive server-local days (`utils.ParseDateRange`). They were UTC midnight, which dropped 00:00–07:00 Bangkok and most of the last day. A malformed or reversed range is `422`, with the same message everywhere (`/pipeline/overview` included, which had its own wording). `from`/`to` are accepted as aliases wherever `date_from`/`date_to` are.
- A Sent quote stays `sent` through its whole validity date and shows `expired` from the next local day. The same applies to expiring-soon and the `quote` notification rule. Expiring-soon `total_value` is now the grand total (discounts, VAT, WHT).
- Dashboard trends no longer repeat or skip a month on the 29th–31st, and bucket months at Bangkok midnight.
- `sort=company_name` with filters on `/deals` and `/contacts` returned `500` ("ambiguous column"). Filter columns are now table-qualified, with an id tie-breaker.
- Top referrers, customers-by-product-status, campaign progress and the `has_won_deal` filter ignore soft-deleted rows.
- **Sales cycle never worked:** the audit JSON was never scanned, so `by_stage` was empty and `avg_sales_cycle_days` 0 (also on the dashboard). It now returns real figures and narrows audit rows in SQL.

**Deploy and background jobs.**
- `internal/server.New` builds the app for both `main` and the tests (error handler, recover, body limit), so the test suite exercises the production stack.
- The body limit is 11 MB (the 10 MB upload limit was unreachable behind Fiber's default 4 MB), with 2-minute read/write/idle timeouts.
- The Dockerfile creates a writable `/app/uploads`; local-storage uploads failed with "permission denied" as the non-root user.
- Graceful shutdown on SIGTERM (20s drain, jobs stopped via context). Every job tick recovers from panics. `railway.toml`: restart `ALWAYS`, `drainingSeconds = 30`.
- `/health` pings the DB (`503` when unreachable).
- The DB pool is bounded (`DB_MAX_OPEN_CONNS`, `DB_MAX_IDLE_CONNS`, `DB_CONN_MAX_LIFETIME`, `DB_CONN_MAX_IDLE_TIME`).
- Boot migrations, backfills and seeds run under a Postgres advisory lock, so replicas booting together don't race. The tag-lowercasing and `previous_stage` backfills no longer rewrite or scan every row on each boot.
- Task due reminders claim each task before emailing (at most once across instances). A deleted, inactive or email-less assignee is stamped rather than retried every 15 minutes.
- Forecast snapshots skip the day on a query error (instead of writing zeros), use the local date, and retry hourly.
- The seeded Admin uses `ADMIN_INITIAL_PASSWORD` if set. Otherwise the generated password is printed once to stderr outside development.
- CI builds the Docker image, boots it against Postgres, and checks `/health` and a clean stop.
- `TEST_DB_NAME` overrides the test database.
- A negative or malformed `JWT_EXPIRY_HOURS` now falls back to 720 with a log line (a negative value was accepted before).

**New env vars:** `TRUSTED_PROXIES` (on Railway defaults to the private ranges; elsewhere trusts nothing), `ADMIN_INITIAL_PASSWORD`, `DB_MAX_OPEN_CONNS`, `DB_MAX_IDLE_CONNS`, `DB_CONN_MAX_LIFETIME`, `DB_CONN_MAX_IDLE_TIME`.

**Cleanup.**
- Calendar-day helpers live in a new leaf package `internal/calendar` (`Day`, `LocalDay`, `Today`, `DaysUntil`, `LocalDaysBetween`, `Parse`, `ParseLocalDay`, `ParseLocalMidnight`), so `models` uses them instead of its own copy. `utils` keeps `DateRange`/`ParseDateRange`, which now returns a `*utils.DateRangeError`. `reportError` is the only place that writes the date-range 422.
- `Quote.ExpiresWithin` is shared by the expiring-soon report and the quote rule. `models.ParseValidityDate` is removed.
- Deal status from stage is decided in one place: one `utils.LookupStageFlags` query (replacing `IsWonStage`/`IsLostStage`) and `resolveDealStatus`, used by Create, Update, the Kanban move and Lead Convert. Deal Create and Lead Convert share `validateNewDealForm`.
- Leads and Prospects share `applyLeadLikeSort`. One `bumpTokenVersion` (`UPDATE … RETURNING`) handles every session revocation.
- `models.SalesPipelineRoles`, `IsValidRole`, `IsValidLeadStatus` and `utils.MinPasswordLength` replace hand-copied lists and constants.
- Attachment access is table-driven, and a Quote's owner is resolved in one query.
- `TRUSTED_PROXIES` is parsed once in `main` and passed to `server.New`/`routes.Setup`. One `database.AdvisoryLock` serves both boot and the tests. Pool defaults are `config.Default*` constants.
- Tests pin `time.Local` once per package in `TestMain`, and share `listIDs`.

Regression-guarded: `tests/{session_invalidation,attachment_access,review_pass_deals,reports_date_range,quote_validity,dashboard_local_month,company_name_sort,reports_soft_delete,boot_backfill,server_config}_test.go`, `internal/notifier/hardening_test.go`, `internal/clientip`, `internal/calendar`, `internal/utils/date_range_test.go`, `internal/models/quote_expiry_test.go`, `internal/handlers/dashboard_trend_internal_test.go`. Swagger regenerated.

## 2026-09-27, Post-release fixes: receivables, installment alerts, dates, PDFs

Fixes found reviewing the release below, plus the cleanup around them.

**Fixed.**
- Outstanding balance: an Accepted quote with no priced items (an uploaded PDF whose extraction failed) made the receivable 0, so an unpaid Won Deal vanished from the report. Such a quote now falls back to the Deal value (`receivable_source: "deal_value"`).
- Installments: cash + WHT summing a hair under the amount left an installment partial/overdue (and fired a High "Overdue payment" Task). Paid now allows 0.005 baht (`utils.MoneyEpsilon`, also the report's threshold).
- Installments are overdue from the calendar day after `due_date`, not on the due date itself, matching `days_overdue`/`aging_bucket`.
- `payment_installment` rule: the due-soon firing used up the only dedupe key, so the overdue alert never came. It now fires once per state (`context` `due_soon`/`overdue`); a one-time migration (`BackfillInstallmentAlertContexts`) re-keys existing log rows so nothing re-alerts on deploy.
- Rule Tasks/emails went to deactivated owners. An inactive owner now counts as no owner (logged only if someone else, e.g. managers, was alerted).
- Notification-rule Create wrote explicit `false` flags in a second, untransacted statement, so a failure could leave the rule active after a 500. Now one transaction (`utils.CreateKeepingFalse`, also used for a quote's `vat_enabled`).
- Bare `YYYY-MM-DD` for `updated_since`/`due_from`/`due_before` was UTC midnight (07:00 Bangkok); now server-local midnight.
- Customer-product `end_date`: an unparseable value is a `422` (was silently dropped with a `200`), and Create applies it (was ignored). RFC 3339 is stored as sent; a bare date is local midnight.
- Quote/Contract PDFs wrap long party lines (e.g. a full Thai address) instead of clipping them.

**Behaviour changes.** Alert titles ("Deal idle N days") count local calendar days. Renewal/contract-expiry checkers filter their window in SQL. Every rule checker takes the tick's `now`.

**Cleanup.** One set of calendar-day helpers (`utils.DaysUntil`/`LocalDaysBetween`; `DaysOverdue` and `notifier.daysSince` removed), one body-key helper (`bodyKeys`/`bodyHas`), `parseOptionalCalendarDate`, pointer helpers in `utils/ptr.go`; removed `recordNotified`, `fireRule`'s unused result and `utils.ComputeInstallmentStatuses`. Swagger now documents `/admin/notification-rules`.

Regression-guarded: `internal/handlers/{receivables,filters}_internal_test.go`, `internal/utils/{payment_schedule,pdf}_test.go`, `internal/notifier/{payment_installment_rule,rule_tasks}_test.go`, `tests/{create_keeping_false,installment_alert_context_migration}_test.go`, `TestCustomerProduct_EndDate`.

## 2026-09-27: In-app alerts without SMTP, payment tax fields, receivables, renewals, Thai PDFs

The company runs without SMTP, so alerts now arrive in-app, and payments carry what Thai accounting needs.

**Email-free operation.** With `SMTP_HOST` unset the server logs "email is disabled" once at startup (`utils.LogMailStatus`) and `SendMail` no-ops silently: no per-recipient log line every 15 minutes, no errors. Tickers still do their in-app work. `POST /admin/weekly-digest/test` still `422`s without SMTP, on purpose.

**Rules create Tasks.** A `NotificationRule` firing also creates a Task for the owner (new `create_task`, default `true`, existing rules migrated to `true`): due today, `high` for an overdue installment else `medium`, related to the Deal (deal/quote/contract/installment/contract_expiry), Company (company, customer_product_renewal) or Prospect. Deduped by the `NotificationLog` insert (`ON CONFLICT DO NOTHING`, same transaction as the Task). Rule Tasks are pre-stamped `notified_at`. Rule Create now keeps an explicit `is_active`/`create_task` `false`.

**Renewals.** `CustomerProduct` gains `renewal_date` (date), `billing_cycle` (`monthly|yearly|one_time`), `price`; `Contract` gains `end_date` (date). New rule types `customer_product_renewal` and `contract_expiry` fire from `threshold_days` before the date to 30 days after, once per date value; one of each is seeded active (30 days) at boot if none of that type exists.

**Payments.** `wht_amount`, `wht_certificate_received` (50 ทวิ), `document_number` (FlowAccount receipt/tax invoice no.), `installment_id` (same Deal). New `PUT /payments/:id` (partial merge). List adds `total_wht`, `total_settled`. Installment status: linked payments settle their own installment first, the rest waterfalls as before; cash + WHT both count.

**Outstanding balance.** Receivable = latest Accepted Quote's taxable + VAT (before WHT), else `deals.value`; outstanding = receivable − (paid + WHT). New fields `receivable_amount`, `receivable_source`, `wht_amount`, `oldest_overdue_due_date`, `days_overdue`, `aging_bucket`; CSV appends matching columns.

**Source performance.** `GET /reports/source-performance` (+ `/export`): leads → qualified → Won Deals/value → `win_rate` per lead source, attributed through the Lead rather than `deals.channel`; lead-less Won Deals in `direct_*`.

**Duplicate quote.** `POST /quotes/:id/duplicate` → new Draft with a fresh number, `issue_date` today, validity recomputed from the original's term. Fixed: `vat_enabled: false` on quote create/upload was stored as `true`.

**Thai PDFs.** Quote/Contract PDFs embed Sarabun (SIL OFL, `internal/utils/fonts/`), so Thai renders; branch prints as สำนักงานใหญ่ / สาขาที่ 00001.

Regression-guarded: `tests/in_app_alerts_payment_tax_test.go`, `internal/notifier/rule_tasks_test.go`, `internal/handlers/receivables_internal_test.go`, `internal/utils/{mailer,payment_schedule,pdf}_test.go`. Swagger regenerated.

## 2026-09-27, Company tax ID matching: normalization, tax ID + branch dedupe, `updated_since`

Follow-ups so the accounting sync can match Companies reliably.

**Tax IDs are normalized.** Create/Update store `tax_id` with every space and dash removed (`utils.NormalizeTaxID`, Unicode-aware, so a pasted non-breaking space or en dash counts), and a value with nothing left becomes `null`. `?tax_id=` is normalized the same way, so `0-1055-55555-55-5` finds `0105555555555`; one that normalizes to nothing (`-`, a space) matches no Company rather than silently dropping the filter and returning them all. Existing rows are rewritten on boot by `database.NormalizeCompanyTaxIDs`. It includes soft-deleted rows, uses `UpdateColumn` so `updated_at` doesn't move, and only loads rows that aren't plain digits already, so re-running it is cheap.

**Tax ID + branch dedupe.** Create/Update return `409 CONFLICT` when another Company has the same `tax_id` + `branch_code`. A `null` branch only matches another `null`, and a Company without a `tax_id` is never checked. On Update it runs only when the pair changes, so rows that already shared a pair can still be edited. It's an app-level check with no unique index, because existing data may hold duplicates the index couldn't be built over; integrations still look up before creating.

**Validation writes last.** `validateCompanyForm` now runs every check, the two duplicate checks included, before `industry` auto-registration. Before this, a request rejected with `409` for a duplicate website had already added its new industry option. It also takes the current Company, so the Update-only rule "omitted `branch_code`/`postal_code` keep their value" lives next to the other checks instead of in the handler.

**Incremental sync.** `GET /companies` (so also `/open/companies` and `/companies/export`) gains `updated_since` (inclusive; RFC 3339 or `YYYY-MM-DD`; `422` if unparseable), and `sort` accepts `updated_at`.

**Search covers tax IDs.** `?search=` also matches `tax_id`, with the term's spaces/dashes dropped. A term with nothing left after that ("-") skips the tax ID column rather than matching every row.

**PDFs.** Quote and Contract PDFs append `postal_code` to the address line and print the branch with the tax ID ("Tax ID: 0105555555555 (สำนักงานใหญ่)", "(สาขาที่ 00001)", the wording on Thai tax documents). Both now share `utils.CompanyPartyLines` instead of duplicating the block, and `handlers.derefStr` is replaced by the shared `utils.DerefString`.

**Swagger.** `docs/swagger.json`/`.yaml` are regenerated, which also picks up earlier annotation changes never regenerated. Company Create/Update now document their `409`/`422` responses (the old `400` note wrongly listed a missing name, which is a `422`). `cmd/api/main.go` now defines the `ApiKeyAuth` (`X-API-Key`) scheme the Open API routes were already tagged with. `docs/embed.go`'s regen steps note to delete the `docs/docs.go` swag also writes.

Regression-guarded: `tests/company_tax_id_test.go`, `TestNormalizeTaxID` and `TestCompanyPartyLines` (`internal/utils`). Spec: `api-system-spec.md` §4, §7.4, §8.1. Guide: `docs/OPEN_API_GUIDE.md` intro, §6, §12b, §13.

## 2026-09-27: Company `branch_code`/`postal_code`, exact `tax_id` filter

Requested by the IGG Finance accounting integration, which identifies a customer by its 13-digit tax ID plus branch number, and needs the buyer's branch on full tax invoices.

**New Company fields** `branch_code` and `postal_code` (string | null, both returned on List/Get and accepted on Create/Update, staff and Open API). Each must be exactly 5 digits when set (`422` otherwise). Values are trimmed, and blank is stored as `null`.

**Update keeps them when omitted.** `PUT /companies/:id` is otherwise a full replace, but the staff Company form and earlier integrations don't send these fields yet, so a body without the key leaves the saved value alone. Explicit `null` or `""` clears it. This is the same rule `stale_days` uses on the stage config resources.

**New list filters** `tax_id` and `branch_code` on `GET /companies` (and so `/open/companies` and `/companies/export`): exact match, surrounding spaces ignored. `companies.tax_id` is now indexed. There is still no dedupe on `tax_id`, since one tax ID can have several branches. Integrations look up before creating.

The Companies CSV export gains `Branch Code` and `Postal Code` columns after `Tax ID`.

The 5-digit checks run before `industry` auto-registration, so a request rejected for a bad code doesn't leave a new industry option behind.

Regression-guarded: `TestOpenAPI_CompanyTaxIDBranchCodeFilter`, `TestOpenAPI_CompanyBranchPostalCodes` (`tests/open_api_test.go`), `TestExport_CompaniesIncludesBranchAndPostalCode` (`tests/export_test.go`). Spec: `api-system-spec.md` §4. Guide: `docs/OPEN_API_GUIDE.md` §6, §12b, §13.

## 2026-09-25: Server-side paging filters for Tasks/Activities; audit-log `action` filter

The frontend's Tasks and Activities list pages used to load one capped page (`per_page=1000`, which `utils.Pagination` silently reset to 20, and `per_page=200`) and filter/page it client-side. They now page server-side, so the list endpoints gained the filters those pages need. Existing callers are unaffected: every addition is opt-in.

**`GET /tasks`** (`applyTaskFilters`): `related_type` alone, `assigned_to=unassigned`, `search` (title/description or the linked record's display name), `business_unit` (via the linked Deal/Prospect/Lead), and `due_from` (inclusive) / `due_before` (exclusive), each RFC 3339 or `YYYY-MM-DD` (422 if unparseable). `sort` also allows `title`.

**`GET /activities`**: `related_type` alone (a lone `related_id` is still a 400), `search` (subject/notes or the linked record's name), and `include_stage_changes=true`, which `UNION ALL`s Deal stage-change audit rows into the same filtered, counted, sorted and paged list (`internal/handlers/activity_feed.go`). Stage rows carry `kind`/`type` `stage_change`, `related_type` `deal`, `from_stage`/`to_stage`. The flag is ignored for roles outside the `/audit-log` gate.

**Search is literal everywhere.** `%`, `_` and `\` in any list endpoint's `search` (these new ones and the pre-existing Companies/Contacts/Deals/Products/Leads/Prospects/Tags/Users/Trash/Overview Pipeline searches) are escaped (`utils.LikePattern`, `ILIKE ? ESCAPE '\'`) instead of acting as LIKE wildcards.

**`GET /audit-log`** now honors `action` for every role (narrowing only). It was ignored, so `action=stage_changed` also returned other Deal audit rows, which the frontend rendered as an empty "Stage set:" row.

Regression-guarded: `tests/task_activity_paging_test.go`. Spec: `api-system-spec.md` §7.2, §7.6, and the audit-log row.

## 2026-09-25: Weekly Overview Pipeline email, safe stage renames

**Weekly digest (FR-CRM-124).** Every Monday from 08:00 server-local time, active Admins and Sales Managers get last week's Overview Pipeline by email: the summary with cohort conversion, stale Deals (longest-waiting first), Deals that slipped back, Deals lost with their reason, and a link to the board. It's built by `internal/overview`, the same code as `GET /pipeline/overview`, so the email and the page agree. The hourly check claims the week with one conditional update before sending, so two API instances can't both send it, and releases the claim only when every send failed. An Admin can turn it off (`weekly_digest_enabled` on `PATCH /admin/settings`, optional; a settings save never touches `last_weekly_digest_at`), preview it (`GET /admin/weekly-digest/preview`) and send themselves a test (`POST /admin/weekly-digest/test`). Needs SMTP; the link needs `APP_URL`.

**Time zone.** The Docker image sets `TZ=Asia/Bangkok` and the binary embeds the tz database. The alpine image ships no zoneinfo, so `time.Local` was UTC: the digest would have gone out at 15:00 Bangkok time, and the Overview Pipeline's "today" started at 07:00.

**Stage renames carry records along.** Renaming a pipeline or Prospect stage repoints every Deal/Prospect storing it by name (`stage`/`status` and `previous_stage`, soft-deleted rows included) in the same transaction. New Deals and Prospects start in the first open stage rather than the literal `Lead`/`New`, Lead→Deal conversion falls back to it when `Qualified` is gone and takes that stage's configured probability, and the Marketing dashboard finds the Disqualified stage by its flag. Stage names are trimmed and limited to the column they're stored in (64 characters for pipeline stages, 16 for Prospect stages); a too-long or already-used name is a `422`, not a `500`. Known limitation: the time-in-stage report groups audit history by the name at the time of each move, so a renamed stage's history shows under its old name.

Regression-guarded: `tests/weekly_digest_test.go`, `tests/stage_rules_test.go`, `internal/digest/weekly_internal_test.go`. Spec: `api-system-spec.md` (settings, weekly digest, pipeline/Prospect stages, `/prospects`, `/pipeline/overview`).

## 2026-09-25, Open API: read a Deal's payment schedule

New read-only `GET /open/deals/:dealId/payment-installments` (`X-API-Key`). It returns the Deal's planned installments with their derived `covered`/`status`, the same response as the staff route (§7.5a). An integration can now get a customer's payment milestones by listing their Projects and following each `deal_id`.

It reuses `PaymentInstallmentHandler.List`, so the staff route's rules carry over: Production-owned keys get `403`, and a key owned by a Sales Rep or Marketing user only reads schedules on that user's own or unassigned Deals. Admin/Sales Manager keys read every Deal. That is stricter than Open API Prospect/Lead reads, which aren't scoped by owner. No other Deal route is exposed, and there are no installment writes.

Regression-guarded: `TestOpenAPI_DealPaymentInstallmentsList` in `tests/open_api_test.go`. Spec: `api-system-spec.md` §7.5a, §8.9. Guide: `docs/OPEN_API_GUIDE.md` §11a.

## 2026-09-24, Kanban card position: fill the gaps left by the first version

Follow-ups to 2026-09-22's persisted card positioning (`Deal`/`Lead`/`Prospect.position`):

**Every lane change now sets a position.** Lead→Deal conversion (the new Deal, and the Lead moving to `Qualified`), Prospect→Lead conversion (the new Lead, and the Prospect moving to `Converted`), and a stage/status change through the full `PUT` edit forms used to keep the old value, or 0 for new rows. That put converted cards at the top of their lane, and they jumped to the bottom on the next boot's backfill. They now append to the end of the destination lane, the same as a dropdown-move.

**Backfill runs once.** `database.BackfillCardPositions` used to re-run on every boot against every row at `position = 0`. But 0 is also a valid drag result, so a card dropped there moved on every deploy. It now runs a single time, recorded in a new `data_migrations` table (`database.runOnce`). That run appends zero-position rows after each lane's existing cards instead of numbering from 1, so it repairs rows the conversion bug left at 0 without colliding with real positions.

**Lanes rebalance before float precision runs out.** Each drop halves the gap it lands in, so after about 50 drops into the same spot two neighbors would become equal. When a drop lands within 1e-6 of another card, the lane is renumbered to 1..n in the same order, and the response carries `X-Lane-Rebalanced: true` so the client refetches the lane. The header is listed in the CORS `ExposeHeaders` (`cmd/api/main.go`), because otherwise a frontend on another origin can't read it.

**One shared helper.** The three per-type `next*Position` functions and the move logic repeated in each `PATCH` handler are now methods on one per-type lane descriptor (`dealLanes`/`leadLanes`/`prospectLanes` in `internal/handlers/card_position.go`). Its queries include soft-deleted rows, so a card restored from Trash can't land on a position that's already taken.

**Position is validated and sorting is stable.** The `PATCH` move endpoints now reject a `position` outside ±1e9 (422). `utils.ApplySort` adds `id` as a tie-breaker in the same direction, so cards sharing a position, or rows sharing any sort value, come back in a stable order across pages.

Frontend: after a move whose response has `X-Lane-Rebalanced: true`, refetch that lane before computing the next midpoint.

Regression-guarded: `tests/card_position_test.go`. Spec: `api-system-spec.md` §3 (new `PATCH /leads/:id/status` row), §4 (new `PATCH /prospects/:id/status` row), §7.1.

## 2026-09-22, Company Size default seed: added "คน" unit, new "> 100 คน" bucket

`DefaultCompanySizeOptions` (`internal/models/company_config.go`) now carries a "คน" (people) unit suffix on every bucket (`1-10` → `1-10 คน`, etc.) and gained a new `> 100 คน` bucket. `cmd/api/main.go`'s demo Company seed rows were updated to reference the renamed buckets so a fresh dev DB stays internally consistent.

This only changes what a **fresh** database seeds on first run: `CompanySizeOption` is Admin-owned, live-edited data (`/admin/company-sizes`), so an already-seeded environment's rows aren't renamed or backfilled by this change; an Admin edits them the same way as any other option list, from `pages/admin/pipeline-config.vue`'s Company tab.

## 2026-09-16: Top Referrers report, Contract status validation, bulk payment schedule, FK existence checks

Four follow-ups from the last two features:

**Top Referrers report**: `GET`/`GET .../export /reports/top-referrers` (Admin/Sales Manager, same group as `lead-source-conversion`). Per referring Company/Contact (`Lead.referred_by_type`/`referred_by_id`), counts Leads referred, Deals created (`deals.lead_id`), Deals Won, and total Won revenue. Resolves the polymorphic referrer's name via a double-`LEFT JOIN` against `companies`/`contacts` keyed by `referred_by_type`: no existing pattern in this codebase resolves a polymorphic type+id pair to a name in SQL, so this is a new (standard) shape. Closes the "capture only" fast-follow left open when `referred_by_type`/`referred_by_id` shipped.

**Contract status validation**: `models.IsValidContractStatus` (mirroring `Payment`'s own `IsValidPaymentMethod`) now validates `status` on both `Create` and `Update`; previously any string was accepted with no check at all, not even enum membership. `quote_id`, if set, is now also checked to exist and to belong to the same Deal as the Contract (`404`/`422` respectively) via a new shared `validateContractForm`.

**Bulk payment schedule generation**: `POST /deals/:dealId/payment-installments/bulk`, mirroring `CampaignHandler.BulkCreateTasks`'s batch-insert-plus-one-audit-log-entry shape, so a rep generating an N-installment schedule doesn't produce N separate audit-log rows the way N calls to the single-row `POST` would.

**FK existence checks**: `Lead.company_id` (optional) and `Lead.referred_by_id` are now existence-checked against their target tables (previously accepted any id unchecked, including ones that don't exist at all); `validateLeadCompanyID`/extended `validateReferredBy` in `internal/handlers/leads.go`. Deal/Contact's own required `company_id`/`contact_id` remain presence-checked only (a separate, wider, deliberately out-of-scope inconsistency, left alone here).

Regression-guarded: `tests/top_referrers_test.go`, `tests/contract_validation_test.go`, new cases in `tests/payment_installment_test.go`/`tests/lead_company_test.go`/`tests/lead_referred_by_test.go`. Spec: `api-system-spec.md` §3, §7.5a, §8.1, §8.4.

## 2026-09-15: Payment Installment schedule, Outstanding Balance aging, and a new reminder rule

Added `PaymentInstallment` (`internal/models/payment_installment.go`): a planned installment (amount + due date) a rep defines on a Won Deal before money actually arrives, distinct from `Payment` (which only records money already received). No stored status: every read derives paid/partial/overdue/upcoming via a new shared helper, `utils.ComputeInstallmentStatuses` (`internal/utils/payment_schedule.go`); a cumulative **waterfall** allocation against the Deal's actual Payment total (sorted by due date, earliest first), not an explicit link between one Payment and one installment (that reconciliation model was confirmed with the business owner over the more precise but more invasive alternative).

New CRUD: `GET`/`POST /deals/:dealId/payment-installments`, `PUT`/`DELETE /payment-installments/:id` (`internal/handlers/payment_installments.go`), same `dealForSubResource`/`CanWrite` RBAC as Payments/Quotes/Contracts.

`GET /reports/outstanding-balance` (and its CSV export) now returns an `aging` field per row (`overdue`/`upcoming`/`none`): `applyOutstandingBalanceAging` batches every relevant Deal's installments in one query and runs the waterfall helper in Go, not N+1 per-row lookups. A Deal with no schedule keeps this report's original flat behavior (`aging: "none"`).

New `NotificationRule` entity type `payment_installment` (`checkPaymentInstallmentDueRule`, `internal/notifier/workflow_rules.go`) fires once per non-fully-paid installment due within `ThresholdDays`: covers both "coming due" and "overdue" in one condition, same shape every other rule already uses. `NotificationRule.entity_type`'s column was widened `varchar(16)` → `varchar(32)` since `"payment_installment"` (20 chars) didn't fit. Batches every matching Deal's total-paid in one grouped query rather than one `SUM` per Deal inside the loop, same batching reasoning as `applyOutstandingBalanceAging` above, just for the reminder checker's own 15-minute ticker instead of a live request.

Regression-guarded: `internal/utils/payment_schedule_test.go` (waterfall allocation), `tests/payment_installment_test.go` (CRUD/RBAC/validation), `internal/notifier/payment_installment_rule_test.go` (reminder firing/dedup). Spec: `api-system-spec.md` §7.5a (schedule CRUD), §8.4 (Outstanding Balance `aging`), §8.8 (`payment_installment` notification rule).

While updating the spec doc above, also corrected an unrelated stale entry found alongside it: §7.7 Campaigns' `POST /campaigns/:id/tasks` row still documented the retired `company_ids`-only request body; `CampaignHandler.BulkCreateTasks` has taken a `targets: {related_type, related_id}[]` shape (Company/Lead/Contact, not just Company) since an earlier, undocumented change. No code changed here, doc only.

## 2026-09-15: Lead gains `referred_by_type`/`referred_by_id`

Added two optional, both-or-neither fields to `Lead` (`internal/models/lead.go`): `ReferredByType` and `ReferredByID`, capturing which existing Company or Contact referred a Lead in; previously the only place to note that was the free-text `Notes` field. `ReferredByType` is typed as `models.ActivityRelatedType` itself (not a bare string), matching every other enum field on this struct (`Source`, `Status`, `BusinessUnit`), restricted to `RelatedTypeCompany`/`RelatedTypeContact` via a new `models.IsValidReferrerType` (`activity.go`, alongside `ActivityRelatedType`'s own definition: the same restrict-the-enum-to-a-subset pattern `IsValidCampaignTargetType` already established for Campaign targets). Validated in both `Create` and `Update` (`internal/handlers/leads.go`'s new `validateReferredBy`): setting one without the other is `422`. Neither field is checked for existence against its referenced table, matching `company_id`'s own unchecked convention on this same model. No reporting yet: the existing Lead Source Conversion report groups by `source` string only; drilling into a specific referrer needs a new endpoint, deliberately out of scope here. Regression-guarded: `tests/lead_referred_by_test.go`. Spec: `api-system-spec.md` §3.

## 2026-09-15: `GET /leads` gains `only_converted`

Added `only_converted=true` to `applyLeadLikeFilters` (`internal/handlers/filters.go`), the mirror image of the existing `exclude_converted=true`: returns only Leads with `converted_deal_id IS NOT NULL`. Backs the frontend's new "Converted" scope tab on the Leads list (`pages/crm/leads/index.vue`), so reps can see already-converted Leads and the live stage of the Deal each one became, instead of only ever filtering them out. Shared with `GET /prospects` via the same helper, though no caller passes it there yet. Spec: `api-system-spec.md` §3.

## 2026-09-11: Open API user manual

Added `docs/OPEN_API_GUIDE.md`: an integrator-facing walkthrough of the Open API below (getting a key as an Admin, authenticating, per-endpoint request/response examples, the full error-code table, a curl quick start, and an FAQ), linked from `README.md`'s API overview and `biz_spec/api-system-spec.md` §8.9. Written up front the precise Update semantics an integrator would otherwise have to read the handler code to discover: `PUT` is a full replace field-by-field (an omitted field is cleared, not preserved) except `status` on both resources and `company_id` on Contact (kept if omitted), and specifically flags `Contact.is_primary` as the sharpest edge, since omitting it on an update un-sets it with no "leave unchanged" default.

## 2026-09-11: Open API for external Company/Contact create/update/read

Added a machine-to-machine credential, separate from the staff Bearer-JWT login flow, so an external integration (marketing tool, another CRM, a sync job) can create/read/update `Company`/`Contact` without a staff login: `X-API-Key` header, checked by new `middleware.RequireAPIKey` against a new `api_keys` table (`models.APIKey`, sha256-hashed key, never stored/logged in recoverable form). Admin-only management under `/admin/api-keys` (`GET`/`POST` to list/create, `POST /:id/revoke` to deactivate without losing the row's audit trail); `POST`'s response returns the raw key exactly once.

Every key **acts as** an existing, active `owner_user_id`: `RequireAPIKey` populates the same request-scoped `user_id`/`role` a normal request from that staff member would carry, so the new `/open/companies`/`/open/contacts` routes reuse the exact same `CompanyHandler`/`ContactHandler` methods the staff-facing `/companies`/`/contacts` routes use (`List`/`Create`/`Get`/`Update` only, no Delete/Trash/Restore/bulk, and no other resource), with identical validation and real `created_by`/`updated_by` attribution rather than a separate code path. Rate-limited per key (not per source IP) at 300 req/min.

One routing gotcha worth flagging for future route additions: the new `/open` group has to be registered **before** `authed := api.Group("", middleware.RequireAuth(...), ...)` in `internal/routes/routes.go`. Fiber's `Group(prefix, middlewares...)` registers those middlewares as a `Use(prefix, ...)` matched against every request path with that prefix in registration order, since `authed`'s prefix is `""`, it would otherwise catch every route added after it under `/api/v1`, `/open/*` included, and 401 on the missing Bearer token before `RequireAPIKey`/the API-key check ever ran.

New `internal/models/api_key.go`, `internal/utils/apikey.go`, `internal/middleware/apikey.go` (plus a `apiKeyCache`/`ResetForTests` entry mirroring `authcache.go`'s pattern), `internal/handlers/api_keys.go`. `api_keys` added to `database.AutoMigrate` and `testutil`'s truncate list. Regression-guarded: `tests/open_api_test.go`. Spec: §8.9.

## 2026-09-10: Company-scoped Activity on Deal/Lead/Prospect status change, Activity backdating, test-DB hardening

**`Company.last_activity_at` now reflects a Deal/Lead/Prospect status change, not just a manually-logged Activity.** `DealHandler.Update`/`UpdateStage`, `LeadHandler.Update`/`Convert`, and `ProspectHandler.Update`/`Convert` each now write a `type: "note"` company-scoped Activity (`utils.LogCompanyActivity`, `internal/utils/activity_log.go`) inside the same transaction as the save, gated on `stage`/`status` actually changing (a no-op "edit this record" resubmit of the same value logs nothing); this is the first thing that made the dormant-customer/upsell-targeting feature's `last_activity_at` actually reflect a rep's Kanban/status-change work, not only its own manual entry form. `Deal.Update`/`UpdateStage` piggyback on the existing `oldStage != deal.Stage` gate already used for the `stage_changed` audit entry; Lead/Prospect `Update` capture `oldStatus` up front the same way. New `ActivityType` value `"note"`. Regression-guarded: `tests/company_activity_on_stage_change_test.go`. Spec: §4, §7.2.

**`POST /activities` accepts an optional `created_at`** to backdate a manually-logged Activity (e.g. "mark as contacted on `<past date>`" from the Company page): future dates rejected with `422`; omitted, the usual GORM current-time stamp applies unchanged. Regression-guarded: `tests/activity_backdate_test.go`. Spec: §7.2.

**Hardened `utils.EnsureActiveIndustry` against a concurrent-create race:** `IndustryOption.name` is `uniqueIndex`'d, so two requests racing to auto-register the exact same brand-new industry could have the loser's `Create` fail on the unique constraint and surface as a `500` instead of the no-op it should be. `EnsureActiveIndustry` now re-resolves by name after a failed `Create` and treats a since-appeared row as success. New `internal/utils/pipeline_config_test.go` (external `utils_test` package, needed to avoid a `testutil`→`utils` import cycle) covers create/reactivate/idempotent-recall directly.

**Fixed a real test-DB leakage bug the industry-free-text work surfaced:** `industry_options`/`company_size_options`/`revenue_size_options`/`job_title_options`/`product_category_options` all have a `uniqueIndex`'d `name` but (unlike `PipelineStage`/`LeadSourceOption`/`ProspectSourceOption`/`ProspectStage`, which are deliberately seeded once and excluded from `TruncateAll`) nothing seeds a default set for these and they were simply left out of `internal/testutil`'s truncate list entirely. Any test creating one of these rows (this PR's own new industry tests included) leaked it across every later test run against the same `sales_system_test` database, so a second run could 500 on the same unique-constraint violation `EnsureActiveIndustry`'s hardening above was meant to make survivable: the same class of bug the `notification_rules`/`notification_logs` comment in that file already describes for its own uniqueIndex'd `name`. All five now truncated between tests.

## 2026-09-10: Company `industry` is free text again, not an `IndustryOption` whitelist

Bug: the frontend Company form's Industry field was changed to a free-typed combobox (any value, not a fixed dropdown), but `CompanyHandler.Create`/`Update` still rejected any value that wasn't already an active `IndustryOption` row (`422 industry is not a valid active industry`); every custom industry typed by a user failed to save.

Replaced that reject-if-unknown check with `utils.EnsureActiveIndustry` (`internal/utils/pipeline_config.go`): on Create/Update, a non-empty `industry` value is now looked up and, if it doesn't already exist, inserted as a new active `IndustryOption` row (or reactivated, if an Admin had previously deactivated a row with that exact name) rather than rejected. `size`/`revenue_size` keep their existing strict validation against `CompanySizeOption`/`RevenueSizeOption`; this change is industry-only. `/admin/industries` remains for an Admin to curate the resulting list (rename/deactivate), it's just no longer the gate on what a Company can be saved with. Regenerated Swagger (`swag@v1.16.6`) for the updated Create/Update descriptions. New `tests/company_industry_freetext_test.go`. Spec: §4, §8.8.

## 2026-09-10: Trash `search` filter for Company/Contact/Deal/Lead

`utils.GenericTrash` (the shared handler behind `GET /companies/trash`, `/contacts/trash`, `/deals/trash`, `/leads/trash`, `/prospects/trash`, `/users/trash`) now takes an optional variadic `searchColumns ...string`. When the caller supplies at least one and the request carries `?search=`, it matches (`ILIKE`, OR'd across columns): Company/Contact/Lead search `name`, Deal searches `title`. Callers that pass none (Prospect, User) leave `?search=` a no-op, same as before this param existed: no behavior change for them. New `tests/trash_search_test.go`. Spec: §2, §7.


## 2026-09-10: Deal/Lead/Product RBAC gaps, dashboard ambiguous-column fix, notifier/middleware unit tests, Swagger expansion

Follow-up audit on the same day's terminal-stage-exclusivity/dashboard-date-validation/Swagger-scaffold work below.

**Fixed the ambiguous-column bug flagged (not fixed) in that same entry:** `industryBreakdown` (and, it turned out, every other `Summary` aggregate query built off `DashboardHandler.baseFilter`) threw `column reference "created_at" is ambiguous` (and, once traced further, the same for `"status"`) whenever a `date_from`/`date_to` filter was combined with `?company_tag=`. `baseFilter` joins `companies` only when `company_tag` is supplied, and `Company`/`Deal` both embed `AuditedModel`, so `created_at` (and `Company.status`/`Deal.status`, same name, different meaning) became ambiguous to Postgres the moment that join was present. Every affected query previously discarded `Scan`'s error return, so the symptom was silent: a filtered dashboard quietly zeroing out instead of erroring. All `created_at`/`status`/`value`/`assigned_to`/`stage`/`probability` references inside `baseFilter` and the goroutines it feeds (`stageBreakdown`, `industryBreakdown`, `teamPerformance`, Summary's own inline aggregates) are now qualified `deals.`/`companies.` explicitly. New `TestDashboardSummary_DateRangeWithCompanyTagFilter` (`tests/dashboard_date_validation_test.go`) asserts the real `open_pipeline_value` figure, not just a `200`, since the prior failure mode was a silently-zeroed response rather than an error. Spec: §9.

**Fixed real RBAC gaps found via a systematic route-by-route pass** (the pattern of finding these reactively, one PR at a time, made a full pass worth doing): (1) `/deals` (list/create/get/update/delete/stage-move, plus the nested `/deals/:dealId/{quotes,payments,contracts}` sub-resources) had no role check at all, open to every authenticated role including Marketing/Production, despite §1.7 stating those two roles have "no access to Leads/Deals/any other resource." Now gated `salesPipelineRoles` (Admin/Sales Rep/Sales Manager), same set already used for `PATCH /deals/:id/reassign`'s stricter Admin/Sales-Manager-only subset. (2) `GET/POST /leads` and `DELETE /leads/:id` had the same missing-guard bug the 2026-09-09 entry below fixed for `PUT`/`convert` only: now also `salesPipelineRoles`; `GET /leads/:id` stays open (Marketing's "View Lead" read access, unchanged). (3) `POST/PATCH /products` and `PATCH /products/:id/deactivate` were open to any authenticated role despite §8.2 stating "Product Catalog CRUD (Admin only)": now `adminOnly`; `GET /products` stays open (dropdown/line-item use, same list-open/write-admin split as the §8.8 option-list resources). Regression-guarded: `TestRBAC_DealsSalesPipelineOnly`, `TestRBAC_LeadListCreateDeleteSalesPipelineOnly`, `TestRBAC_ProductCatalogWritesAdminOnly` (`tests/rbac_test.go`). Spec: §1.7, §3, §7, §8.2.

**Added unit tests for two previously-untested packages:** `internal/notifier` and `internal/middleware` had zero package-local tests; coverage only came indirectly through `tests/`' full HTTP round trips, a slow feedback loop for bugs local to either package (both had real, subtle bugs fixed recently: the terminal-stage-exclusivity and Disqualified-rename bugs referenced below). New `internal/notifier/workflow_rules_test.go` reproduces both bug scenarios directly against `checkProspectStaleRule`, plus covers `alreadyNotified`/`recordNotified` dedup and `recipientEmails` resolution. New `internal/middleware/auth_unit_test.go` (no DB) covers `RequireRoles`/`IsManager`/`CurrentUserID`/`CurrentRole` and the auth/must-change-password caches' TTL and invalidation; `internal/middleware/auth_db_test.go` (external `middleware_test` package, needed to avoid a `testutil`→`middleware` import cycle) covers `RequireAuth`/`RequirePasswordChanged` against a real DB: a deactivated account's token, and a stale-`TokenVersion` token, are still rejected.

**Fixed a latent cross-package test race this surfaced:** `internal/testutil.App` was previously safe only because a single package (`tests`) ever called it; adding DB-backed tests to `internal/middleware` and `internal/notifier` meant `go test ./...`'s default per-package parallelism could run two of those packages' test binaries at once against the same shared `sales_system_test` database, racing one test's `TruncateAll` (`RESTART IDENTITY`) against another's in-flight insert; surfaced as a sporadic `duplicate key value violates unique constraint` on a serial primary key, which would have been flaky in CI (`go test ./... -v -race`, no `-p 1`). `testutil.App` now holds a Postgres session-level advisory lock (`pg_advisory_lock`) for the duration of each test via `t.Cleanup`, serializing every caller across processes rather than just within one. Verified stable across repeated `go test ./...` and `go test ./... -race` runs.

**Expanded the Swagger scaffold** from 5 documented paths (`/admin/pipeline-stages`, `/admin/prospect-stages`, `/dashboard/summary`) to 105 paths / 151 operations, covering Leads, Prospects, Deals (+ Quotes/Payments/Contracts), Companies/Contacts (+ CSV import), Users, Tags, Products/Projects, Reports (+ exports), Audit log, Settings, Sales Targets, and the remaining §8.8 admin config-list resources. Not yet covered: Activities, Attachments, Tasks, Campaigns, Notification rules/log, Lead-scoring criteria, Auth, `/team-members`, `/uploads/:key`, and Prospect sources (structurally identical to Lead sources, same pattern applies whenever it's done); left for a follow-up pass, same incremental approach the scaffold's original entry below described. `biz_spec/api-system-spec.md` remains the authoritative, hand-curated reference; the generated `docs/swagger.json`/`swagger.yaml` regenerated via the same pinned `swag@v1.16.6` command. Spec: §1.1.

## 2026-09-10: Terminal-stage exclusivity, dashboard date validation, Swagger scaffold

Code-review follow-up on the 2026-09-09 `PipelineStage`/`ProspectStage` and dashboard-staleness-filter changes.

**Fixed a real bug:** `PipelineStageHandler`/`ProspectStageHandler` `Create`/`Update` let an Admin flag more than one row `is_won_stage`/`is_lost_stage`/`is_disqualified_stage` at once; `DealHandler.UpdateStage`, `checkDealIdleRule`, and `checkProspectStaleRule` all resolve "the" won/lost/disqualified stage with a single `.First()` lookup, so two flagged rows left that pick undefined (whichever Postgres returned first), silently misrouting stage-transition behavior and stale-entity notifications. Both handlers now clear the flag from every other row in the same transaction as the save. New `TestPipelineStages_OnlyOneWonAndOneLostStageAtATime` (`tests/pipeline_stage_test.go`) and `TestProspectStages_OnlyOneDisqualifiedStageAtATime` (`tests/prospect_stage_test.go`). Refactored the shared "required name" validation in both handlers into a `form.validate()` method (was duplicated verbatim between Create/Update). Spec: §8.8.

`GET /dashboard/summary`'s `date_from`/`date_to` now `422` on a malformed value instead of reaching Postgres as a raw query bound: previously an invalid string failed each of Summary's ~12 concurrent aggregate queries at the driver level (their `Scan` calls discard the error), silently degrading the whole dashboard to zeroed-out figures instead of surfacing the bad input. New `TestDashboardSummary_RejectsMalformedDateParams` (`tests/dashboard_date_validation_test.go`), which also surfaced a **pre-existing, unrelated bug**: `industryBreakdown` throws `column reference "created_at" is ambiguous` when a date filter is combined with `?company_tag=`, not fixed here, flagged for follow-up. Spec: §9.

Added a dev-only (`APP_ENV=development`) Swagger UI at `GET /swagger/index.html`, generated from `@`-annotated handler doc comments (`swag init -g cmd/api/main.go -o docs --parseDependency --parseInternal`) and served from an embedded static spec rather than `swaggo/swag`'s runtime package; that package's root import pulls in the full `go/ast`-based codegen toolchain as a production dependency just to serve a JSON blob, so `docs/embed.go` embeds the generated `swagger.json` directly and `internal/routes/routes.go` serves it alongside a CDN-loaded Swagger UI page. Zero new entries in `go.mod`/`go.sum`. Currently a scaffold covering `/admin/pipeline-stages`, `/admin/prospect-stages`, and `/dashboard/summary`: the pattern extends to the rest of `internal/routes/routes.go` incrementally. `biz_spec/api-system-spec.md` remains the authoritative, hand-curated reference. Spec: §1.1.

## 2026-09-09: Admin-configurable Prospect stages

Added `ProspectStage` (`internal/models/pipeline_config.go`), a Marketing-funnel mirror of the existing `PipelineStage` (Deal stage) pattern (`GET/POST /admin/prospect-stages`, `PATCH/DELETE /admin/prospect-stages/:id`) so Marketing's working stages (`New/Engaging/Nurturing/Disqualified`) can be renamed, reordered, added to, or deactivated from the admin panel instead of a hardcoded `ProspectStatus` enum. `"Converted"` stays outside the table (a system-set terminal status only `POST /prospects/:id/convert` sets) and Create/Update reject a client-supplied stage named `"Converted"` (`422`). `ProspectHandler.Create`/`Update` now validate `status` against active `ProspectStage` rows via a new `utils.IsActiveProspectStage` helper. Spec: §3a, §8.8.

**Follow-up same day, from code review:** added `is_disqualified_stage` (mirrors `PipelineStage.is_won_stage`/`is_lost_stage`), seeded on the default "Disqualified" row; frontend code (the "Convert to Lead" action's visibility, status badge color) resolves the actual configured stage through this flag instead of hardcoding the literal name, since it's now Admin-renamable. Also fixed a real bug this surfaced: `checkProspectStaleRule` (`internal/notifier/workflow_rules.go`, `FR-CRM-107`) excluded stale-Prospect notifications for `status = "Disqualified"` via a hardcoded string match; renaming that stage would have made genuinely-disqualified Prospects start receiving stale-Prospect notifications again. Now resolves the flagged row's actual name, falling back to the literal if none is flagged yet.

## 2026-09-09: Open admin config-list reads, restrict Lead mutations, add SMTP status

Two RBAC fixes found while building a Production dashboard widget and fixing the Prospect Kanban board's deep-link handling. (1) `GET /admin/pipeline-stages`, `/lead-sources`, `/product-categories`, `/prospect-sources`, `/industries`, `/company-sizes`, `/revenue-sizes`, and `/job-titles` were each bundled into the same Admin-only route group as their own Create/Update/Delete, even though every one backs a plain dropdown/filter on pages with no role restriction: Marketing's own `/prospects*` pages were the worst-hit instance, since Marketing has no other resource to fall back to and got a silent 403 → hard redirect off its own primary page. `GET` is now registered directly on `authed` (open to every authenticated role) for all eight; writes stay Admin-only. (2) `PUT /leads/:id` and `POST /leads/:id/convert` had no role check at all: any authenticated role, including Marketing/Production, could mutate or convert a Lead. Now Admin/Sales Rep/Sales Manager only, matching the frontend's Mark SQL/Convert to Deal buttons' actual intent; `GET` stays open (Marketing's read-only "View Lead" access from a converted Prospect). Also added a read-only `smtp_configured` field to `GET`/`PATCH /admin/settings` (derived from `config.Config.SMTPHost` at request time), so an Admin can see from the app itself whether Task due-date email reminders can actually send. Regression-guarded: `TestRBAC_PipelineStagesLeadSourcesListOpenWritesAdminOnly`, `TestProspectSources_ListOpenWritesAdminOnly`, `TestRBAC_LeadUpdateConvertSalesPipelineOnly`, `TestSettingsGet_SMTPConfiguredReflectsConfig`. Spec: §1.7, §3, §8.6, §8.8.

## 2026-09-09: Widen Deal reassignment history to Sales Manager

`/audit-log`'s non-Admin branch (added 2026-09-08) hard-restricted every non-Admin caller to `entity_type=deal, action=stage_changed` only, deliberately excluding `reassigned`/`bulk_reassigned` so the Deal detail page's "Owner History" card stayed Admin-only. Per `FR-CRM-025`/`M-8`, a Sales Manager is the one who actually performs Deal reassignments and needs to see that history to rebalance workload without losing accountability: Admin-only was stricter than the story called for. `AuditLogHandler.List` now splits non-Admin callers into two tiers: Sales Rep still gets `stage_changed` only; Sales Manager also gets `reassigned`/`bulk_reassigned`. `entity_type`/`actor_id` stay ignored for both: full/unrestricted browsing is still Admin-only. Spec: §8.5.

## 2026-09-08: Deal Overview stage edits now write an audit trail

`PUT /deals/:id` (the Overview tab's full edit form) now writes a `stage_changed` audit log entry when the submitted stage differs from the deal's current one, same as the Kanban board's dedicated `PATCH /deals/:id/stage` already did. Previously a stage change made from the edit form (rather than dragging on the Kanban board) skipped the audit trail entirely: silently missing from both the Admin audit viewer and the frontend Activities pages' Deal "Pipeline History" section, which reads this same trail. New `TestDealUpdate_WritesStageChangedAuditLog` regression test. Spec: §8.5.

## 2026-09-08: Sales Rep gains Prospects + restricted audit-log access

`/prospects` (and its `/reports/prospect-source-conversion` sibling) opened up to `Sales Rep`, matching Marketing/Sales Manager/Admin: Sales Reps now work Prospects ahead of the Lead hand-off the same way they already work Leads/Deals. `/audit-log` also opened up from Admin-only to Admin/Sales Rep/Sales Manager, but `AuditLogHandler.List` hard-restricts what a non-Admin caller actually gets back to Deal stage-change history only (`entity_type=deal`, `action=stage_changed`), ignoring any `entity_type`/`actor_id` they pass; this lets the Activities pages surface a Deal's pipeline history as read-only context without granting the Admin audit viewer's full reach into other entity types or Deal actions like `reassigned`. Spec: §1.7, §3a, §8.5.

## 2026-09-04: Dormant-company / upsell-targeting

Added `Company.last_activity_at` (computed from `MAX(activities.created_at)` for company-scoped Activities only, not rolled up from Deals/Contacts: no migration/backfill needed), returned on `GET /companies` and `GET /companies/:id`, plus two new `GET /companies` filters: `stale_days` and `has_won_deal`. Implemented the Dashboard's previously-stubbed `upsell_opportunities` (`GET /dashboard/summary`): active Companies stale ≥60 days, bucketed into 3 tiers (60/90/120-day boundaries) capped at 10 companies each. Added `"company"` as a `NotificationRule.entity_type` (`checkCompanyDormantRule`), firing once per stale tier crossed, recipient resolved via the Company's most-recent Deal's owner; `GET /notification-log` gained a matching `company` branch (`company_id`/`company_name`, scoped the same way). Spec: §4, §9, §8.8.

## 2026-09-03: Deal required-field validation dedup

No behavior change: `DealHandler.Create`/`Update` each duplicated the same `company_id`/`contact_id`/`title`-required check verbatim; extracted into `validateDealRequiredFields`, mirroring the existing `validateDealValueAndDate`/`validateProbabilityAndLostReason` shared-validator pattern.

## 2026-09-01: Prospect entity (pre-Lead marketing funnel)

Added `Prospect`, a new funnel stage one step before `Lead`, and a new `Marketing` role to own it. `POST /prospects/:id/convert` mirrors `Lead.Convert`'s resolve-or-create-Company/Contact pattern one stage earlier, creating a `Lead` (back-referenced via the new `Lead.prospect_id`) and carrying over Attachments, guarded against double-conversion the same way (`converted_lead_id`). `Prospect.status` gained a fixed `ProspectStatus` enum (`New/Engaging/Nurturing/Disqualified/Converted`): unlike `Lead`, which tracks conversion only via `converted_deal_id` and has no "converted" status value, `ProspectStatusConverted` is a real enum member, so Create/Update now explicitly reject a client-supplied `status: "Converted"` (`422`) to keep it settable only via Convert. `/prospects` is gated to Admin/Marketing/Sales Manager, with bulk-*/Trash/Restore staying Admin/Sales-Manager-only like Leads'. `Task`/`Activity`/`Attachment`'s shared `related_type` union gained `'prospect'`. Spec: §3a.

## 2026-08-25: Auth session revocation, object storage abstraction, import batching, mailer TLS hardening

`POST /auth/logout` and deactivating a User now actually invalidate that user's existing JWT immediately (`User.token_version`, checked against the token's embedded value on every request), instead of a stateless no-op that left a token valid for its full `JWT_EXPIRY_HOURS` lifetime regardless. Introduced `utils.Storage` (`LocalStorage`/`S3Storage`/`MemoryStorage`) abstracting Quote/Contract/Attachment upload storage per `biz_spec/s3-migration-plan.md`: defaults to local disk (`STORAGE_BACKEND=local`, unchanged behavior), `STORAGE_BACKEND=s3` + `S3_*` vars switches to S3-compatible object storage. `POST /companies/import` and `/contacts/import` now preload existing-record matches in a handful of batched queries and run as one transaction instead of a SELECT-then-write per row, and cap a single import at 5,000 rows. `Company`/`Contact`/`Deal`/`Lead`/`User` deletes now stamp `deleted_by` and soft-delete atomically in one transaction (`utils.GenericSoftDelete`) rather than as two separate non-atomic writes. `internal/utils/mailer.go` now requires and verifies TLS (implicit or STARTTLS) rather than falling back to a plaintext connection. Added `X-Request-ID` correlation between access logs and error logs (`requestid` middleware). Batched the Task due-date reminder's per-task assignee/related-record lookups.

## 2026-08-24: Lead `company_id` FK

Replaced `Lead.company_name` (free text) with `Lead.company_id`, a nullable FK to `Company`: matches how `Deal`/`Contact` already reference their Company, closes a dedupe gap on `POST /leads/:id/convert`. Existing rows backfilled by case-insensitive name match, or a new Company created when none matched. Spec: §3.

## 2026-08-23: FlowAccount quote PDF extraction

`POST /deals/:dealId/quotes/upload` now attempts best-effort field extraction from an uploaded FlowAccount quotation PDF, pre-filling the new quote's number/scope-of-work/items/dates/totals instead of leaving it blank. Adds `Quote.extraction_status` (`ok`/`partial`/`failed`) and `extraction_warnings`. Spec: §7.4.

## 2026-08-23: Quote builder rebuild

Rebuilt `Quote`/`QuoteItem` with document numbering, scope of work, reference number, issue/credit-day fields, price type, VAT/WHT, per-item and whole-quote discounts, and separate customer-facing vs. internal notes. Spec: §7.4.

## 2026-08-22: Contract-signed-before-Won gate, source-deal-id validation fixes, Task priority + CustomerProduct fields

`FR-CRM-045`: a Deal can't move to `Won` unless it has a signed Contract. Fixed a validation gap on `CustomerProduct.source_deal_id`. Added priority to Task and additional fields to CustomerProduct.

## 2026-08-21: Admin-configurable option lists, lead scoring, notifications, reports

Replaced hardcoded/free-text `Company.industry`/`size`/`revenue_size`, `Contact.role_title`, and Product category with Admin-editable option lists (`/admin/industries`, `/admin/company-sizes`, `/admin/revenue-sizes`, `/admin/job-titles`, `/admin/product-categories`). Added `LeadScoringCriterion`-driven `Lead.score`/`classification` (`FR-CRM-006`/`007`), a `sales-cycle` report, and the `NotificationRule`/`NotificationLog` workflow-automation engine (`FR-CRM-100`–`102`). Added six new `/reports/*` endpoints plus CSV export/sort/filter support across all reports. Spec: §8.4, §8.8.

## 2026-08-20: Sales targets, annual revenue goal, Task bulk actions

Added per-quarter `SalesTarget` overrides (`FR-CRM-092`) and `AppSettings.annual_revenue_goal` (`FR-CRM-091`) feeding the dashboard. Added `PATCH /tasks/bulk-mark-done` and `/tasks/bulk-reassign`. Spec: §7.6, §8.6, §8.7, §9.

## 2026-08-19: RBAC gaps, upload-serving security fixes, govulncheck CVE fix, perf/security pass

Closed several RBAC enforcement gaps, fixed unauthenticated access to `/uploads`, patched a `fasthttp` CVE flagged by `govulncheck`, and general performance/security hardening.

## 2026-08-17: Deal forecasting, configurable pipeline stages, Quote expiration, sales quota

Added `Deal.probability` and `Quote.EffectiveStatus`-derived `expired` state, admin-configurable `PipelineStage`/`LeadSourceOption` (replacing the hardcoded `DealStage`/`LeadSource` enums), `AppSettings.quarterly_sales_target`, Quote↔Product linking, CSV export, and extended soft-delete trash/restore to Companies and Contacts.

## 2026-08-16: Products/Projects/Contracts backend, Attachments, bulk actions

Finished the Products/Customer-Products (§8.2) and Projects (§8.3) backend, added Contract PDF export, an Attachments API, auto-convert Leads to Deals from a pipeline drag, and Deal/Lead bulk actions + trash.

## 2026-08-14/15: Auth hardening, Railway deploy, integration tests

Company-email-only authentication (dropped username), forced password change on Admin-assigned passwords, Railway deploy support, first integration test suite, and initial `README.md`.

## Earlier

Initial backend build: Auth/Users, Leads, Companies, Contacts, Deals, Activities, Tags, Quotes (initial line-item shape), Payments, Tasks, Audit log, Dashboard aggregate, per `biz_spec/api-system-spec.md`'s original build order (§11).

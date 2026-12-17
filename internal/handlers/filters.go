package handlers

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// This file centralizes the query-param filter logic shared between each
// resource's List handler and its ExportHandler counterpart. Previously each
// export handler duplicated its List handler's filter block near-verbatim,
// and the two had already drifted (e.g. Deals export was missing List's
// assigned_to=unassigned special case, Companies export's search didn't
// cover website like List's did) — a filter added to one silently wouldn't
// apply to the other. Single source of truth per resource fixes that for good.

// tagFilter matches a row whose Tags array contains v, case-insensitively.
// Lowercasing v (rather than unnest+LOWER()-ing every row's tags) is what
// keeps this a plain `= ANY(tags)` lookup — usable by the GIN tags index —
// instead of a per-row scan; it's safe because normalizeTags (companies.go)
// already lowercases every tag at write time, and database.go's
// backfillLowercaseTags normalized every pre-existing row the same way.
// Shared by applyCompanyFilters and applyContactFilters, which both store
// Tags the same way (pq.StringArray); table qualifies the column, since a
// Contact list sorted by company_name joins companies, which has tags too.
func tagFilter(query *gorm.DB, table, v string) *gorm.DB {
	return query.Where("? = ANY("+table+".tags)", strings.ToLower(v))
}

// applyCompanyFilters applies the filters shared by CompanyHandler.List and
// ExportHandler.Companies: status, industry, tag, search (name, website or
// tax ID), tax_id/branch_code, updated_since, stale_days, has_won_deal.
// Returns a non-nil error (a 422 for the caller) only for an unparseable
// updated_since.
func applyCompanyFilters(query *gorm.DB, c *fiber.Ctx) (*gorm.DB, error) {
	if v := c.Query("status"); v != "" {
		// Case-insensitive: Status is meant to be the canonical lowercase
		// active/archived (now enforced on write, see normalizeCompanyStatus),
		// but older/imported rows may not be, so match defensively rather
		// than silently excluding them.
		query = query.Where("LOWER(companies.status) = LOWER(?)", v)
	}
	if v := c.Query("industry"); v != "" {
		// Case-insensitive: industry is free text that auto-registers
		// whatever casing it's typed with (utils.EnsureActiveIndustry), so
		// "Tech" and "tech" can both exist on stored rows even though
		// they're meant to be the same industry. Backed by an expression
		// index (database.go) since this can't use industry's plain index.
		query = query.Where("LOWER(companies.industry) = LOWER(?)", v)
	}
	if v := c.Query("tag"); v != "" {
		query = tagFilter(query, "companies", v)
	}
	if v := c.Query("search"); v != "" {
		like := utils.LikePattern(v)
		clause, args := "companies.name ILIKE ? ESCAPE '\\' OR companies.website ILIKE ? ESCAPE '\\'", []interface{}{like, like}
		// Tax IDs are stored without spaces/dashes, so the term is normalized
		// the same way before matching that column. Skipped when nothing is
		// left ("-"), since an empty pattern would match every tax ID.
		if taxID := utils.NormalizeTaxID(v); taxID != "" {
			clause += " OR companies.tax_id ILIKE ? ESCAPE '\\'"
			args = append(args, utils.LikePattern(taxID))
		}
		query = query.Where(clause, args...)
	}
	// tax_id/branch_code — exact match, for integrations that identify a
	// Company by its tax ID + branch rather than by name. tax_id is
	// normalized like stored values, so "0-1055-55555-55-5" still matches.
	// A value with nothing left after that ("-", " ") matches no Company
	// rather than dropping the filter: a caller that takes the first result
	// as its match must not get an arbitrary Company back. That needs no
	// special case: no stored tax_id is "" (writes and the boot-time
	// normalization store blank as NULL). An empty ?tax_id= is still "no
	// filter", like every other parameter.
	if raw := c.Query("tax_id"); raw != "" {
		query = query.Where("companies.tax_id = ?", utils.NormalizeTaxID(raw))
	}
	if v := strings.TrimSpace(c.Query("branch_code")); v != "" {
		query = query.Where("companies.branch_code = ?", v)
	}
	// updated_since (inclusive, RFC 3339 or YYYY-MM-DD) — lets a sync pull
	// only the Companies changed since its last run.
	if v := c.Query("updated_since"); v != "" {
		t, err := parseTimeBound(v)
		if err != nil {
			return query, err
		}
		query = query.Where("companies.updated_at >= ?", t)
	}
	// stale_days — only companies with no company-scoped Activity (see
	// company_activity.go's withLastActivityAt for the same "related_type =
	// 'company'" definition) at or after the cutoff, i.e. last_activity_at is
	// NULL or older than stale_days. Expressed as a NOT EXISTS rather than
	// relying on withLastActivityAt's joined alias, so this filter works
	// standalone here (and in ExportHandler.Companies, which shares this
	// function but never joins the activity subquery itself).
	if v := c.Query("stale_days"); v != "" {
		if days, err := strconv.Atoi(v); err == nil {
			cutoff := time.Now().AddDate(0, 0, -days)
			query = query.Where(
				"NOT EXISTS (SELECT 1 FROM activities WHERE activities.related_type = ? AND activities.related_id = companies.id AND activities.created_at >= ?)",
				models.RelatedTypeCompany, cutoff,
			)
		}
	}
	// has_won_deal — "true"/"false" string param; only companies with (or
	// without) at least one live (not trashed) Deal at status = 'won'.
	if v := c.Query("has_won_deal"); v != "" {
		if hasWonDeal, err := strconv.ParseBool(v); err == nil {
			exists := "EXISTS (SELECT 1 FROM deals WHERE deals.company_id = companies.id AND deals.status = ? AND deals.deleted_at IS NULL)"
			if !hasWonDeal {
				exists = "NOT " + exists
			}
			query = query.Where(exists, models.DealStatusWon)
		}
	}
	return query, nil
}

// applyUpdatedSince narrows query to rows of table updated at or after
// ?updated_since= (inclusive, RFC 3339 or YYYY-MM-DD, as Companies take it),
// so a sync can pull only what changed since its last run. A bad value
// writes the 422 and returns ok=false; no parameter is a no-op.
func applyUpdatedSince(c *fiber.Ctx, query *gorm.DB, table string) (*gorm.DB, bool) {
	v := c.Query("updated_since")
	if v == "" {
		return query, true
	}
	t, err := parseTimeBound(v)
	if err != nil {
		_ = updatedSinceInvalid(c)
		return query, false
	}
	return query.Where(table+".updated_at >= ?", t), true
}

// applyContactFilters applies company_id/status/tag/search filters shared by
// ContactHandler.List and ExportHandler.Contacts. Every column is qualified
// with contacts.: sort=company_name joins companies (utils.
// ApplyCompanyNameSort), which also has status/name/email/tags, and a bare
// column there is a 500 ("column reference is ambiguous").
func applyContactFilters(query *gorm.DB, c *fiber.Ctx) *gorm.DB {
	if v := c.Query("company_id"); v != "" {
		query = query.Where("contacts.company_id = ?", v)
	}
	if v := c.Query("status"); v != "" {
		// Case-insensitive: Status is meant to be the canonical lowercase
		// active/archived (now enforced on write, see
		// normalizeActiveArchivedStatus), but older/imported rows may not
		// be, so match defensively rather than silently excluding them.
		query = query.Where("LOWER(contacts.status) = LOWER(?)", v)
	}
	if v := c.Query("tag"); v != "" {
		query = tagFilter(query, "contacts", v)
	}
	if v := c.Query("search"); v != "" {
		like := utils.LikePattern(v)
		query = query.Where("contacts.name ILIKE ? ESCAPE '\\' OR contacts.email ILIKE ? ESCAPE '\\'", like, like)
	}
	return consentFilter(query, c, "contacts")
}

// consentFilter applies ?marketing_consent=true|false|unknown|not_declined (models.
// ConsentFields): opted in, opted out, or never recorded. Anything else is
// ignored, like the other boolean filters here.
func consentFilter(query *gorm.DB, c *fiber.Ctx, table string) *gorm.DB {
	switch c.Query("marketing_consent") {
	case "true":
		return query.Where(table + ".marketing_consent = true")
	case "false":
		return query.Where(table + ".marketing_consent = false")
	case "unknown":
		return query.Where(table + ".marketing_consent IS NULL")
	case "not_declined":
		// Agreed or never asked — everyone except an explicit opt-out
		// (campaign audiences default to this).
		return query.Where(table + ".marketing_consent IS DISTINCT FROM false")
	}
	return query
}

// applyDealFilters applies stage/status/company_id/assigned_to/business_unit/
// channel/search filters shared by DealHandler.List and ExportHandler.Deals.
// Columns are qualified with deals. for the same reason as
// applyContactFilters: sort=company_name joins companies (status, ...).
func applyDealFilters(query *gorm.DB, c *fiber.Ctx) *gorm.DB {
	if v := c.Query("stage"); v != "" {
		query = query.Where("deals.stage = ?", v)
	}
	if v := c.Query("status"); v != "" {
		query = query.Where("deals.status = ?", v)
	}
	if v := c.Query("company_id"); v != "" {
		query = query.Where("deals.company_id = ?", v)
	}
	if v := c.Query("assigned_to"); v == "unassigned" {
		query = query.Where("deals.assigned_to IS NULL")
	} else if v != "" {
		query = query.Where("deals.assigned_to = ?", v)
	}
	if v := c.Query("business_unit"); v != "" {
		query = query.Where("deals.business_unit = ?", v)
	}
	if v := c.Query("channel"); v != "" {
		query = query.Where("deals.channel = ?", v)
	}
	query = applyAdCampaignFilter(query, c, "deals")
	if v := c.Query("search"); v != "" {
		query = query.Where("deals.title ILIKE ? ESCAPE '\\'", utils.LikePattern(v))
	}
	return query
}

// applyProductFilters applies category/search filters shared by
// ProductHandler.List and ExportHandler.Products.
func applyProductFilters(query *gorm.DB, c *fiber.Ctx) *gorm.DB {
	if v := c.Query("category"); v != "" {
		query = query.Where("category = ?", v)
	}
	if v := c.Query("search"); v != "" {
		query = query.Where("name ILIKE ? ESCAPE '\\'", utils.LikePattern(v))
	}
	return query
}

// relatedRecordNameMatch is a WHERE fragment matching a row whose
// polymorphic (related_type, related_id) pair points at a record whose
// display name ILIKEs the bound pattern — the same label the frontend shows
// in a Task/Activity row's "Related" column (Deal title; Contact/Company/
// Prospect/Lead name). Needs the pattern bound five times, once per
// subquery; see relatedRecordNameArgs. `table` qualifies the outer row's
// columns so this composes safely with other joins.
func relatedRecordNameMatch(table string) string {
	col := func(c string) string { return table + "." + c }
	sub := func(relatedType, target, nameCol string) string {
		return "(" + col("related_type") + " = '" + relatedType + "' AND EXISTS (SELECT 1 FROM " + target +
			" r WHERE r.id = " + col("related_id") + " AND r." + nameCol + " ILIKE ? ESCAPE '\\'))"
	}
	return sub("deal", "deals", "title") + " OR " +
		sub("contact", "contacts", "name") + " OR " +
		sub("company", "companies", "name") + " OR " +
		sub("prospect", "prospects", "name") + " OR " +
		sub("lead", "leads", "name")
}

func relatedRecordNameArgs(like string) []interface{} {
	return []interface{}{like, like, like, like, like}
}

// parseTimeBound accepts either a full RFC 3339 timestamp (what the Tasks
// page sends: the viewer's local midnight, with offset, so "today" means the
// viewer's today rather than the server's) or a bare YYYY-MM-DD date, read
// as server-local midnight (calendar.ParseLocalMidnight) — the same reading
// as the reports' date_from/date_to (utils.ParseDateRange).
func parseTimeBound(v string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	return calendar.ParseLocalMidnight(v)
}

// dateRangeQuery reads ?date_from=&date_to= (or the from/to aliases),
// YYYY-MM-DD, both inclusive server-local days — the one parser every
// report, dashboard and the audit log filter created_at through, via
// DateRange.Apply. A bad range is a *utils.DateRangeError, which a fetch
// function shared by a JSON and a CSV handler hands back like any other
// error; reportError turns it into the 422.
func dateRangeQuery(c *fiber.Ctx) (utils.DateRange, error) {
	pick := func(names ...string) (string, string) {
		for _, name := range names {
			if v := c.Query(name); v != "" {
				return name, v
			}
		}
		return names[0], ""
	}
	fromName, fromValue := pick("date_from", "from")
	toName, toValue := pick("date_to", "to")
	return utils.ParseDateRange(fromName, fromValue, toName, toValue)
}

// reportError writes err as a 422 when it's a *utils.DateRangeError,
// otherwise the 500 with internalMsg.
func reportError(c *fiber.Ctx, err error, internalMsg string) error {
	var dre *utils.DateRangeError
	if errors.As(err, &dre) {
		return utils.ValidationError(c, dre.Message, dre.Fields)
	}
	return utils.Internal(c, internalMsg)
}

// applyTaskFilters applies the GET /tasks filter block:
//   - related_type+related_id together (a detail page's own Tasks tab), or
//     related_type alone (every task linked to that kind of record);
//   - status, assigned_to (a user id, or "unassigned"), campaign_id;
//   - search: title/description, or the linked record's display name;
//   - business_unit: tasks whose linked Deal/Prospect/Lead has that
//     business unit (Contact/Company-linked tasks never match);
//   - due_from (inclusive) / due_before (exclusive): RFC 3339 or YYYY-MM-DD
//     bounds on due_date — the Tasks page's Overdue/Today/Upcoming groups.
//
// status=pending must keep working without related_type/related_id for the
// dashboard widget. Returns a non-nil error (a 400 for the caller) only for
// an unparseable due_from/due_before.
func applyTaskFilters(query *gorm.DB, c *fiber.Ctx) (*gorm.DB, error) {
	relatedType := c.Query("related_type")
	relatedID := c.Query("related_id")
	if relatedType != "" && relatedID != "" {
		query = query.Where("tasks.related_type = ? AND tasks.related_id = ?", relatedType, relatedID)
	} else if relatedType != "" {
		query = query.Where("tasks.related_type = ?", relatedType)
	}
	if v := c.Query("status"); v != "" {
		query = query.Where("tasks.status = ?", v)
	}
	if v := c.Query("assigned_to"); v == "unassigned" {
		query = query.Where("tasks.assigned_to IS NULL")
	} else if v != "" {
		query = query.Where("tasks.assigned_to = ?", v)
	}
	if v := c.Query("campaign_id"); v != "" {
		query = query.Where("tasks.campaign_id = ?", v)
	}
	if v := c.Query("search"); v != "" {
		like := utils.LikePattern(v)
		args := append([]interface{}{like, like}, relatedRecordNameArgs(like)...)
		query = query.Where("tasks.title ILIKE ? ESCAPE '\\' OR regexp_replace(tasks.description, '<[^>]*>', '', 'g') ILIKE ? ESCAPE '\\' OR "+relatedRecordNameMatch("tasks"), args...)
	}
	if v := c.Query("business_unit"); v != "" {
		query = query.Where(
			"(tasks.related_type = 'deal' AND tasks.related_id IN (SELECT id FROM deals WHERE business_unit = ?)) OR "+
				"(tasks.related_type = 'prospect' AND tasks.related_id IN (SELECT id FROM prospects WHERE business_unit = ?)) OR "+
				"(tasks.related_type = 'lead' AND tasks.related_id IN (SELECT id FROM leads WHERE business_unit = ?))",
			v, v, v)
	}
	if v := c.Query("due_from"); v != "" {
		t, err := parseTimeBound(v)
		if err != nil {
			return query, err
		}
		query = query.Where("tasks.due_date >= ?", t)
	}
	if v := c.Query("due_before"); v != "" {
		t, err := parseTimeBound(v)
		if err != nil {
			return query, err
		}
		query = query.Where("tasks.due_date < ?", t)
	}
	return query, nil
}

// applyProjectFilters applies status/company_id filters shared by
// ProjectHandler.List and ExportHandler.Projects.
func applyProjectFilters(query *gorm.DB, c *fiber.Ctx) *gorm.DB {
	if v := c.Query("status"); v != "" {
		query = query.Where("status = ?", v)
	}
	if v := c.Query("company_id"); v != "" {
		query = query.Where("company_id = ?", v)
	}
	return query
}

// applyLeadLikeFilters applies the status/source/assigned_to/company_id/
// search/exclude_converted filter block shared by LeadHandler.List and
// ProspectHandler.List — both resources have an identical filter shape;
// only the table name (needed for the company_id column-qualification and
// the Company-name join/sort helpers below) and the "already converted"
// column name differ between them. Returns the query plus whether a Company
// join is needed for sort (see utils.ApplyNullableCompanySearch) and the
// sort field, for applyLeadLikeSort once the caller has counted.
//
// Every filter column is qualified with table: status collides with
// Company's own `status` column once utils.ApplyNullableCompanySearch LEFT
// JOINs companies (search or a company_name sort), and an unqualified
// `status = ?` alongside that join is ambiguous to Postgres — a 500 on
// e.g. `?status=New&search=acme`. The other columns don't collide today,
// but qualifying them the same way keeps it that way.
func applyLeadLikeFilters(query *gorm.DB, c *fiber.Ctx, table, excludeConvertedColumn string) (*gorm.DB, bool, string) {
	if v := c.Query("status"); v != "" {
		query = query.Where(table+".status = ?", v)
	}
	return applyLeadLikeScopeFilters(query, c, table, excludeConvertedColumn)
}

// applyLeadLikeScopeFilters is applyLeadLikeFilters without the status
// filter — every other filter, for a per-status breakdown under the same
// view (LeadHandler.StatusCounts).
func applyLeadLikeScopeFilters(query *gorm.DB, c *fiber.Ctx, table, excludeConvertedColumn string) (*gorm.DB, bool, string) {
	query = consentFilter(query, c, table)
	if v := c.Query("source"); v != "" {
		query = query.Where(table+".source = ?", v)
	}
	if v := c.Query("assigned_to"); v == "unassigned" {
		query = query.Where(table + ".assigned_to IS NULL")
	} else if v != "" {
		query = query.Where(table+".assigned_to = ?", v)
	}
	if v := c.Query("company_id"); v != "" {
		query = query.Where(table+".company_id = ?", v)
	}
	query = applyAdCampaignFilter(query, c, table)
	// Unlike Company/Contact tags (tagFilter), Lead/Prospect tags aren't
	// lowercased on write, so match case-insensitively row by row — fine at
	// this table size, and it's an opt-in filter.
	if v := c.Query("tag"); v != "" {
		query = query.Where("EXISTS (SELECT 1 FROM unnest("+table+".tags) AS tag WHERE LOWER(tag) = LOWER(?))", v)
	}
	// score_band=hot or a comma list (hot,sql) — Leads only, Prospects
	// aren't scored. Values are whatever ScoreBand holds for the configured
	// band style (cold…hot or a–d); unknown values simply match nothing.
	if v := c.Query("score_band"); v != "" && table == "leads" {
		query = query.Where("leads.score_band IN ?", strings.Split(v, ","))
	}

	sortField := strings.TrimPrefix(c.Query("sort"), "-")
	search := c.Query("search")
	query, needsCompanyJoin := utils.ApplyNullableCompanySearch(query, table, sortField, search)
	if c.Query("exclude_converted") == "true" {
		query = query.Where(table + "." + excludeConvertedColumn + " IS NULL")
	}
	if c.Query("only_converted") == "true" {
		query = query.Where(table + "." + excludeConvertedColumn + " IS NOT NULL")
	}
	return query, needsCompanyJoin, sortField
}

// applyLeadLikeSort is applyLeadLikeFilters' ORDER BY half. Apply it after
// Count: the narrowed SELECT list the company join needs breaks COUNT(*) on
// Postgres ("column leads.* does not exist"). The fallback sort is
// table-qualified: with the companies join bare created_at/name would be
// ambiguous, and a searched list needs a stable order to page.
func applyLeadLikeSort(query *gorm.DB, c *fiber.Ctx, table string, needsCompanyJoin bool, sortField string) *gorm.DB {
	if needsCompanyJoin {
		query = utils.ApplyNullableCompanySort(query, table, c.Query("sort"), sortField)
	}
	if sortField == "company_name" {
		return query
	}
	// sort=status groups Leads by their workflow order — the Admin-configured
	// LeadStage sort order (New, Contacted, Qualified, Nurturing, Disqualified
	// by default; reversed for -status), a status with no stage row last —
	// newest first within each group. Not alphabetical: "Contacted" would
	// come before "New".
	if sort := c.Query("sort"); table == "leads" && (sort == "status" || sort == "-status") {
		dir := " ASC"
		if sort == "-status" {
			dir = " DESC"
		}
		return query.Order("COALESCE((SELECT lead_stages.sort_order FROM lead_stages WHERE lead_stages.name = leads.status AND lead_stages.deleted_at IS NULL LIMIT 1), 2147483647)" + dir).
			Order("leads.created_at DESC").Order("leads.id DESC")
	}
	// Only Leads carry a score. sort=-score is the lead priority order:
	// highest score, then the most recently engaged, then newest id.
	if sort := c.Query("sort"); table == "leads" && (sort == "score" || sort == "-score") {
		dir := " DESC"
		if sort == "score" {
			dir = " ASC"
		}
		return query.Order("leads.score" + dir).Order("leads.last_engaged_at DESC NULLS LAST").Order("leads.id DESC")
	}
	return utils.ApplyTableSort(query, table, c.Query("sort"), map[string]bool{"created_at": true, "updated_at": true, "name": true, "position": true}, "-created_at")
}

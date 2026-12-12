package handlers

import (
	"errors"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// maxDuplicateIDs caps duplicate_of; the client only needs a few to link to.
const maxDuplicateIDs = 10

// whereSameEmail / whereSamePhone are the duplicate match conditions
// (rejectDuplicate, LeadHandler.Duplicates): email compared trimmed and
// lowercased, phone by utils.NormalizePhone. Both take the already
// normalized value, which must not be "".
func whereSameEmail(q *gorm.DB, normalizedEmail string) *gorm.DB {
	return q.Where("LOWER(TRIM(email)) = ?", normalizedEmail)
}

func whereSamePhone(q *gorm.DB, normalizedPhone string) *gorm.DB {
	return q.Where("phone <> '' AND "+utils.NormalizedPhoneSQL("phone")+" = ?", normalizedPhone)
}

// whereSameEmailOrPhone matches either condition; an empty normalized value
// skips its half. At least one must be non-empty.
func whereSameEmailOrPhone(q *gorm.DB, normalizedEmail, normalizedPhone string) *gorm.DB {
	var cond *gorm.DB
	if normalizedEmail != "" {
		cond = whereSameEmail(q.Session(&gorm.Session{NewDB: true}), normalizedEmail)
	}
	if normalizedPhone != "" {
		phone := whereSamePhone(q.Session(&gorm.Session{NewDB: true}), normalizedPhone)
		if cond == nil {
			cond = phone
		} else {
			cond = cond.Or(phone)
		}
	}
	return q.Where(cond)
}

// duplicateMatchedFields names which of email/phone a row shares with the
// normalized pair, in that order (the same comparison as the SQL above).
func duplicateMatchedFields(normalizedEmail, normalizedPhone, email, phone string) []string {
	matched := make([]string, 0, 2)
	if normalizedEmail != "" && utils.NormalizeEmail(email) == normalizedEmail {
		matched = append(matched, "email")
	}
	if normalizedPhone != "" && utils.NormalizePhone(phone) == normalizedPhone {
		matched = append(matched, "phone")
	}
	return matched
}

// rejectDuplicate is the duplicate check Lead, Prospect and Contact Create
// share. It looks for non-deleted rows of model with the same email
// (case-insensitive) or phone (utils.NormalizePhone) and, on a match, writes
// a 409 (utils.DuplicateConflict) naming the matching fields and rows.
// ?allow_duplicate=true skips the check, for a user who has seen the 409 and
// means to create the record anyway.
//
// Returns utils.ErrHandled once a response is written — the caller should
// `return nil`, like the validateX helpers.
func rejectDuplicate(c *fiber.Ctx, db *gorm.DB, model interface{}, noun, email, phone string) error {
	if c.QueryBool("allow_duplicate") {
		return nil
	}
	fields := map[string][]string{}
	var ids []uint

	if e := utils.NormalizeEmail(email); e != "" {
		var found []uint
		if err := whereSameEmail(db.Model(model), e).
			Order("id").Limit(maxDuplicateIDs).Pluck("id", &found).Error; err != nil {
			_ = utils.Internal(c, "Failed to check for duplicates")
			return utils.ErrHandled
		}
		if len(found) > 0 {
			fields["email"] = []string{"duplicate"}
			ids = append(ids, found...)
		}
	}
	if p := utils.NormalizePhone(phone); p != "" {
		var found []uint
		if err := whereSamePhone(db.Model(model), p).
			Order("id").Limit(maxDuplicateIDs).Pluck("id", &found).Error; err != nil {
			_ = utils.Internal(c, "Failed to check for duplicates")
			return utils.ErrHandled
		}
		if len(found) > 0 {
			fields["phone"] = []string{"duplicate"}
			ids = append(ids, found...)
		}
	}
	if len(ids) == 0 {
		return nil
	}

	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) > maxDuplicateIDs {
		ids = ids[:maxDuplicateIDs]
	}
	matched := make([]string, 0, 2)
	for _, f := range []string{"email", "phone"} {
		if _, ok := fields[f]; ok {
			matched = append(matched, f)
		}
	}
	msg := "A " + noun + " with the same " + strings.Join(matched, " and ") + " already exists"
	_ = utils.DuplicateConflict(c, msg, fields, ids)
	return utils.ErrHandled
}

// Possible duplicates: GET /leads|contacts|prospects/:id/duplicates.
//
// Each lists the other non-deleted Leads, Contacts and Prospects with the
// same email or phone as the record (the duplicate-409 matching above), at
// most maxDuplicateIDs of each, ordered by id. Records of the record's own
// type are always candidates. Records of another type are left out when
// they are this same person's other funnel record: linked to it (Prospect →
// Lead → Contact/Deal), or at the same Company. And a pair a user marked
// "Not a duplicate" (DuplicateDismissal) is left out both ways.

type duplicateLeadRow struct {
	ID              uint              `json:"id"`
	Name            string            `json:"name"`
	Email           string            `json:"email"`
	Phone           string            `json:"phone"`
	Status          models.LeadStatus `json:"status"`
	ConvertedDealID *uint             `json:"converted_deal_id"`
	Matched         []string          `json:"matched"`
}

type duplicateContactRow struct {
	ID        uint     `json:"id"`
	Name      string   `json:"name"`
	CompanyID uint     `json:"company_id"`
	Email     string   `json:"email"`
	Phone     string   `json:"phone"`
	Matched   []string `json:"matched"`
}

type duplicateProspectRow struct {
	ID              uint                  `json:"id"`
	Name            string                `json:"name"`
	Email           string                `json:"email"`
	Phone           string                `json:"phone"`
	Status          models.ProspectStatus `json:"status"`
	ConvertedLeadID *uint                 `json:"converted_lead_id"`
	Matched         []string              `json:"matched"`
}

// recordDuplicates is the data of every duplicates endpoint; each list is
// always an array. matched is ["email"], ["phone"] or both, in that order.
type recordDuplicates struct {
	Leads     []duplicateLeadRow     `json:"leads"`
	Contacts  []duplicateContactRow  `json:"contacts"`
	Prospects []duplicateProspectRow `json:"prospects"`
}

// duplicateScope narrows one candidate query; nil leaves it as is.
type duplicateScope func(*gorm.DB) *gorm.DB

// duplicateSearch is the record whose duplicates are listed, and the
// per-type exclusions for its linked records.
type duplicateSearch struct {
	kind      models.DuplicateKind
	id        uint
	email     string // raw; normalized here
	phone     string
	leads     duplicateScope
	contacts  duplicateScope
	prospects duplicateScope
}

// whereNotDismissed leaves out candidates of kind cand that a
// DuplicateDismissal pairs with (selfKind, selfID), whichever side it's on.
func whereNotDismissed(q *gorm.DB, selfKind models.DuplicateKind, selfID uint, cand models.DuplicateKind) *gorm.DB {
	return q.Where(`id NOT IN (
		SELECT b_id FROM duplicate_dismissals WHERE a_type = ? AND a_id = ? AND b_type = ?
		UNION ALL
		SELECT a_id FROM duplicate_dismissals WHERE b_type = ? AND b_id = ? AND a_type = ?)`,
		selfKind, selfID, cand, selfKind, selfID, cand)
}

// duplicateQuery is one candidate type's query: same email or phone, not
// the record itself, not dismissed, plus scope.
func (s duplicateSearch) query(db *gorm.DB, model interface{}, cand models.DuplicateKind, scope duplicateScope, email, phone string) *gorm.DB {
	q := whereSameEmailOrPhone(db.Model(model), email, phone)
	if cand == s.kind {
		q = q.Where("id <> ?", s.id)
	}
	q = whereNotDismissed(q, s.kind, s.id, cand)
	if scope != nil {
		q = scope(q)
	}
	return q.Order("id").Limit(maxDuplicateIDs)
}

// find runs the three candidate queries.
func (s duplicateSearch) find(db *gorm.DB) (recordDuplicates, error) {
	out := recordDuplicates{Leads: []duplicateLeadRow{}, Contacts: []duplicateContactRow{}, Prospects: []duplicateProspectRow{}}
	email, phone := utils.NormalizeEmail(s.email), utils.NormalizePhone(s.phone)
	if email == "" && phone == "" {
		return out, nil
	}

	var leads []models.Lead
	if err := s.query(db, &models.Lead{}, models.DuplicateKindLead, s.leads, email, phone).Find(&leads).Error; err != nil {
		return out, err
	}
	for _, l := range leads {
		out.Leads = append(out.Leads, duplicateLeadRow{
			ID: l.ID, Name: l.Name, Email: l.Email, Phone: l.Phone, Status: l.Status,
			ConvertedDealID: l.ConvertedDealID,
			Matched:         duplicateMatchedFields(email, phone, l.Email, l.Phone),
		})
	}

	var contacts []models.Contact
	if err := s.query(db, &models.Contact{}, models.DuplicateKindContact, s.contacts, email, phone).Find(&contacts).Error; err != nil {
		return out, err
	}
	for _, ct := range contacts {
		out.Contacts = append(out.Contacts, duplicateContactRow{
			ID: ct.ID, Name: ct.Name, CompanyID: ct.CompanyID, Email: ct.Email, Phone: ct.Phone,
			Matched: duplicateMatchedFields(email, phone, ct.Email, ct.Phone),
		})
	}

	var prospects []models.Prospect
	if err := s.query(db, &models.Prospect{}, models.DuplicateKindProspect, s.prospects, email, phone).Find(&prospects).Error; err != nil {
		return out, err
	}
	for _, p := range prospects {
		out.Prospects = append(out.Prospects, duplicateProspectRow{
			ID: p.ID, Name: p.Name, Email: p.Email, Phone: p.Phone, Status: p.Status,
			ConvertedLeadID: p.ConvertedLeadID,
			Matched:         duplicateMatchedFields(email, phone, p.Email, p.Phone),
		})
	}
	return out, nil
}

// scopes composes duplicateScopes, skipping nils.
func scopes(fns ...duplicateScope) duplicateScope {
	return func(q *gorm.DB) *gorm.DB {
		for _, fn := range fns {
			if fn != nil {
				q = fn(q)
			}
		}
		return q
	}
}

func where(query string, args ...interface{}) duplicateScope {
	return func(q *gorm.DB) *gorm.DB { return q.Where(query, args...) }
}

// whereIf is where when cond holds, else nil.
func whereIf(cond bool, query string, args ...interface{}) duplicateScope {
	if !cond {
		return nil
	}
	return where(query, args...)
}

// Duplicates godoc
// @Summary Possible duplicates of a lead (Sales pipeline roles)
// @Description Other non-deleted Leads, Contacts and Prospects with the same email (trimmed, case-insensitive) or phone (digits only, +66 read as 0) as this Lead, the same matching as the duplicate 409 on create. At most 10 of each, ordered by id; every list is always an array. Left out: the Lead itself; Contacts at the Lead's own Company, its linked Contact (contact_id) and the Contact on the Deal it became; Prospects it came from (prospect_id), that converted into it, or at its Company (those are this person's other records); and any record marked "Not a duplicate" of it. A Lead with no email and no phone has none.
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param id path int true "Lead ID"
// @Success 200 {object} handlers.recordDuplicates "leads (id, name, email, phone, status, converted_deal_id, matched), contacts (id, name, company_id, email, phone, matched) and prospects (id, name, email, phone, status, converted_lead_id, matched)"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Router /leads/{id}/duplicates [get]
func (h *LeadHandler) Duplicates(c *fiber.Ctx) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	var dealContactID uint
	if lead.ConvertedDealID != nil {
		// Unscoped: the Deal may since have been soft-deleted.
		var deal models.Deal
		if err := h.DB.Unscoped().Select("id", "contact_id").First(&deal, *lead.ConvertedDealID).Error; err == nil {
			dealContactID = deal.ContactID
		}
	}
	search := duplicateSearch{
		kind: models.DuplicateKindLead, id: lead.ID, email: lead.Email, phone: lead.Phone,
		// A Contact at the Lead's own Company with the same email or phone
		// is this person: Prospect→Lead Convert creates it with the Lead,
		// and Lead→Deal Convert reuses it.
		contacts: scopes(
			whereIf(lead.CompanyID != nil, "company_id <> ?", derefID(lead.CompanyID)),
			whereIf(lead.ContactID != nil, "id <> ?", derefID(lead.ContactID)),
			whereIf(dealContactID != 0, "id <> ?", dealContactID),
		),
		prospects: scopes(
			whereIf(lead.ProspectID != nil, "id <> ?", derefID(lead.ProspectID)),
			where("converted_lead_id IS DISTINCT FROM ?", lead.ID),
			whereIf(lead.CompanyID != nil, "company_id IS DISTINCT FROM ?", derefID(lead.CompanyID)),
		),
	}
	out, err := search.find(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to check for duplicates")
	}
	return utils.OK(c, out)
}

// Duplicates godoc
// @Summary Possible duplicates of a contact (Sales pipeline roles)
// @Description Other non-deleted Contacts (at any Company), Leads and Prospects with the same email (trimmed, case-insensitive) or phone (digits only, +66 read as 0) as this Contact. At most 10 of each, ordered by id; every list is always an array. Left out: the Contact itself; Leads linked to it (contact_id), at its Company, or whose Deal is on it; Prospects at its Company or converted into a Lead linked to it (those are this person's other records); and any record marked "Not a duplicate" of it. A Contact with no email and no phone has none.
// @Tags contacts
// @Security BearerAuth
// @Produce json
// @Param id path int true "Contact ID"
// @Success 200 {object} handlers.recordDuplicates "leads, contacts and prospects"
// @Failure 404 {object} map[string]interface{} "Contact not found"
// @Router /contacts/{id}/duplicates [get]
func (h *ContactHandler) Duplicates(c *fiber.Ctx) error {
	var contact models.Contact
	if err := utils.FindByID(c, h.DB, &contact, "Contact not found"); err != nil {
		return nil
	}
	search := duplicateSearch{
		kind: models.DuplicateKindContact, id: contact.ID, email: contact.Email, phone: contact.Phone,
		// Raw subqueries (no soft-delete scope): a since-deleted Deal or
		// Lead still says whose record this is.
		leads: scopes(
			where("contact_id IS DISTINCT FROM ?", contact.ID),
			where("company_id IS DISTINCT FROM ?", contact.CompanyID),
			where("(converted_deal_id IS NULL OR converted_deal_id NOT IN (SELECT id FROM deals WHERE contact_id = ?))", contact.ID),
		),
		prospects: scopes(
			where("company_id IS DISTINCT FROM ?", contact.CompanyID),
			where("(converted_lead_id IS NULL OR converted_lead_id NOT IN (SELECT id FROM leads WHERE contact_id = ?))", contact.ID),
		),
	}
	out, err := search.find(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to check for duplicates")
	}
	return utils.OK(c, out)
}

// Duplicates godoc
// @Summary Possible duplicates of a potential customer (Sales pipeline roles)
// @Description Other non-deleted Prospects, Leads and Contacts with the same email (trimmed, case-insensitive) or phone (digits only, +66 read as 0) as this Prospect. At most 10 of each, ordered by id; every list is always an array. Left out: the Prospect itself; the Lead it converted into, Leads that came from it (prospect_id) and Leads at its Company; the converted Lead's Contact and Contacts at its Company (those are this person's other records); and any record marked "Not a duplicate" of it. A Prospect with no email and no phone has none.
// @Tags prospects
// @Security BearerAuth
// @Produce json
// @Param id path int true "Prospect ID"
// @Success 200 {object} handlers.recordDuplicates "leads, contacts and prospects"
// @Failure 404 {object} map[string]interface{} "Prospect not found"
// @Router /prospects/{id}/duplicates [get]
func (h *ProspectHandler) Duplicates(c *fiber.Ctx) error {
	var prospect models.Prospect
	if err := utils.FindByID(c, h.DB, &prospect, "Prospect not found"); err != nil {
		return nil
	}
	var leadContactID uint
	if prospect.ConvertedLeadID != nil {
		// Unscoped: the Lead may since have been soft-deleted.
		var lead models.Lead
		if err := h.DB.Unscoped().Select("id", "contact_id").First(&lead, *prospect.ConvertedLeadID).Error; err == nil && lead.ContactID != nil {
			leadContactID = *lead.ContactID
		}
	}
	search := duplicateSearch{
		kind: models.DuplicateKindProspect, id: prospect.ID, email: prospect.Email, phone: prospect.Phone,
		leads: scopes(
			whereIf(prospect.ConvertedLeadID != nil, "id <> ?", derefID(prospect.ConvertedLeadID)),
			where("prospect_id IS DISTINCT FROM ?", prospect.ID),
			whereIf(prospect.CompanyID != nil, "company_id IS DISTINCT FROM ?", derefID(prospect.CompanyID)),
		),
		contacts: scopes(
			whereIf(leadContactID != 0, "id <> ?", leadContactID),
			whereIf(prospect.CompanyID != nil, "company_id <> ?", derefID(prospect.CompanyID)),
		),
	}
	out, err := search.find(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to check for duplicates")
	}
	return utils.OK(c, out)
}

func derefID(id *uint) uint {
	if id == nil {
		return 0
	}
	return *id
}

// dismissDuplicateForm is the body of POST .../duplicates/dismiss.
type dismissDuplicateForm struct {
	Kind models.DuplicateKind `json:"kind"`
	ID   uint                 `json:"id"`
}

// duplicateModelFor is an empty model of kind, for an existence check.
func duplicateModelFor(kind models.DuplicateKind) interface{} {
	switch kind {
	case models.DuplicateKindLead:
		return &models.Lead{}
	case models.DuplicateKindContact:
		return &models.Contact{}
	default:
		return &models.Prospect{}
	}
}

func duplicateKindLabel(kind models.DuplicateKind) string {
	switch kind {
	case models.DuplicateKindLead:
		return "Lead"
	case models.DuplicateKindContact:
		return "Contact"
	default:
		return "Prospect"
	}
}

// dismissDuplicate records "Not a duplicate" between :id (of selfKind) and
// the body's {kind, id}: stored once per pair (normalized, unique), so a
// repeat or the reverse dismissal is a no-op. Audited on :id's record as
// duplicate_dismissed (only when the pair is new).
func dismissDuplicate(c *fiber.Ctx, db *gorm.DB, selfKind models.DuplicateKind) error {
	label := duplicateKindLabel(selfKind)
	self := duplicateModelFor(selfKind)
	if err := utils.FindByID(c, db, self, label+" not found"); err != nil {
		return nil
	}
	selfID := duplicateRecordID(self)

	var form dismissDuplicateForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	fields := map[string][]string{}
	if !models.IsValidDuplicateKind(form.Kind) {
		fields["kind"] = []string{"invalid"}
	}
	if form.ID == 0 {
		fields["id"] = []string{"required"}
	}
	if len(fields) > 0 {
		return utils.ValidationError(c, "kind must be lead, contact or prospect and id is required", fields)
	}
	if form.Kind == selfKind && form.ID == selfID {
		return utils.ValidationError(c, "A record can't be dismissed as a duplicate of itself", map[string][]string{"id": {"self"}})
	}
	other := duplicateModelFor(form.Kind)
	if err := db.Select("id").First(other, form.ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return utils.NotFound(c, duplicateKindLabel(form.Kind)+" not found")
		}
		return utils.Internal(c, "Failed to dismiss duplicate")
	}

	aType, aID, bType, bID := models.NormalizeDuplicatePair(selfKind, selfID, form.Kind, form.ID)
	actorID := middleware.CurrentUserID(c)
	err := db.Transaction(func(tx *gorm.DB) error {
		row := models.DuplicateDismissal{AType: aType, AID: aID, BType: bType, BID: bID, CreatedBy: actorID}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		return utils.WriteAuditLog(tx, string(selfKind), selfID, "duplicate_dismissed", nil,
			models.JSONMap{"kind": string(form.Kind), "id": form.ID}, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to dismiss duplicate")
	}
	return utils.OK(c, fiber.Map{"dismissed": true})
}

func duplicateRecordID(record interface{}) uint {
	switch r := record.(type) {
	case *models.Lead:
		return r.ID
	case *models.Contact:
		return r.ID
	case *models.Prospect:
		return r.ID
	}
	return 0
}

// DismissDuplicate godoc
// @Summary Mark a record as not a duplicate of this lead (Sales pipeline roles)
// @Description Records "Not a duplicate" between this Lead and the body's record ({kind: lead|contact|prospect, id}). Neither then appears in the other's possible-duplicates list. Stored once per pair, so a repeat (or the same dismissal from the other record) is fine. Writes a lead/duplicate_dismissed audit row the first time.
// @Tags leads
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Lead ID"
// @Param body body dismissDuplicateForm true "The other record"
// @Success 200 {object} map[string]interface{} "{ data: { dismissed: true } }"
// @Failure 400 {object} map[string]interface{} "Invalid body"
// @Failure 404 {object} map[string]interface{} "Lead or the other record not found"
// @Failure 422 {object} map[string]interface{} "fields.kind invalid, fields.id required, or fields.id self"
// @Router /leads/{id}/duplicates/dismiss [post]
func (h *LeadHandler) DismissDuplicate(c *fiber.Ctx) error {
	return dismissDuplicate(c, h.DB, models.DuplicateKindLead)
}

// DismissDuplicate godoc
// @Summary Mark a record as not a duplicate of this contact (Sales pipeline roles)
// @Description Same as POST /leads/{id}/duplicates/dismiss, for a Contact. Writes a contact/duplicate_dismissed audit row the first time.
// @Tags contacts
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Contact ID"
// @Param body body dismissDuplicateForm true "The other record"
// @Success 200 {object} map[string]interface{} "{ data: { dismissed: true } }"
// @Failure 400 {object} map[string]interface{} "Invalid body"
// @Failure 404 {object} map[string]interface{} "Contact or the other record not found"
// @Failure 422 {object} map[string]interface{} "fields.kind invalid, fields.id required, or fields.id self"
// @Router /contacts/{id}/duplicates/dismiss [post]
func (h *ContactHandler) DismissDuplicate(c *fiber.Ctx) error {
	return dismissDuplicate(c, h.DB, models.DuplicateKindContact)
}

// DismissDuplicate godoc
// @Summary Mark a record as not a duplicate of this potential customer (Sales pipeline roles)
// @Description Same as POST /leads/{id}/duplicates/dismiss, for a Prospect. Writes a prospect/duplicate_dismissed audit row the first time.
// @Tags prospects
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Prospect ID"
// @Param body body dismissDuplicateForm true "The other record"
// @Success 200 {object} map[string]interface{} "{ data: { dismissed: true } }"
// @Failure 400 {object} map[string]interface{} "Invalid body"
// @Failure 404 {object} map[string]interface{} "Prospect or the other record not found"
// @Failure 422 {object} map[string]interface{} "fields.kind invalid, fields.id required, or fields.id self"
// @Router /prospects/{id}/duplicates/dismiss [post]
func (h *ProspectHandler) DismissDuplicate(c *fiber.Ctx) error {
	return dismissDuplicate(c, h.DB, models.DuplicateKindProspect)
}

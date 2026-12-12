package handlers

import (
	"slices"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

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

// leadDuplicateLead / leadDuplicateContact are the rows of
// GET /leads/:id/duplicates. matched is ["email"], ["phone"] or both.
type leadDuplicateLead struct {
	ID              uint              `json:"id"`
	Name            string            `json:"name"`
	Email           string            `json:"email"`
	Phone           string            `json:"phone"`
	Status          models.LeadStatus `json:"status"`
	ConvertedDealID *uint             `json:"converted_deal_id"`
	Matched         []string          `json:"matched"`
}

type leadDuplicateContact struct {
	ID        uint     `json:"id"`
	Name      string   `json:"name"`
	CompanyID uint     `json:"company_id"`
	Email     string   `json:"email"`
	Phone     string   `json:"phone"`
	Matched   []string `json:"matched"`
}

type leadDuplicates struct {
	Leads    []leadDuplicateLead    `json:"leads"`
	Contacts []leadDuplicateContact `json:"contacts"`
}

// Duplicates godoc
// @Summary Possible duplicates of a lead (Sales pipeline roles)
// @Description Other non-deleted Leads and Contacts with the same email (trimmed, case-insensitive) or phone (digits only, +66 read as 0) as this Lead — the same matching as the duplicate 409 on create. At most 10 of each, ordered by id; both lists are always arrays. The Lead itself is left out, and so are Contacts at the Lead's own Company and the Contact on the Deal a converted Lead became (those are this person: Potential Customer conversion creates that Contact with the Lead). A Lead with no email and no phone has none.
// @Tags leads
// @Security BearerAuth
// @Produce json
// @Param id path int true "Lead ID"
// @Success 200 {object} handlers.leadDuplicates "leads (id, name, email, phone, status, converted_deal_id, matched) and contacts (id, name, company_id, email, phone, matched)"
// @Failure 404 {object} map[string]interface{} "Lead not found"
// @Router /leads/{id}/duplicates [get]
func (h *LeadHandler) Duplicates(c *fiber.Ctx) error {
	var lead models.Lead
	if err := utils.FindByID(c, h.DB, &lead, "Lead not found"); err != nil {
		return nil
	}
	out := leadDuplicates{Leads: []leadDuplicateLead{}, Contacts: []leadDuplicateContact{}}
	email, phone := utils.NormalizeEmail(lead.Email), utils.NormalizePhone(lead.Phone)
	if email == "" && phone == "" {
		return utils.OK(c, out)
	}

	var leads []models.Lead
	if err := whereSameEmailOrPhone(h.DB.Model(&models.Lead{}), email, phone).
		Where("id <> ?", lead.ID).Order("id").Limit(maxDuplicateIDs).Find(&leads).Error; err != nil {
		return utils.Internal(c, "Failed to check for duplicates")
	}
	for _, l := range leads {
		out.Leads = append(out.Leads, leadDuplicateLead{
			ID: l.ID, Name: l.Name, Email: l.Email, Phone: l.Phone, Status: l.Status,
			ConvertedDealID: l.ConvertedDealID,
			Matched:         duplicateMatchedFields(email, phone, l.Email, l.Phone),
		})
	}

	contactQuery := whereSameEmailOrPhone(h.DB.Model(&models.Contact{}), email, phone)
	if lead.CompanyID != nil {
		// A Contact at the Lead's own Company with the same email or phone is
		// this person, not a duplicate: Prospect→Lead Convert creates that
		// Contact together with the Lead, and Lead→Deal Convert reuses it.
		contactQuery = contactQuery.Where("company_id <> ?", *lead.CompanyID)
	}
	if lead.ConvertedDealID != nil {
		// The converted Deal's Contact is this person, not a duplicate.
		// Unscoped: the Deal may since have been soft-deleted.
		var deal models.Deal
		if err := h.DB.Unscoped().Select("id", "contact_id").First(&deal, *lead.ConvertedDealID).Error; err == nil && deal.ContactID != 0 {
			contactQuery = contactQuery.Where("id <> ?", deal.ContactID)
		}
	}
	var contacts []models.Contact
	if err := contactQuery.Order("id").Limit(maxDuplicateIDs).Find(&contacts).Error; err != nil {
		return utils.Internal(c, "Failed to check for duplicates")
	}
	for _, ct := range contacts {
		out.Contacts = append(out.Contacts, leadDuplicateContact{
			ID: ct.ID, Name: ct.Name, CompanyID: ct.CompanyID, Email: ct.Email, Phone: ct.Phone,
			Matched: duplicateMatchedFields(email, phone, ct.Email, ct.Phone),
		})
	}
	return utils.OK(c, out)
}

package handlers

import (
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// mappedImportRow is one spreadsheet row the client has already mapped onto
// Company/Contact fields (the generic CSV/XLSX import's column-mapping step,
// FR-CRM-014). Row is the file's own 1-based row number, echoed back in
// errors so they point at the user's spreadsheet.
type mappedImportRow struct {
	Row     int `json:"row"`
	Company struct {
		Name     string `json:"name"`
		Website  string `json:"website"`
		Industry string `json:"industry"`
		Address  string `json:"address"`
	} `json:"company"`
	// Contact is optional: nil (or all blank) imports the Company alone.
	Contact *struct {
		Name      string `json:"name"`
		Email     string `json:"email"`
		Phone     string `json:"phone"`
		RoleTitle string `json:"role_title"`
	} `json:"contact"`
}

type mappedImportRequest struct {
	Rows []mappedImportRow `json:"rows"`
}

type mappedImportCounts struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
}

// mappedImportError is one row's problem. Code is stable for the client to
// translate; Message is the English fallback.
type mappedImportError struct {
	Row     int    `json:"row"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// mappedImportResult: Skipped rows failed validation and wrote nothing;
// Failed rows had a write rolled back (the Company, or only the Contact when
// the Company itself saved).
type mappedImportResult struct {
	Companies mappedImportCounts  `json:"companies"`
	Contacts  mappedImportCounts  `json:"contacts"`
	Skipped   int                 `json:"skipped"`
	Failed    int                 `json:"failed"`
	Errors    []mappedImportError `json:"errors"`
}

func (r *mappedImportResult) addError(row int, code, message string) {
	r.Errors = append(r.Errors, mappedImportError{Row: row, Code: code, Message: message})
}

// Row error codes (also the frontend's i18n keys).
const (
	mappedErrNUL                 = "nul_character"
	mappedErrCompanyNameRequired = "company_name_required"
	mappedErrContactNameRequired = "contact_name_required"
	mappedErrInvalidWebsite      = "invalid_website"
	mappedErrInvalidEmail        = "invalid_email"
	mappedErrInvalidPhone        = "invalid_phone"
	mappedErrInvalidRoleTitle    = "invalid_role_title"
	mappedErrCompanySaveFailed   = "company_save_failed"
	mappedErrContactSaveFailed   = "contact_save_failed"
)

// validMappedRow is a row that passed validation, trimmed, with its contact
// part (hasContact) and the canonical job title.
type validMappedRow struct {
	company    companyImportRow
	hasContact bool
	contact    contactImportRow
}

// activeJobTitles maps each active job title, lowercased, to its stored
// spelling: a Contact's role_title must be one (validateContactForm), or the
// imported Contact couldn't be saved from the edit form later.
func activeJobTitles(db *gorm.DB) (map[string]string, error) {
	var names []string
	if err := db.Model(&models.JobTitleOption{}).Where("is_active = ?", true).Pluck("name", &names).Error; err != nil {
		return nil, err
	}
	titles := make(map[string]string, len(names))
	for _, n := range names {
		titles[strings.ToLower(strings.TrimSpace(n))] = n
	}
	return titles, nil
}

// validateMappedRow applies the same field rules as the Company/Contact
// forms that matter for an import, returning an error code ("" when valid).
func validateMappedRow(raw mappedImportRow, rowNum int, jobTitles map[string]string) (validMappedRow, string, string) {
	pr := validMappedRow{company: companyImportRow{
		rowNum:   rowNum,
		name:     strings.TrimSpace(raw.Company.Name),
		web:      strings.TrimSpace(raw.Company.Website),
		industry: strings.TrimSpace(raw.Company.Industry),
		address:  strings.TrimSpace(raw.Company.Address),
	}}
	cells := []string{pr.company.name, pr.company.web, pr.company.industry, pr.company.address}
	if raw.Contact != nil {
		pr.contact = contactImportRow{
			rowNum:    rowNum,
			name:      strings.TrimSpace(raw.Contact.Name),
			email:     strings.TrimSpace(raw.Contact.Email),
			phone:     strings.TrimSpace(raw.Contact.Phone),
			roleTitle: strings.TrimSpace(raw.Contact.RoleTitle),
		}
		cells = append(cells, pr.contact.name, pr.contact.email, pr.contact.phone, pr.contact.roleTitle)
		pr.hasContact = pr.contact.name != "" || pr.contact.email != "" || pr.contact.phone != "" || pr.contact.roleTitle != ""
	}
	if hasNUL(cells) {
		return pr, mappedErrNUL, "row contains a NUL character"
	}
	if pr.company.name == "" {
		return pr, mappedErrCompanyNameRequired, "company name is required"
	}
	if pr.company.web != "" && !utils.IsValidWebsiteDomain(utils.ExtractDomain(pr.company.web)) {
		return pr, mappedErrInvalidWebsite, "website is not a valid domain/URL"
	}
	if !pr.hasContact {
		return pr, "", ""
	}
	// A contact's details without a name would be dropped silently.
	if pr.contact.name == "" {
		return pr, mappedErrContactNameRequired, "contact name is required when other contact fields are filled in"
	}
	if !utils.IsValidEmail(pr.contact.email) {
		return pr, mappedErrInvalidEmail, "email is not a valid email address"
	}
	if !utils.IsValidPhone(pr.contact.phone) {
		return pr, mappedErrInvalidPhone, "phone is not a valid phone number"
	}
	if pr.contact.roleTitle != "" {
		title, ok := jobTitles[strings.ToLower(pr.contact.roleTitle)]
		if !ok {
			return pr, mappedErrInvalidRoleTitle, "role_title is not a valid active job title"
		}
		pr.contact.roleTitle = title
	}
	return pr, "", ""
}

// ImportMappedRows godoc
// @Summary Bulk-import companies (each with an optional contact) from mapped rows
// @Description The generic CSV/XLSX import (FR-CRM-014): the client parses any file, maps its columns onto these fields and sends the rows as JSON (at most 5000). Each row needs company.name; contact is optional, but needs a name when any contact field is filled. Validation (website domain, email, phone, active job title — matched case-insensitively) skips a row without writing it. Companies dedupe exactly like POST /companies/import (website domain, else name when either side has no website; a match keeps its name and only non-empty cells overwrite), contacts like POST /contacts/import (normalized email within the row's Company; name always, phone/role_title when non-empty). One transaction, a savepoint per write: a row whose save fails is reported and the rest are imported. New industries are added to the industry options, as the Company form does.
// @Tags companies
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body mappedImportRequest true "rows: { row, company: { name, website, industry, address }, contact?: { name, email, phone, role_title } }[]"
// @Success 200 {object} mappedImportResult "per-entity created/updated, skipped/failed row counts and a per-row error list (row, code, message)"
// @Failure 400 {object} map[string]interface{} "Body isn't JSON, or more than 5000 rows"
// @Failure 422 {object} map[string]interface{} "No rows"
// @Router /companies/import/rows [post]
func (h *ImportHandler) ImportMappedRows(c *fiber.Ctx) error {
	var req mappedImportRequest
	if err := c.BodyParser(&req); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if len(req.Rows) == 0 {
		return utils.ValidationError(c, "rows is required", map[string][]string{"rows": {"required"}})
	}
	if len(req.Rows) > maxImportRows {
		return utils.BadRequest(c, errImportTooManyRows.Error())
	}

	jobTitles, err := activeJobTitles(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to import companies")
	}

	result := mappedImportResult{Errors: []mappedImportError{}}
	valid := make([]validMappedRow, 0, len(req.Rows))
	industries := map[string]bool{}
	for i, raw := range req.Rows {
		rowNum := raw.Row
		if rowNum <= 0 {
			rowNum = importRowNum(i)
		}
		pr, code, msg := validateMappedRow(raw, rowNum, jobTitles)
		if code != "" {
			result.Skipped++
			result.addError(rowNum, code, msg)
			continue
		}
		valid = append(valid, pr)
		if pr.company.industry != "" {
			industries[pr.company.industry] = true
		}
	}
	// Outside the import transaction, like the Company form: an industry
	// option is harmless to keep even if the import then fails.
	for industry := range industries {
		if err := utils.EnsureActiveIndustry(h.DB, industry); err != nil {
			return utils.Internal(c, "Failed to save industry option")
		}
	}

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		names := make([]string, len(valid))
		websites := make([]string, len(valid))
		for i, pr := range valid {
			names[i], websites[i] = pr.company.name, pr.company.web
		}
		idx, err := newCompanyIndex(tx, names, websites)
		if err != nil {
			return err
		}

		// Companies first, in file order, so a contact row can name a
		// Company a later row creates; then the contacts, matched against
		// the Companies now known (loadImportContacts, as ImportContacts).
		contacts := make([]contactImportRow, 0, len(valid))
		companySet := map[uint]bool{}
		companyIDs := make([]uint, 0)
		for _, pr := range valid {
			company, created, failMsg, err := saveImportCompany(tx, idx, pr.company)
			if err != nil {
				return err
			}
			if failMsg != "" {
				result.Failed++
				result.addError(pr.company.rowNum, mappedErrCompanySaveFailed, "company "+failMsg)
				continue
			}
			if created {
				result.Companies.Created++
			} else {
				result.Companies.Updated++
			}
			if !pr.hasContact {
				continue
			}
			ct := pr.contact
			ct.companyID = company.ID
			contacts = append(contacts, ct)
			if !companySet[company.ID] {
				companySet[company.ID] = true
				companyIDs = append(companyIDs, company.ID)
			}
		}

		byKey, err := loadImportContacts(tx, contacts, companyIDs)
		if err != nil {
			return err
		}
		for _, ct := range contacts {
			created, failMsg, err := saveImportContact(tx, byKey, ct)
			if err != nil {
				return err
			}
			switch {
			case failMsg != "":
				result.Failed++
				result.addError(ct.rowNum, mappedErrContactSaveFailed, "contact "+failMsg)
			case created:
				result.Contacts.Created++
			default:
				result.Contacts.Updated++
			}
		}
		return nil
	})
	if err != nil {
		return utils.Internal(c, "Failed to import companies")
	}
	sort.SliceStable(result.Errors, func(i, j int) bool { return result.Errors[i].Row < result.Errors[j].Row })
	return utils.OK(c, result)
}

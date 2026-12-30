package handlers

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// AdCampaignHandler: paid ad campaigns (Facebook/Google/...) and their
// monthly spend, for ad attribution and GET /reports/ad-performance. The CRM
// never calls the ad platforms: campaigns are entered by hand and spend is
// typed in or imported from the platform's export.
type AdCampaignHandler struct {
	DB *gorm.DB
}

func NewAdCampaignHandler(db *gorm.DB) *AdCampaignHandler {
	return &AdCampaignHandler{DB: db}
}

// maxAdSpendImportRows bounds POST /ad-campaigns/spend/import.
const maxAdSpendImportRows = 5000

var adSpendMonthRe = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])$`)

// withTotalSpend fills TotalSpend on each campaign from its AdSpend rows.
func (h *AdCampaignHandler) withTotalSpend(campaigns []models.AdCampaign) error {
	if len(campaigns) == 0 {
		return nil
	}
	ids := make([]uint, len(campaigns))
	for i, c := range campaigns {
		ids[i] = c.ID
	}
	var sums []struct {
		AdCampaignID uint
		Total        float64
	}
	if err := h.DB.Model(&models.AdSpend{}).Select("ad_campaign_id, COALESCE(SUM(amount), 0) AS total").
		Where("ad_campaign_id IN ?", ids).Group("ad_campaign_id").Scan(&sums).Error; err != nil {
		return err
	}
	byID := make(map[uint]float64, len(sums))
	for _, s := range sums {
		byID[s.AdCampaignID] = utils.RoundSatang(s.Total)
	}
	for i := range campaigns {
		campaigns[i].TotalSpend = byID[campaigns[i].ID]
	}
	return nil
}

// detail loads the campaign's spend rows (newest month first) and total.
func (h *AdCampaignHandler) detail(campaign *models.AdCampaign) error {
	spend := []models.AdSpend{}
	if err := h.DB.Where("ad_campaign_id = ?", campaign.ID).Order("month DESC").Find(&spend).Error; err != nil {
		return err
	}
	total := 0.0
	for _, s := range spend {
		total += s.Amount
	}
	campaign.Spend = spend
	campaign.TotalSpend = utils.RoundSatang(total)
	return nil
}

// List godoc
// @Summary List ad campaigns (Admin/Sales Rep/Sales Manager/Marketing)
// @Description Every live ad campaign, unpaginated: active first, then newest start_date, then newest created. Each row carries total_spend (sum of its monthly spend). Filters: platform, status, search (name or utm_campaign, case-insensitive).
// @Tags ad-campaigns
// @Security BearerAuth
// @Produce json
// @Param platform query string false "facebook, google, tiktok, line, linkedin or other"
// @Param status query string false "active or ended"
// @Param search query string false "Search name / utm_campaign"
// @Success 200 {array} models.AdCampaign
// @Router /ad-campaigns [get]
func (h *AdCampaignHandler) List(c *fiber.Ctx) error {
	query := h.DB.Model(&models.AdCampaign{})
	if v := c.Query("platform"); v != "" {
		query = query.Where("platform = ?", v)
	}
	if v := c.Query("status"); v != "" {
		query = query.Where("status = ?", v)
	}
	if v := strings.TrimSpace(c.Query("search")); v != "" {
		like := utils.LikePattern(v)
		query = query.Where("(name ILIKE ? ESCAPE '\\' OR utm_campaign ILIKE ? ESCAPE '\\')", like, like)
	}
	campaigns := []models.AdCampaign{}
	err := query.Order(clause.Expr{SQL: "CASE WHEN status = ? THEN 0 ELSE 1 END", Vars: []interface{}{models.AdCampaignStatusActive}}).
		Order("start_date DESC NULLS LAST").Order("created_at DESC").Order("id DESC").
		Find(&campaigns).Error
	if err != nil {
		return utils.Internal(c, "Failed to list ad campaigns")
	}
	if err := h.withTotalSpend(campaigns); err != nil {
		return utils.Internal(c, "Failed to list ad campaigns")
	}
	return utils.OK(c, campaigns)
}

// Get godoc
// @Summary Get an ad campaign with its monthly spend (Admin/Sales Rep/Sales Manager/Marketing)
// @Description The campaign plus spend (its AdSpend rows, newest month first) and total_spend.
// @Tags ad-campaigns
// @Security BearerAuth
// @Produce json
// @Param id path int true "Ad campaign ID"
// @Success 200 {object} models.AdCampaign
// @Failure 404 {object} map[string]interface{} "Ad campaign not found"
// @Router /ad-campaigns/{id} [get]
func (h *AdCampaignHandler) Get(c *fiber.Ctx) error {
	var campaign models.AdCampaign
	if err := utils.FindByID(c, h.DB, &campaign, "Ad campaign not found"); err != nil {
		return nil
	}
	if err := h.detail(&campaign); err != nil {
		return utils.Internal(c, "Failed to load ad campaign")
	}
	return utils.OK(c, campaign)
}

type adCampaignForm struct {
	Name        string                  `json:"name"`
	Platform    models.AdPlatform       `json:"platform"`
	UTMCampaign string                  `json:"utm_campaign"`
	StartDate   *string                 `json:"start_date"`
	EndDate     *string                 `json:"end_date"`
	Budget      *float64                `json:"budget"`
	Status      models.AdCampaignStatus `json:"status"`
	Notes       string                  `json:"notes"`
}

// parseAdCampaignDate reads an optional date ('YYYY-MM-DD' or RFC 3339) as a
// 'YYYY-MM-DD' string; nil/"" is nil. ok=false after writing the 422.
func parseAdCampaignDate(c *fiber.Ctx, field string, v *string) (*string, bool) {
	if v == nil || strings.TrimSpace(*v) == "" {
		return nil, true
	}
	d, err := calendar.Parse(strings.TrimSpace(*v))
	if err != nil {
		_ = utils.ValidationError(c, field+" is invalid", map[string][]string{field: {"must be a valid YYYY-MM-DD date"}})
		return nil, false
	}
	s := d.Format("2006-01-02")
	return &s, true
}

// validateAdCampaignForm checks the body and copies it onto campaign. selfID
// is the campaign's own id on update (0 on create), for the utm_campaign
// uniqueness check. Returns false once a response has been written.
func (h *AdCampaignHandler) validateAdCampaignForm(c *fiber.Ctx, form adCampaignForm, selfID uint, campaign *models.AdCampaign) bool {
	name := strings.TrimSpace(form.Name)
	if name == "" {
		_ = utils.ValidationError(c, "name is required", map[string][]string{"name": {"required"}})
		return false
	}
	if utf8.RuneCountInString(name) > 255 {
		_ = utils.ValidationError(c, "name is at most 255 characters", map[string][]string{"name": {"too_long"}})
		return false
	}
	if !models.IsValidAdPlatform(form.Platform) {
		_ = utils.ValidationError(c, "platform is invalid", map[string][]string{"platform": {"invalid"}})
		return false
	}
	utm := strings.TrimSpace(form.UTMCampaign)
	if utf8.RuneCountInString(utm) > 255 {
		_ = utils.ValidationError(c, "utm_campaign is at most 255 characters", map[string][]string{"utm_campaign": {"too_long"}})
		return false
	}
	start, ok := parseAdCampaignDate(c, "start_date", form.StartDate)
	if !ok {
		return false
	}
	end, ok := parseAdCampaignDate(c, "end_date", form.EndDate)
	if !ok {
		return false
	}
	if start != nil && end != nil && *end < *start {
		_ = utils.ValidationError(c, "end_date is before start_date", map[string][]string{"end_date": {"must not be before start_date"}})
		return false
	}
	var budget *float64
	if form.Budget != nil {
		if *form.Budget < 0 || math.IsNaN(*form.Budget) || math.IsInf(*form.Budget, 0) {
			_ = utils.ValidationError(c, "budget must not be negative", map[string][]string{"budget": {"must not be negative"}})
			return false
		}
		b := utils.RoundSatang(*form.Budget)
		budget = &b
	}
	status := form.Status
	if status == "" {
		status = campaign.Status
		if status == "" {
			status = models.AdCampaignStatusActive
		}
	}
	if !models.IsValidAdCampaignStatus(status) {
		_ = utils.ValidationError(c, "status must be active or ended", map[string][]string{"status": {"invalid"}})
		return false
	}
	if utm != "" {
		var clash []uint
		if err := h.DB.Model(&models.AdCampaign{}).Where("LOWER(TRIM(utm_campaign)) = LOWER(?) AND id <> ?", utm, selfID).
			Limit(1).Pluck("id", &clash).Error; err != nil {
			_ = utils.Internal(c, "Failed to check utm_campaign")
			return false
		}
		if len(clash) > 0 {
			_ = utils.DuplicateConflict(c, "Another ad campaign already uses this utm_campaign",
				map[string][]string{"utm_campaign": {"duplicate"}}, clash)
			return false
		}
	}
	campaign.Name, campaign.Platform, campaign.UTMCampaign = name, form.Platform, utm
	campaign.StartDate, campaign.EndDate, campaign.Budget = start, end, budget
	campaign.Status, campaign.Notes = status, strings.TrimSpace(form.Notes)
	return true
}

// adCampaignAudit is the audited snapshot of a campaign's own fields.
func adCampaignAudit(a *models.AdCampaign) models.JSONMap {
	return models.JSONMap{
		"name": a.Name, "platform": a.Platform, "utm_campaign": a.UTMCampaign,
		"start_date": a.StartDate, "end_date": a.EndDate, "budget": a.Budget,
		"status": a.Status, "notes": a.Notes,
	}
}

// Create godoc
// @Summary Create an ad campaign (Admin/Sales Manager/Marketing)
// @Description name (required, ≤255), platform (facebook/google/tiktok/line/linkedin/other), utm_campaign (optional, ≤255, unique case-insensitively among live campaigns: 409 with fields.utm_campaign ["duplicate"] and duplicate_of), start_date/end_date (YYYY-MM-DD; end_date before start_date is 422), budget (≥0, satang-rounded), status (active (default) or ended), notes. Audited (ad_campaign/created).
// @Tags ad-campaigns
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body adCampaignForm true "Ad campaign fields"
// @Success 201 {object} models.AdCampaign
// @Failure 409 {object} map[string]interface{} "utm_campaign already used by another campaign"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /ad-campaigns [post]
func (h *AdCampaignHandler) Create(c *fiber.Ctx) error {
	var form adCampaignForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	var campaign models.AdCampaign
	if !h.validateAdCampaignForm(c, form, 0, &campaign) {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	campaign.CreatedBy = &actorID
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&campaign).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, "ad_campaign", campaign.ID, "created", nil, adCampaignAudit(&campaign), actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to create ad campaign")
	}
	campaign.Spend = []models.AdSpend{}
	return utils.Created(c, campaign)
}

// Update godoc
// @Summary Update an ad campaign (Admin/Sales Manager/Marketing)
// @Description Full update with Create's body and rules (an omitted status keeps the stored one). Records attributed to the campaign keep their link. Audited (ad_campaign/updated).
// @Tags ad-campaigns
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Ad campaign ID"
// @Param body body adCampaignForm true "Ad campaign fields"
// @Success 200 {object} models.AdCampaign
// @Failure 404 {object} map[string]interface{} "Ad campaign not found"
// @Failure 409 {object} map[string]interface{} "utm_campaign already used by another campaign"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /ad-campaigns/{id} [put]
func (h *AdCampaignHandler) Update(c *fiber.Ctx) error {
	var campaign models.AdCampaign
	if err := utils.FindByID(c, h.DB, &campaign, "Ad campaign not found"); err != nil {
		return nil
	}
	var form adCampaignForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	before := adCampaignAudit(&campaign)
	if !h.validateAdCampaignForm(c, form, campaign.ID, &campaign) {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	campaign.UpdatedBy = &actorID
	err := utils.SaveWithAudit(h.DB, func(tx *gorm.DB) error {
		return tx.Save(&campaign).Error
	}, true, "ad_campaign", campaign.ID, "updated", before, adCampaignAudit(&campaign), actorID)
	if err != nil {
		return utils.Internal(c, "Failed to update ad campaign")
	}
	if err := h.detail(&campaign); err != nil {
		return utils.Internal(c, "Failed to load ad campaign")
	}
	return utils.OK(c, campaign)
}

// Delete godoc
// @Summary Delete an ad campaign (Admin/Sales Manager/Marketing)
// @Description Soft delete. Prospects/Leads/Deals keep their ad_campaign_id; the campaign leaves the list, pickers and the ad performance report. Audited (ad_campaign/deleted).
// @Tags ad-campaigns
// @Security BearerAuth
// @Param id path int true "Ad campaign ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Ad campaign not found"
// @Router /ad-campaigns/{id} [delete]
func (h *AdCampaignHandler) Delete(c *fiber.Ctx) error {
	var campaign models.AdCampaign
	if err := utils.FindByID(c, h.DB, &campaign, "Ad campaign not found"); err != nil {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := utils.GenericSoftDelete(tx, &campaign, actorID); err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, "ad_campaign", campaign.ID, "deleted", adCampaignAudit(&campaign), nil, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to delete ad campaign")
	}
	return utils.NoContent(c)
}

type adSpendForm struct {
	Month  string   `json:"month"`
	Amount *float64 `json:"amount"`
	// Delivery, optional: omitted keeps the stored number, null clears it.
	Impressions *int64 `json:"impressions"`
	Reach       *int64 `json:"reach"`
	Clicks      *int64 `json:"clicks"`
}

// adDelivery holds a month's delivery columns to write: a missing key keeps
// the stored number, a nil value clears it.
type adDelivery map[string]*int64

// upsertSpend sets (campaign, month)'s amount and delivery, inserting the
// row if needed.
func upsertSpend(tx *gorm.DB, campaignID uint, month string, amount float64, delivery adDelivery) error {
	row := models.AdSpend{
		AdCampaignID: campaignID, Month: month, Amount: amount,
		Impressions: delivery["impressions"], Reach: delivery["reach"], Clicks: delivery["clicks"],
	}
	set := map[string]interface{}{"amount": amount, "updated_at": time.Now()}
	for column, v := range delivery {
		set[column] = v
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "ad_campaign_id"}, {Name: "month"}},
		DoUpdates: clause.Assignments(set),
	}).Create(&row).Error
}

// UpsertSpend godoc
// @Summary Set an ad campaign's spend for a month (Admin/Sales Manager/Marketing)
// @Description Body {month: 'YYYY-MM', amount: number ≥ 0 (satang-rounded), impressions?, reach?, clicks?: whole numbers ≥ 0 or null}. Sets that month's amount (creates or replaces it); an omitted delivery number keeps the stored one, null clears it. Returns the campaign with spend and total_spend. Audited (ad_campaign/spend_updated).
// @Tags ad-campaigns
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Ad campaign ID"
// @Param body body adSpendForm true "Month and amount"
// @Success 200 {object} models.AdCampaign
// @Failure 404 {object} map[string]interface{} "Ad campaign not found"
// @Failure 422 {object} map[string]interface{} "month not YYYY-MM, or amount missing/negative"
// @Router /ad-campaigns/{id}/spend [put]
func (h *AdCampaignHandler) UpsertSpend(c *fiber.Ctx) error {
	var campaign models.AdCampaign
	if err := utils.FindByID(c, h.DB, &campaign, "Ad campaign not found"); err != nil {
		return nil
	}
	var form adSpendForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	month := strings.TrimSpace(form.Month)
	if !adSpendMonthRe.MatchString(month) {
		return utils.ValidationError(c, "month must be YYYY-MM", map[string][]string{"month": {"invalid"}})
	}
	if form.Amount == nil {
		return utils.ValidationError(c, "amount is required", map[string][]string{"amount": {"required"}})
	}
	if *form.Amount < 0 || math.IsNaN(*form.Amount) || math.IsInf(*form.Amount, 0) {
		return utils.ValidationError(c, "amount must not be negative", map[string][]string{"amount": {"must not be negative"}})
	}
	keys, _ := bodyKeys(c)
	delivery := adDelivery{}
	for name, v := range map[string]*int64{"impressions": form.Impressions, "reach": form.Reach, "clicks": form.Clicks} {
		if !keys.has(name) {
			continue
		}
		if v != nil && *v < 0 {
			return utils.ValidationError(c, name+" must not be negative", map[string][]string{name: {"must not be negative"}})
		}
		delivery[name] = v
	}
	amount := utils.RoundSatang(*form.Amount)
	actorID := middleware.CurrentUserID(c)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		var prev []float64
		if err := tx.Model(&models.AdSpend{}).Where("ad_campaign_id = ? AND month = ?", campaign.ID, month).Pluck("amount", &prev).Error; err != nil {
			return err
		}
		if err := upsertSpend(tx, campaign.ID, month, amount, delivery); err != nil {
			return err
		}
		var before models.JSONMap
		if len(prev) > 0 {
			before = models.JSONMap{"month": month, "amount": prev[0]}
		}
		return utils.WriteAuditLog(tx, "ad_campaign", campaign.ID, "spend_updated", before, models.JSONMap{"month": month, "amount": amount}, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to save ad spend")
	}
	if err := h.detail(&campaign); err != nil {
		return utils.Internal(c, "Failed to load ad campaign")
	}
	return utils.OK(c, campaign)
}

// DeleteSpend godoc
// @Summary Remove an ad campaign's spend for a month (Admin/Sales Manager/Marketing)
// @Description Deletes that month's row (no row is fine). Audited (ad_campaign/spend_deleted) when a row existed.
// @Tags ad-campaigns
// @Security BearerAuth
// @Param id path int true "Ad campaign ID"
// @Param month path string true "YYYY-MM"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Ad campaign not found"
// @Failure 422 {object} map[string]interface{} "month not YYYY-MM"
// @Router /ad-campaigns/{id}/spend/{month} [delete]
func (h *AdCampaignHandler) DeleteSpend(c *fiber.Ctx) error {
	var campaign models.AdCampaign
	if err := utils.FindByID(c, h.DB, &campaign, "Ad campaign not found"); err != nil {
		return nil
	}
	month := c.Params("month")
	if !adSpendMonthRe.MatchString(month) {
		return utils.ValidationError(c, "month must be YYYY-MM", map[string][]string{"month": {"invalid"}})
	}
	actorID := middleware.CurrentUserID(c)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		var prev []models.AdSpend
		if err := tx.Clauses(clause.Returning{}).Where("ad_campaign_id = ? AND month = ?", campaign.ID, month).Delete(&prev).Error; err != nil {
			return err
		}
		if len(prev) == 0 {
			return nil
		}
		return utils.WriteAuditLog(tx, "ad_campaign", campaign.ID, "spend_deleted", models.JSONMap{"month": month, "amount": prev[0].Amount}, nil, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to delete ad spend")
	}
	return utils.NoContent(c)
}

type adSpendImportRow struct {
	Campaign json.RawMessage `json:"campaign"`
	Date     json.RawMessage `json:"date"`
	Amount   json.RawMessage `json:"amount"`
	// Delivery, optional; an empty cell counts as not given.
	Impressions json.RawMessage `json:"impressions"`
	Reach       json.RawMessage `json:"reach"`
	Clicks      json.RawMessage `json:"clicks"`
}

type adSpendImportForm struct {
	Rows []adSpendImportRow `json:"rows"`
}

type adSpendImportSkip struct {
	Row    int    `json:"row"`
	Reason string `json:"reason"`
}

type adSpendImportResult struct {
	MonthsUpdated int                 `json:"months_updated"`
	RowsUsed      int                 `json:"rows_used"`
	Skipped       []adSpendImportSkip `json:"skipped"`
}

// rawString reads a JSON string (or a bare number) as trimmed text.
func rawString(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err == nil {
		return n.String()
	}
	return ""
}

// importSpendMonth reads an import row's date: 'YYYY-MM', 'YYYY-MM-DD' or an
// ISO datetime (its own offset's date), as 'YYYY-MM'.
func importSpendMonth(s string) (string, bool) {
	if adSpendMonthRe.MatchString(s) {
		return s, true
	}
	if d, err := calendar.Parse(s); err == nil {
		return d.Format("2006-01"), true
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04:05.000", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01"), true
		}
	}
	return "", false
}

// importSpendAmount reads an import row's amount: a JSON number, or a
// numeric string (thousands separators allowed). Negative is invalid.
func importSpendAmount(raw json.RawMessage) (float64, bool) {
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return 0, false
		}
		s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
		if s == "" {
			return 0, false
		}
		if v, err = strconv.ParseFloat(s, 64); err != nil {
			return 0, false
		}
	}
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// ImportSpend godoc
// @Summary Import ad spend from a platform export (Admin/Sales Manager/Marketing)
// @Description Body {rows: [{campaign, date, amount, impressions?, reach?, clicks?}]} (1 to 5000 rows). campaign matches a live ad campaign by utm_campaign, then by name (case-insensitive, trimmed; a name shared by several campaigns matches none). date is YYYY-MM, YYYY-MM-DD or an ISO datetime → its month. amount is a number ≥ 0. Valid rows are summed per (campaign, month) and each sum replaces that month's amount, so re-importing the same export is idempotent. impressions/reach/clicks are summed the same way when any of the month's rows carries one, and otherwise keep the stored number (daily reach adds up to more than the month's real reach, since people see an ad on several days). All in one transaction. Returns months_updated, rows_used and skipped [{row (1-based), reason: unknown_campaign | invalid_date | invalid_amount | invalid_number}].
// @Tags ad-campaigns
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body adSpendImportForm true "Rows to import"
// @Success 200 {object} handlers.adSpendImportResult
// @Failure 422 {object} map[string]interface{} "rows missing or more than 5000"
// @Router /ad-campaigns/spend/import [post]
func (h *AdCampaignHandler) ImportSpend(c *fiber.Ctx) error {
	var form adSpendImportForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if len(form.Rows) == 0 {
		return utils.ValidationError(c, "rows is required", map[string][]string{"rows": {"required"}})
	}
	if len(form.Rows) > maxAdSpendImportRows {
		return utils.ValidationError(c, "at most 5000 rows per import", map[string][]string{"rows": {"too_many"}})
	}

	var campaigns []models.AdCampaign
	if err := h.DB.Select("id", "name", "utm_campaign").Find(&campaigns).Error; err != nil {
		return utils.Internal(c, "Failed to import ad spend")
	}
	byUTM := map[string]uint{}
	byName := map[string]uint{}
	ambiguousName := map[string]bool{}
	for _, cmp := range campaigns {
		if k := strings.ToLower(strings.TrimSpace(cmp.UTMCampaign)); k != "" {
			byUTM[k] = cmp.ID
		}
		k := strings.ToLower(strings.TrimSpace(cmp.Name))
		if _, dup := byName[k]; dup {
			ambiguousName[k] = true
		}
		byName[k] = cmp.ID
	}

	type key struct {
		campaignID uint
		month      string
	}
	sums := map[key]float64{}
	delivered := map[key]adDelivery{}
	result := adSpendImportResult{Skipped: []adSpendImportSkip{}}
	for i, row := range form.Rows {
		name := strings.ToLower(rawString(row.Campaign))
		id, ok := byUTM[name]
		if !ok && name != "" && !ambiguousName[name] {
			id, ok = byName[name]
		}
		if !ok {
			result.Skipped = append(result.Skipped, adSpendImportSkip{Row: i + 1, Reason: "unknown_campaign"})
			continue
		}
		month, ok := importSpendMonth(rawString(row.Date))
		if !ok {
			result.Skipped = append(result.Skipped, adSpendImportSkip{Row: i + 1, Reason: "invalid_date"})
			continue
		}
		amount, ok := importSpendAmount(row.Amount)
		if !ok {
			result.Skipped = append(result.Skipped, adSpendImportSkip{Row: i + 1, Reason: "invalid_amount"})
			continue
		}
		k := key{id, month}
		cells := map[string]json.RawMessage{"impressions": row.Impressions, "reach": row.Reach, "clicks": row.Clicks}
		counts := map[string]int64{}
		bad := false
		for name, raw := range cells {
			if rawString(raw) == "" {
				continue
			}
			v, ok := importSpendAmount(raw)
			if !ok {
				bad = true
				break
			}
			counts[name] = int64(math.Round(v))
		}
		if bad {
			result.Skipped = append(result.Skipped, adSpendImportSkip{Row: i + 1, Reason: "invalid_number"})
			continue
		}
		if delivered[k] == nil {
			delivered[k] = adDelivery{}
		}
		for name, n := range counts {
			if delivered[k][name] == nil {
				delivered[k][name] = new(int64)
			}
			*delivered[k][name] += n
		}
		sums[k] += amount
		result.RowsUsed++
	}

	keys := make([]key, 0, len(sums))
	for k := range sums {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].campaignID != keys[j].campaignID {
			return keys[i].campaignID < keys[j].campaignID
		}
		return keys[i].month < keys[j].month
	})
	actorID := middleware.CurrentUserID(c)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		months := map[uint]models.JSONMap{}
		for _, k := range keys {
			amount := utils.RoundSatang(sums[k])
			if err := upsertSpend(tx, k.campaignID, k.month, amount, delivered[k]); err != nil {
				return err
			}
			if months[k.campaignID] == nil {
				months[k.campaignID] = models.JSONMap{}
			}
			months[k.campaignID][k.month] = amount
		}
		for id, m := range months {
			if err := utils.WriteAuditLog(tx, "ad_campaign", id, "spend_imported", nil, models.JSONMap{"months": m}, actorID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return utils.Internal(c, "Failed to import ad spend")
	}
	result.MonthsUpdated = len(keys)
	return utils.OK(c, result)
}

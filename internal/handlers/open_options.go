package handlers

import (
	"sort"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// OpenOptionsHandler exposes the active option lists Company/Contact fields
// validate against (size, revenue_size, industry, role_title) to external
// Open API integrators. Before this, those values were only readable via
// /admin/company-sizes, /admin/revenue-sizes, /admin/job-titles,
// /admin/industries — all gated behind the staff Bearer-JWT login an
// external partner doesn't have, so an integrator's only option was asking
// an Admin out of band and keeping a manually-synced copy (see
// docs/OPEN_API_GUIDE.md). Read-only, gated by the same X-API-Key auth as
// every other /open/* route.
type OpenOptionsHandler struct {
	DB *gorm.DB
}

func NewOpenOptionsHandler(db *gorm.DB) *OpenOptionsHandler {
	return &OpenOptionsHandler{DB: db}
}

type openOptions struct {
	Industries   []string `json:"industries"`
	Sizes        []string `json:"sizes"`
	RevenueSizes []string `json:"revenue_sizes"`
	JobTitles    []string `json:"job_titles"`
	// Pipeline/marketing values, so an integration can check a Lead source,
	// Prospect stage or Deal stage without a staff login.
	LeadSources []string `json:"lead_sources"`
	// Same list as LeadSources: Prospects validate against the Lead source
	// list since 2026-12-08. Kept so existing integrations keep working.
	ProspectSources   []string `json:"prospect_sources"`
	ProspectStages    []string `json:"prospect_stages"`
	PipelineStages    []string `json:"pipeline_stages"`
	ProductCategories []string `json:"product_categories"`
	Tags              []string `json:"tags"`
	// Fixed enums (not admin-configurable).
	ProjectStatuses []string `json:"project_statuses"`
	TaskPriorities  []string `json:"task_priorities"`
	CampaignTypes   []string `json:"campaign_types"`
	LeadEventTypes  []string `json:"lead_event_types"`
}

// List godoc
// @Summary List valid option values (Open API)
// @Description Returns every currently active option value the Open API validates against: industry (free text, shown here as a reference list rather than an enforced one — any value is still accepted), size, revenue_size, role_title, Lead/Prospect sources, Prospect and Deal pipeline stages (in board order), product categories and active tags, plus the fixed project statuses, task priorities, campaign types and lead event types. Lets an external integrator discover valid values without a staff login.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} openOptions
// @Router /open/options [get]
func (h *OpenOptionsHandler) List(c *fiber.Ctx) error {
	var out openOptions
	if err := h.DB.Model(&models.IndustryOption{}).Where("is_active = ?", true).
		Order("name ASC").Pluck("name", &out.Industries).Error; err != nil {
		return utils.Internal(c, "Failed to list options")
	}
	if err := h.DB.Model(&models.CompanySizeOption{}).Where("is_active = ?", true).
		Order("name ASC").Pluck("name", &out.Sizes).Error; err != nil {
		return utils.Internal(c, "Failed to list options")
	}
	if err := h.DB.Model(&models.RevenueSizeOption{}).Where("is_active = ?", true).
		Order("name ASC").Pluck("name", &out.RevenueSizes).Error; err != nil {
		return utils.Internal(c, "Failed to list options")
	}
	if err := h.DB.Model(&models.JobTitleOption{}).Where("is_active = ?", true).
		Order("name ASC").Pluck("name", &out.JobTitles).Error; err != nil {
		return utils.Internal(c, "Failed to list options")
	}
	ordered := []struct {
		model interface{}
		order string
		dst   *[]string
	}{
		{&models.LeadSourceOption{}, "name ASC", &out.LeadSources},
		{&models.ProspectStage{}, "sort_order ASC, id ASC", &out.ProspectStages},
		{&models.PipelineStage{}, "sort_order ASC, id ASC", &out.PipelineStages},
		{&models.ProductCategoryOption{}, "name ASC", &out.ProductCategories},
	}
	for _, o := range ordered {
		if err := h.DB.Model(o.model).Where("is_active = ?", true).
			Order(o.order).Pluck("name", o.dst).Error; err != nil {
			return utils.Internal(c, "Failed to list options")
		}
	}
	if err := h.DB.Model(&models.Tag{}).Where("status = ?", models.TagStatusActive).
		Order("name ASC").Pluck("name", &out.Tags).Error; err != nil {
		return utils.Internal(c, "Failed to list options")
	}
	out.ProspectSources = out.LeadSources

	out.ProjectStatuses = []string{
		string(models.ProjectStatusNotStarted), string(models.ProjectStatusInProgress),
		string(models.ProjectStatusOnHold), string(models.ProjectStatusCompleted),
		string(models.ProjectStatusCancelled),
	}
	for _, p := range models.ValidTaskPriorities {
		out.TaskPriorities = append(out.TaskPriorities, string(p))
	}
	for _, t := range models.ValidCampaignTypes {
		out.CampaignTypes = append(out.CampaignTypes, string(t))
	}
	for t := range models.LeadEventTypes {
		out.LeadEventTypes = append(out.LeadEventTypes, string(t))
	}
	sort.Strings(out.LeadEventTypes)
	return utils.OK(c, out)
}

type openMe struct {
	APIKeyID    uint        `json:"api_key_id"`
	Name        string      `json:"name"`
	KeyPrefix   string      `json:"key_prefix"`
	OwnerUserID uint        `json:"owner_user_id"`
	OwnerRole   models.Role `json:"owner_role"`
	Scopes      []string    `json:"scopes"`
}

// Me godoc
// @Summary Describe the calling API key (Open API)
// @Description Returns the key's id, name, prefix, the staff user it acts as (and that user's role), and its scopes — a quick way for an integration to check its own access.
// @Tags open
// @Security ApiKeyAuth
// @Produce json
// @Success 200 {object} openMe
// @Router /open/me [get]
func (h *OpenOptionsHandler) Me(c *fiber.Ctx) error {
	keyID, _ := middleware.CurrentAPIKeyID(c)
	var key models.APIKey
	if err := h.DB.First(&key, keyID).Error; err != nil {
		return utils.Internal(c, "Failed to load API key")
	}
	return utils.OK(c, openMe{
		APIKeyID: key.ID, Name: key.Name, KeyPrefix: key.KeyPrefix,
		OwnerUserID: middleware.CurrentUserID(c), OwnerRole: middleware.CurrentRole(c),
		Scopes: middleware.CurrentAPIKeyScopes(c),
	})
}

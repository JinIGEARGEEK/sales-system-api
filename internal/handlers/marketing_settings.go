package handlers

import (
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// loadMarketingSettings reads the settings row, or the defaults when nobody
// has saved one yet.
func loadMarketingSettings(db *gorm.DB) (models.MarketingSettings, error) {
	var rows []models.MarketingSettings
	if err := db.Limit(1).Find(&rows, 1).Error; err != nil {
		return models.MarketingSettings{}, err
	}
	if len(rows) == 0 {
		return models.DefaultMarketingSettings(), nil
	}
	return rows[0], nil
}

type marketingSettingsForm struct {
	VideoMakerID    *uint                          `json:"video_maker_id"`
	GraphicsMakerID *uint                          `json:"graphics_maker_id"`
	StageDays       models.ContentStageDays        `json:"stage_days"`
	Channels        []models.ContentChannelSetting `json:"channels"`
	// WebsiteURL: omitted = kept, "" clears.
	WebsiteURL *string `json:"website_url"`
}

// GetSettings godoc
// @Summary Marketing settings (Admin/Sales Manager/Marketing/Operation)
// @Description {video_maker_id, graphics_maker_id, stage_days: {idea, script, reel, video, carousel, photo, ready}, channels: [{channel, enabled, days_ahead, time}], website_url (what tracked links open, "" = not set)}; the defaults until someone saves.
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Success 200 {object} models.MarketingSettings
// @Router /marketing/settings [get]
func (h *ContentHandler) GetSettings(c *fiber.Ctx) error {
	s, err := loadMarketingSettings(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to load marketing settings")
	}
	return utils.OK(c, s)
}

// UpdateSettings godoc
// @Summary Save the marketing settings (Admin/Sales Manager/Marketing)
// @Description Full update. video_maker_id/graphics_maker_id: active Admin/Sales Manager/Marketing/Operation users, or null for no hand-off. stage_days: 1 to 60 each. channels: every channel once, days_ahead 0 to 60, time HH:MM. website_url: an http(s) address, omitted = kept. Cards already on the board keep their due dates. Audited (marketing_settings/updated).
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body marketingSettingsForm true "Settings"
// @Success 200 {object} models.MarketingSettings
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/settings [put]
func (h *ContentHandler) UpdateSettings(c *fiber.Ctx) error {
	before, err := loadMarketingSettings(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to load marketing settings")
	}
	var form marketingSettingsForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	errs := map[string][]string{}
	for name, id := range map[string]*uint{"video_maker_id": form.VideoMakerID, "graphics_maker_id": form.GraphicsMakerID} {
		if id == nil {
			continue
		}
		ok, err := h.areContentMembers([]uint{*id})
		if err != nil {
			return utils.Internal(c, "Failed to check the team")
		}
		if !ok {
			errs[name] = []string{"invalid"}
		}
	}
	d := form.StageDays
	for _, n := range []int{d.Idea, d.Script, d.Reel, d.Video, d.Carousel, d.Photo, d.Ready} {
		if n < models.ContentMinStageDays || n > models.ContentMaxStageDays {
			errs["stage_days"] = []string{"out_of_range"}
		}
	}
	seen := map[models.SocialChannel]bool{}
	for _, ch := range form.Channels {
		if !models.IsValidSocialChannel(ch.Channel) || seen[ch.Channel] || !clockRe.MatchString(ch.Time) ||
			ch.DaysAhead < 0 || ch.DaysAhead > models.ContentMaxDaysAhead {
			errs["channels"] = []string{"invalid"}
		}
		seen[ch.Channel] = true
	}
	if len(seen) != len(models.ValidSocialChannels) {
		errs["channels"] = []string{"invalid"}
	}
	website := before.WebsiteURL
	if form.WebsiteURL != nil {
		website = strings.TrimSpace(*form.WebsiteURL)
		switch {
		case utf8.RuneCountInString(website) > models.ContentMaxURL:
			errs["website_url"] = []string{"too_long"}
		case website != "" && !isWebURL(website):
			errs["website_url"] = []string{"invalid"}
		}
	}
	if len(errs) > 0 {
		return utils.ValidationError(c, "Validation failed", errs)
	}

	actorID := middleware.CurrentUserID(c)
	s := models.MarketingSettings{
		ID: 1, VideoMakerID: form.VideoMakerID, GraphicsMakerID: form.GraphicsMakerID,
		StageDays: form.StageDays, Channels: form.Channels, WebsiteURL: website, UpdatedBy: &actorID,
	}
	audit := func(v models.MarketingSettings) models.JSONMap {
		return models.JSONMap{
			"video_maker_id": v.VideoMakerID, "graphics_maker_id": v.GraphicsMakerID,
			"stage_days": v.StageDays, "channels": v.Channels, "website_url": v.WebsiteURL,
		}
	}
	err = utils.SaveWithAudit(h.DB, func(tx *gorm.DB) error { return tx.Save(&s).Error },
		true, "marketing_settings", 1, "updated", audit(before), audit(s), actorID)
	if err != nil {
		return utils.Internal(c, "Failed to save marketing settings")
	}
	return utils.OK(c, s)
}

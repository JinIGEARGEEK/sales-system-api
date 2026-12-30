package handlers

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// maxAttributionLen bounds every UTM / click id string (varchar(255)).
const maxAttributionLen = 255

// attributionForm is the ad attribution part of a Prospect/Lead/Deal body
// (and of Lead Convert's `deal` / Prospect Convert's `lead` object).
// Pointers, because which keys were sent matters: see resolveAttribution.
type attributionForm struct {
	AdCampaignID *uint   `json:"ad_campaign_id"`
	UTMSource    *string `json:"utm_source"`
	UTMMedium    *string `json:"utm_medium"`
	UTMCampaign  *string `json:"utm_campaign"`
	UTMContent   *string `json:"utm_content"`
	UTMTerm      *string `json:"utm_term"`
	ClickID      *string `json:"click_id"`
	// ContentCardID: the marketing post that brought them in.
	ContentCardID *uint `json:"content_card_id"`
}

// resolveAttribution returns base with the attribution keys present in keys
// overridden from form (a sent "" / null clears; strings are trimmed; over
// maxAttributionLen runes is a 422 on that key), checks a sent,
// changed ad_campaign_id names a live AdCampaign (422 invalid), then auto-links by
// utm_campaign (autoLinkAdCampaign). all treats every key as present: a
// create, where an omitted key simply means empty. On failure the 422 is
// written and utils.ErrHandled returned.
func resolveAttribution(c *fiber.Ctx, db *gorm.DB, form attributionForm, keys bodyFields, all bool, base models.AdAttribution) (models.AdAttribution, error) {
	out := base
	present := func(key string) bool { return all || keys.has(key) }
	texts := []struct {
		key string
		v   *string
		dst *string
	}{
		{"utm_source", form.UTMSource, &out.UTMSource},
		{"utm_medium", form.UTMMedium, &out.UTMMedium},
		{"utm_campaign", form.UTMCampaign, &out.UTMCampaign},
		{"utm_content", form.UTMContent, &out.UTMContent},
		{"utm_term", form.UTMTerm, &out.UTMTerm},
		{"click_id", form.ClickID, &out.ClickID},
	}
	for _, t := range texts {
		if !present(t.key) {
			continue
		}
		v, err := optionalText(c, t.key, t.v, maxAttributionLen)
		if err != nil {
			return base, err
		}
		*t.dst = stringOrEmpty(v)
	}
	if present("ad_campaign_id") {
		// Only a changed id is checked, so a record still linked to a
		// since-deleted campaign stays editable when the form resends it.
		if form.AdCampaignID != nil && !utils.UintPtrEqual(form.AdCampaignID, base.AdCampaignID) {
			var count int64
			if err := db.Model(&models.AdCampaign{}).Where("id = ?", *form.AdCampaignID).Count(&count).Error; err != nil || count == 0 {
				_ = utils.ValidationError(c, "ad_campaign_id is not an existing ad campaign", map[string][]string{"ad_campaign_id": {"invalid"}})
				return base, utils.ErrHandled
			}
		}
		out.AdCampaignID = form.AdCampaignID
	}
	if present("content_card_id") {
		if form.ContentCardID != nil && !utils.UintPtrEqual(form.ContentCardID, base.ContentCardID) {
			var count int64
			if err := db.Model(&models.ContentCard{}).Where("id = ?", *form.ContentCardID).Count(&count).Error; err != nil || count == 0 {
				_ = utils.ValidationError(c, "content_card_id is invalid", map[string][]string{"content_card_id": {"invalid"}})
				return base, utils.ErrHandled
			}
		}
		out.ContentCardID = form.ContentCardID
	}
	autoLinkAdCampaign(db, &out)
	autoLinkContentCard(db, &out)
	return out, nil
}

// autoLinkContentCard sets a.ContentCardID when it's empty and a's
// utm_campaign is a live card's tracked link ("post-<id>").
func autoLinkContentCard(db *gorm.DB, a *models.AdAttribution) {
	utm := strings.ToLower(strings.TrimSpace(a.UTMCampaign))
	number, isLink := strings.CutPrefix(utm, models.ContentLinkCampaignPrefix)
	if a.ContentCardID != nil || !isLink {
		return
	}
	id, err := strconv.ParseUint(number, 10, 32)
	if err != nil {
		return
	}
	var count int64
	if err := db.Model(&models.ContentCard{}).Where("id = ?", id).Count(&count).Error; err != nil || count == 0 {
		return
	}
	cardID := uint(id)
	a.ContentCardID = &cardID
}

// autoLinkAdCampaign sets a.AdCampaignID when it's empty and exactly one
// live AdCampaign has a's utm_campaign (case-insensitive, trimmed).
func autoLinkAdCampaign(db *gorm.DB, a *models.AdAttribution) {
	utm := strings.TrimSpace(a.UTMCampaign)
	if a.AdCampaignID != nil || utm == "" {
		return
	}
	var ids []uint
	if err := db.Model(&models.AdCampaign{}).
		Where("LOWER(TRIM(utm_campaign)) = LOWER(?)", utm).
		Limit(2).Pluck("id", &ids).Error; err != nil || len(ids) != 1 {
		return
	}
	id := ids[0]
	a.AdCampaignID = &id
}

// nestedBodyKeys is bodyKeys for an object one level down (Lead Convert's
// `deal`, Prospect Convert's `lead`); empty when absent or not an object.
func nestedBodyKeys(c *fiber.Ctx, key string) bodyFields {
	fields, _ := bodyKeys(c)
	raw, ok := fields[key]
	if !ok {
		return bodyFields{}
	}
	var nested bodyFields
	if err := json.Unmarshal(raw, &nested); err != nil {
		return bodyFields{}
	}
	return nested
}

// applyAdCampaignFilter narrows a list to ?ad_campaign_id=<id>.
func applyAdCampaignFilter(query *gorm.DB, c *fiber.Ctx, table string) *gorm.DB {
	if v := c.Query("ad_campaign_id"); v != "" {
		id, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return query.Where("1 = 0") // not an id: matches nothing
		}
		query = query.Where(table+".ad_campaign_id = ?", id)
	}
	return query
}

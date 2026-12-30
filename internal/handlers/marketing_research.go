package handlers

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/marketing"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Marketing mode's research: competitors, trends and the hook library
// (api-system-spec.md §7.10). Everything is typed in by the team.

const (
	entityCompetitor = "marketing_competitor"
	entityTrend      = "marketing_trend"
	// hookWindowDays: how far back the team's own hooks are ranked from.
	hookWindowDays = 365
	maxHooks       = 100
)

// MarketingResearchHandler serves /marketing/competitors, /trends and /hooks.
type MarketingResearchHandler struct {
	DB *gorm.DB
}

func NewMarketingResearchHandler(db *gorm.DB) *MarketingResearchHandler {
	return &MarketingResearchHandler{DB: db}
}

// competitorForm documents the competitor body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type competitorForm struct {
	Name          string  `json:"name"`
	Channel       string  `json:"channel"`
	Handle        string  `json:"handle"`
	URL           string  `json:"url"`
	Followers     int64   `json:"followers"`
	CheckedOn     *string `json:"checked_on"`
	Note          string  `json:"note"`
	BestHook      string  `json:"best_hook"`
	BestHookViews int64   `json:"best_hook_views"`
}

// fillFollowerChange sets FollowersChange/ChangeSince from the newest count
// at least 7 days older than each competitor's CheckedOn.
func fillFollowerChange(db *gorm.DB, list []models.MarketingCompetitor) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]uint, len(list))
	for i := range list {
		ids[i] = list[i].ID
	}
	var counts []models.MarketingCompetitorCount
	err := db.Raw(`SELECT DISTINCT ON (n.competitor_id) n.*
		FROM marketing_competitor_counts n
		JOIN marketing_competitors c ON c.id = n.competitor_id
		WHERE n.competitor_id IN ? AND n.day <= c.checked_on - CAST(? AS integer)
		ORDER BY n.competitor_id, n.day DESC`, ids, marketing.PeriodDays).Scan(&counts).Error
	if err != nil {
		return err
	}
	byID := make(map[uint]models.MarketingCompetitorCount, len(counts))
	for _, n := range counts {
		byID[n.CompetitorID] = n
	}
	for i := range list {
		if n, ok := byID[list[i].ID]; ok {
			change, since := list[i].Followers-n.Followers, n.Day
			list[i].FollowersChange, list[i].ChangeSince = &change, &since
		}
	}
	return nil
}

// ListCompetitors godoc
// @Summary List competitors (Admin/Sales Manager/Marketing)
// @Description Every tracked account, most followers first. followers_change compares followers with the newest count at least 7 days older than checked_on (change_since); both are null without one.
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Success 200 {array} models.MarketingCompetitor
// @Router /marketing/competitors [get]
func (h *MarketingResearchHandler) ListCompetitors(c *fiber.Ctx) error {
	list := []models.MarketingCompetitor{}
	if err := h.DB.Order("followers DESC, id").Find(&list).Error; err != nil {
		return utils.Internal(c, "Failed to list competitors")
	}
	if err := fillFollowerChange(h.DB, list); err != nil {
		return utils.Internal(c, "Failed to list competitors")
	}
	return utils.OK(c, list)
}

// CreateCompetitor godoc
// @Summary Track a competitor (Admin/Sales Manager/Marketing)
// @Description name and channel are required. checked_on defaults to today; the follower count is kept for that day, so later counts show the change.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body competitorForm true "Competitor"
// @Success 201 {object} models.MarketingCompetitor
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/competitors [post]
func (h *MarketingResearchHandler) CreateCompetitor(c *fiber.Ctx) error {
	return h.saveCompetitor(c, &models.MarketingCompetitor{}, true)
}

// PatchCompetitor godoc
// @Summary Edit a competitor (Admin/Sales Manager/Marketing)
// @Description Only the keys sent change. A new followers count without checked_on is dated today.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Competitor ID"
// @Param body body competitorForm true "Fields to change"
// @Success 200 {object} models.MarketingCompetitor
// @Failure 404 {object} map[string]interface{} "Competitor not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/competitors/{id} [patch]
func (h *MarketingResearchHandler) PatchCompetitor(c *fiber.Ctx) error {
	var item models.MarketingCompetitor
	if err := utils.FindByID(c, h.DB, &item, "Competitor not found"); err != nil {
		return nil
	}
	return h.saveCompetitor(c, &item, false)
}

func (h *MarketingResearchHandler) saveCompetitor(c *fiber.Ctx, item *models.MarketingCompetitor, create bool) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	before := competitorAudit(item)
	r := newFieldReader(keys, create)
	r.text("name", models.MarketingMaxName, true, &item.Name)
	readEnum(r, "channel", models.ValidSocialChannels, true, false, &item.Channel)
	r.text("handle", models.MarketingMaxName, false, &item.Handle)
	r.link("url", models.ContentMaxURL, &item.URL)
	r.count("followers", &item.Followers)
	r.date("checked_on", &item.CheckedOn)
	r.text("note", models.MarketingMaxNote, false, &item.Note)
	r.text("best_hook", models.ContentMaxHook, false, &item.BestHook)
	r.count("best_hook_views", &item.BestHookViews)
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	if item.CheckedOn == nil || (keys.has("followers") && !keys.has("checked_on")) {
		today := models.DateOnly(calendar.Today(time.Now()))
		item.CheckedOn = &today
	}
	actorID := middleware.CurrentUserID(c)
	action := "updated"
	if create {
		action, before = "created", nil
		item.CreatedBy = &actorID
	} else {
		item.UpdatedBy = &actorID
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(item).Error; err != nil {
			return err
		}
		if create || keys.has("followers") || keys.has("checked_on") {
			count := models.MarketingCompetitorCount{CompetitorID: item.ID, Day: *item.CheckedOn, Followers: item.Followers}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "competitor_id"}, {Name: "day"}},
				DoUpdates: clause.AssignmentColumns([]string{"followers"}),
			}).Create(&count).Error; err != nil {
				return err
			}
		}
		return utils.WriteAuditLog(tx, entityCompetitor, item.ID, action, before, competitorAudit(item), actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to save the competitor")
	}
	one := []models.MarketingCompetitor{*item}
	if err := fillFollowerChange(h.DB, one); err != nil {
		return utils.Internal(c, "Failed to load the competitor")
	}
	if create {
		return utils.Created(c, one[0])
	}
	return utils.OK(c, one[0])
}

func competitorAudit(m *models.MarketingCompetitor) models.JSONMap {
	return models.JSONMap{
		"name": m.Name, "channel": m.Channel, "handle": m.Handle, "url": m.URL, "followers": m.Followers,
		"checked_on": m.CheckedOn, "note": m.Note, "best_hook": m.BestHook, "best_hook_views": m.BestHookViews,
	}
}

// DeleteCompetitor godoc
// @Summary Stop tracking a competitor (Admin/Sales Manager/Marketing)
// @Tags marketing
// @Security BearerAuth
// @Param id path int true "Competitor ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Competitor not found"
// @Router /marketing/competitors/{id} [delete]
func (h *MarketingResearchHandler) DeleteCompetitor(c *fiber.Ctx) error {
	var item models.MarketingCompetitor
	if err := utils.FindByID(c, h.DB, &item, "Competitor not found"); err != nil {
		return nil
	}
	return h.softDelete(c, &item, entityCompetitor, item.ID, competitorAudit(&item), "Failed to delete the competitor")
}

func (h *MarketingResearchHandler) softDelete(c *fiber.Ctx, item interface{}, entity string, id uint, before models.JSONMap, failMsg string) error {
	actorID := middleware.CurrentUserID(c)
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := utils.GenericSoftDelete(tx, item, actorID); err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entity, id, "deleted", before, nil, actorID)
	})
	if err != nil {
		return utils.Internal(c, failMsg)
	}
	return utils.NoContent(c)
}

// trendForm documents the trend body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type trendForm struct {
	Title      string  `json:"title"`
	Category   string  `json:"category"`
	SourceName string  `json:"source_name"`
	SourceURL  string  `json:"source_url"`
	Note       string  `json:"note"`
	Decision   string  `json:"decision"`
	SpottedOn  *string `json:"spotted_on"`
}

// ListTrends godoc
// @Summary List trends (Admin/Sales Manager/Marketing)
// @Description Newest first, paginated. Filters: decision (undecided, use or skip), q (title, category or source), spotted_from (YYYY-MM-DD).
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param decision query string false "undecided, use or skip"
// @Param q query string false "Search"
// @Param spotted_from query string false "YYYY-MM-DD"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 200 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope of trends"
// @Failure 422 {object} map[string]interface{} "Invalid filter"
// @Router /marketing/trends [get]
func (h *MarketingResearchHandler) ListTrends(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.MarketingTrend{})
	if v := c.Query("decision"); v != "" {
		if !models.IsValidTrendDecision(models.TrendDecision(v)) {
			return utils.ValidationError(c, "decision is invalid", map[string][]string{"decision": {"invalid"}})
		}
		query = query.Where("decision = ?", v)
	}
	if v := strings.TrimSpace(c.Query("q")); v != "" {
		like := utils.LikePattern(v)
		query = query.Where("(title ILIKE ? ESCAPE '\\' OR category ILIKE ? ESCAPE '\\' OR source_name ILIKE ? ESCAPE '\\')", like, like, like)
	}
	from, _, ok := queryDates(c, "spotted_from", "spotted_to")
	if !ok {
		return nil
	}
	if from != nil {
		query = query.Where("spotted_on >= ?", *from)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return utils.Internal(c, "Failed to list trends")
	}
	list := []models.MarketingTrend{}
	if err := query.Order("spotted_on DESC, id DESC").Limit(perPage).Offset(offset).Find(&list).Error; err != nil {
		return utils.Internal(c, "Failed to list trends")
	}
	return utils.List(c, list, page, perPage, total)
}

// CreateTrend godoc
// @Summary Add a trend (Admin/Sales Manager/Marketing)
// @Description title is required; spotted_on defaults to today, decision to undecided. To make an idea from it, POST /marketing/contents with trend_id.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body trendForm true "Trend"
// @Success 201 {object} models.MarketingTrend
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/trends [post]
func (h *MarketingResearchHandler) CreateTrend(c *fiber.Ctx) error {
	return h.saveTrend(c, &models.MarketingTrend{Decision: models.TrendUndecided}, true)
}

// PatchTrend godoc
// @Summary Edit a trend or decide on it (Admin/Sales Manager/Marketing)
// @Description Only the keys sent change.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Trend ID"
// @Param body body trendForm true "Fields to change"
// @Success 200 {object} models.MarketingTrend
// @Failure 404 {object} map[string]interface{} "Trend not found"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/trends/{id} [patch]
func (h *MarketingResearchHandler) PatchTrend(c *fiber.Ctx) error {
	var item models.MarketingTrend
	if err := utils.FindByID(c, h.DB, &item, "Trend not found"); err != nil {
		return nil
	}
	return h.saveTrend(c, &item, false)
}

func (h *MarketingResearchHandler) saveTrend(c *fiber.Ctx, item *models.MarketingTrend, create bool) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	before := trendAudit(item)
	r := newFieldReader(keys, create)
	r.text("title", models.ContentMaxTitle, true, &item.Title)
	r.text("category", 60, false, &item.Category)
	r.text("source_name", models.MarketingMaxName, false, &item.SourceName)
	r.link("source_url", models.ContentMaxURL, &item.SourceURL)
	r.text("note", models.MarketingMaxNote, false, &item.Note)
	readEnum(r, "decision", models.ValidTrendDecisions, false, false, &item.Decision)
	var spotted *models.DateOnly
	r.date("spotted_on", &spotted)
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	switch {
	case spotted != nil:
		item.SpottedOn = *spotted
	case create:
		item.SpottedOn = models.DateOnly(calendar.Today(time.Now()))
	}
	actorID := middleware.CurrentUserID(c)
	action := "updated"
	if create {
		action, before = "created", nil
		item.CreatedBy = &actorID
	} else {
		item.UpdatedBy = &actorID
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(item).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityTrend, item.ID, action, before, trendAudit(item), actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to save the trend")
	}
	if create {
		return utils.Created(c, item)
	}
	return utils.OK(c, item)
}

func trendAudit(t *models.MarketingTrend) models.JSONMap {
	return models.JSONMap{
		"title": t.Title, "category": t.Category, "source_name": t.SourceName, "source_url": t.SourceURL,
		"note": t.Note, "decision": t.Decision, "spotted_on": t.SpottedOn,
	}
}

// DeleteTrend godoc
// @Summary Delete a trend (Admin/Sales Manager/Marketing)
// @Tags marketing
// @Security BearerAuth
// @Param id path int true "Trend ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Trend not found"
// @Router /marketing/trends/{id} [delete]
func (h *MarketingResearchHandler) DeleteTrend(c *fiber.Ctx) error {
	var item models.MarketingTrend
	if err := utils.FindByID(c, h.DB, &item, "Trend not found"); err != nil {
		return nil
	}
	return h.softDelete(c, &item, entityTrend, item.ID, trendAudit(&item), "Failed to delete the trend")
}

// ownHook is one of the team's own opening lines: a post's first line.
type ownHook struct {
	PostID      uint                 `json:"post_id"`
	Text        string               `json:"text"`
	Channel     models.SocialChannel `json:"channel"`
	Views       int64                `json:"views"`
	PostedOn    models.DateOnly      `json:"posted_on"`
	URL         string               `json:"url"`
	TimesNormal *float64             `json:"times_normal"`
}

type hookChannel struct {
	Channel     models.SocialChannel `json:"channel"`
	Posts       int                  `json:"posts"`
	MedianViews float64              `json:"median_views"`
	Winners     int                  `json:"winners"`
}

type hookLibrary struct {
	Own      []ownHook              `json:"own"`
	OwnTotal int                    `json:"own_total"`
	Saved    []models.MarketingHook `json:"saved"`
	Channels []hookChannel          `json:"channels"`
	Winners  int                    `json:"winners"`
}

// Hooks godoc
// @Summary The hook library (Admin/Sales Manager/Marketing)
// @Description own: the first lines of the team's own posts of the last 365 days, most views first (limit, default 12, max 100; own_total is how many match), each with times_normal (views over its channel's median in that window). saved: lines saved by hand or from a competitor, most views first. channels: posts, median_views and winners (at least 2 times the median) per channel, unaffected by q. Filters: q (text), channel.
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param q query string false "Search the text"
// @Param channel query string false "instagram, tiktok, youtube or facebook"
// @Param limit query int false "Own hooks to return, 1 to 100 (default 12)"
// @Success 200 {object} handlers.hookLibrary
// @Failure 422 {object} map[string]interface{} "Invalid channel"
// @Router /marketing/hooks [get]
func (h *MarketingResearchHandler) Hooks(c *fiber.Ctx) error {
	channel := models.SocialChannel(c.Query("channel"))
	if channel != "" && !models.IsValidSocialChannel(channel) {
		return utils.ValidationError(c, "channel is invalid", map[string][]string{"channel": {"invalid"}})
	}
	limit := c.QueryInt("limit", 12)
	if limit < 1 || limit > maxHooks {
		limit = 12
	}
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))
	since := calendar.Today(time.Now()).AddDate(0, 0, -hookWindowDays)

	var posts []models.SocialPost
	if err := h.DB.Where("posted_on >= ?", models.DateOnly(since)).Order("views DESC, id").Find(&posts).Error; err != nil {
		return utils.Internal(c, "Failed to load hooks")
	}
	views := map[models.SocialChannel][]int64{}
	for _, p := range posts {
		views[p.Channel] = append(views[p.Channel], p.Views)
	}
	out := hookLibrary{Own: []ownHook{}, Saved: []models.MarketingHook{}, Channels: []hookChannel{}}
	normal := map[models.SocialChannel]float64{}
	for _, ch := range models.ValidSocialChannels {
		if len(views[ch]) == 0 {
			continue
		}
		normal[ch] = marketing.Median(views[ch])
		row := hookChannel{Channel: ch, Posts: len(views[ch]), MedianViews: normal[ch]}
		for _, v := range views[ch] {
			if marketing.IsWinner(marketing.TimesNormal(v, normal[ch])) {
				row.Winners++
			}
		}
		out.Winners += row.Winners
		out.Channels = append(out.Channels, row)
	}
	for _, p := range posts {
		if (channel != "" && p.Channel != channel) || !strings.Contains(strings.ToLower(p.Title), q) {
			continue
		}
		out.OwnTotal++
		if len(out.Own) < limit {
			out.Own = append(out.Own, ownHook{
				PostID: p.ID, Text: p.Title, Channel: p.Channel, Views: p.Views,
				PostedOn: p.PostedOn, URL: p.URL, TimesNormal: marketing.TimesNormal(p.Views, normal[p.Channel]),
			})
		}
	}

	saved := h.DB.Order("views DESC, id DESC").Limit(maxHooks)
	if channel != "" {
		saved = saved.Where("channel = ?", channel)
	}
	if q != "" {
		saved = saved.Where("text ILIKE ? ESCAPE '\\'", utils.LikePattern(q))
	}
	if err := saved.Find(&out.Saved).Error; err != nil {
		return utils.Internal(c, "Failed to load hooks")
	}
	return utils.OK(c, out)
}

// hookForm documents the saved hook body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type hookForm struct {
	Text         string `json:"text"`
	Channel      string `json:"channel"`
	Views        int64  `json:"views"`
	CompetitorID *uint  `json:"competitor_id"`
}

// CreateHook godoc
// @Summary Save an opening line to the hook library (Admin/Sales Manager/Marketing)
// @Description text (required, max 300; 409 when the same line is already saved, ignoring case), channel (optional), views (optional), competitor_id (optional, whose line it is).
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body hookForm true "Hook"
// @Success 201 {object} models.MarketingHook
// @Failure 409 {object} map[string]interface{} "Already in the library"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/hooks [post]
func (h *MarketingResearchHandler) CreateHook(c *fiber.Ctx) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	var hook models.MarketingHook
	r := newFieldReader(keys, true)
	r.text("text", models.ContentMaxHook, true, &hook.Text)
	readEnum(r, "channel", models.ValidSocialChannels, false, true, &hook.Channel)
	r.count("views", &hook.Views)
	r.id("competitor_id", &hook.CompetitorID)
	if hook.CompetitorID != nil {
		var n int64
		if err := h.DB.Model(&models.MarketingCompetitor{}).Where("id = ?", *hook.CompetitorID).Count(&n).Error; err != nil {
			return utils.Internal(c, "Failed to save the hook")
		}
		if n == 0 {
			r.fail("competitor_id", "invalid")
		}
	}
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	var same []uint
	if err := h.DB.Model(&models.MarketingHook{}).Where("LOWER(text) = LOWER(?)", hook.Text).Limit(1).Pluck("id", &same).Error; err != nil {
		return utils.Internal(c, "Failed to save the hook")
	}
	if len(same) > 0 {
		return utils.DuplicateConflict(c, "This hook is already in the library", map[string][]string{"text": {"duplicate"}}, same)
	}
	actorID := middleware.CurrentUserID(c)
	hook.CreatedBy = &actorID
	if err := h.DB.Create(&hook).Error; err != nil {
		return utils.Internal(c, "Failed to save the hook")
	}
	return utils.Created(c, hook)
}

// DeleteHook godoc
// @Summary Remove a saved hook (Admin/Sales Manager/Marketing)
// @Tags marketing
// @Security BearerAuth
// @Param id path int true "Hook ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Hook not found"
// @Router /marketing/hooks/{id} [delete]
func (h *MarketingResearchHandler) DeleteHook(c *fiber.Ctx) error {
	var hook models.MarketingHook
	if err := utils.FindByID(c, h.DB, &hook, "Hook not found"); err != nil {
		return nil
	}
	if err := h.DB.Delete(&hook).Error; err != nil {
		return utils.Internal(c, "Failed to delete the hook")
	}
	return utils.NoContent(c)
}

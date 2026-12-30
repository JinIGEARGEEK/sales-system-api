package handlers

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Social results (api-system-spec.md §7.10): each post's numbers and each
// account's daily totals, typed in or imported from the platform's export.
// The CRM never calls a social platform.

// maxSocialImportRows bounds both social imports.
const maxSocialImportRows = 5000

// SocialHandler serves /marketing/social-posts and /marketing/social-stats.
type SocialHandler struct {
	DB *gorm.DB
}

func NewSocialHandler(db *gorm.DB) *SocialHandler { return &SocialHandler{DB: db} }

// socialPostForm documents the post body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type socialPostForm struct {
	Channel  string `json:"channel"`
	Title    string `json:"title"`
	Format   string `json:"format"`
	PostedOn string `json:"posted_on"`
	URL      string `json:"url"`
	Views    int64  `json:"views"`
	Reach    int64  `json:"reach"`
	Likes    int64  `json:"likes"`
	Comments int64  `json:"comments"`
	Saves    int64  `json:"saves"`
	Shares   int64  `json:"shares"`
}

// socialPostKey identifies a post across imports: its URL, or its day and
// title when the export has none.
func socialPostKey(p *models.SocialPost) string {
	if p.URL != "" {
		return string(p.Channel) + "|" + strings.TrimRight(p.URL, "/")
	}
	return string(p.Channel) + "|" + p.PostedOn.Time().Format("2006-01-02") + "|" + strings.ToLower(p.Title)
}

// firstLine is the first non-blank line of s, cut to max characters.
func firstLine(s string, max int) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			if r := []rune(line); len(r) > max {
				return strings.TrimSpace(string(r[:max]))
			}
			return line
		}
	}
	return ""
}

// ListPosts godoc
// @Summary List social posts and their results (Admin/Sales Manager/Marketing)
// @Description Paginated, newest first. Filters: channel, q (title), posted_from/posted_to (YYYY-MM-DD). sort: posted_on, views, saves, shares, title; - prefix for descending (default -posted_on).
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param channel query string false "instagram, tiktok, youtube or facebook"
// @Param q query string false "Search the title"
// @Param posted_from query string false "YYYY-MM-DD"
// @Param posted_to query string false "YYYY-MM-DD"
// @Param sort query string false "Sort column"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 200 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope of social posts"
// @Router /marketing/social-posts [get]
func (h *SocialHandler) ListPosts(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.SocialPost{})
	if v := c.Query("channel"); v != "" {
		query = query.Where("channel = ?", v)
	}
	if v := strings.TrimSpace(c.Query("q")); v != "" {
		query = query.Where("title ILIKE ? ESCAPE '\\'", utils.LikePattern(v))
	}
	from, to, ok := queryDates(c, "posted_from", "posted_to")
	if !ok {
		return nil
	}
	if from != nil {
		query = query.Where("posted_on >= ?", *from)
	}
	if to != nil {
		query = query.Where("posted_on <= ?", *to)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return utils.Internal(c, "Failed to list social posts")
	}
	posts := []models.SocialPost{}
	query = utils.ApplySort(query, c.Query("sort"), map[string]bool{
		"posted_on": true, "views": true, "saves": true, "shares": true, "title": true,
	}, "-posted_on")
	if err := query.Limit(perPage).Offset(offset).Find(&posts).Error; err != nil {
		return utils.Internal(c, "Failed to list social posts")
	}
	return utils.List(c, posts, page, perPage, total)
}

// CreatePost godoc
// @Summary Record a social post's results (Admin/Sales Manager/Marketing)
// @Description channel, title (its first line, max 300) and posted_on (YYYY-MM-DD) are required; format, url and the counts (whole numbers, default 0) are optional. The same post twice (same URL, or same day and title without one) is 409.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body socialPostForm true "Post and results"
// @Success 201 {object} models.SocialPost
// @Failure 409 {object} map[string]interface{} "Already recorded"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/social-posts [post]
func (h *SocialHandler) CreatePost(c *fiber.Ctx) error {
	return h.savePost(c, &models.SocialPost{}, true)
}

// PatchPost godoc
// @Summary Edit a social post's results (Admin/Sales Manager/Marketing)
// @Description Only the keys sent change.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Social post ID"
// @Param body body socialPostForm true "Fields to change"
// @Success 200 {object} models.SocialPost
// @Failure 404 {object} map[string]interface{} "Post not found"
// @Failure 409 {object} map[string]interface{} "Already recorded"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/social-posts/{id} [patch]
func (h *SocialHandler) PatchPost(c *fiber.Ctx) error {
	var post models.SocialPost
	if err := utils.FindByID(c, h.DB, &post, "Post not found"); err != nil {
		return nil
	}
	return h.savePost(c, &post, false)
}

func (h *SocialHandler) savePost(c *fiber.Ctx, post *models.SocialPost, create bool) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	r := newFieldReader(keys, create)
	readEnum(r, "channel", models.ValidSocialChannels, true, false, &post.Channel)
	r.text("title", 300, true, &post.Title)
	readEnum(r, "format", models.ValidContentFormats, false, true, &post.Format)
	var day *models.DateOnly
	r.date("posted_on", &day)
	switch {
	case day != nil:
		post.PostedOn = *day
	case (create || keys.has("posted_on")) && r.errs["posted_on"] == nil:
		r.fail("posted_on", "required")
	}
	r.link("url", models.ContentMaxURL, &post.URL)
	r.count("views", &post.Views)
	r.count("reach", &post.Reach)
	r.count("likes", &post.Likes)
	r.count("comments", &post.Comments)
	r.count("saves", &post.Saves)
	r.count("shares", &post.Shares)
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	post.MatchKey = socialPostKey(post)
	var same []uint
	if err := h.DB.Model(&models.SocialPost{}).Where("match_key = ? AND id <> ?", post.MatchKey, post.ID).Limit(1).Pluck("id", &same).Error; err != nil {
		return utils.Internal(c, "Failed to save the post")
	}
	if len(same) > 0 {
		field := "title"
		if post.URL != "" {
			field = "url"
		}
		return utils.DuplicateConflict(c, "This post is already recorded", map[string][]string{field: {"duplicate"}}, same)
	}
	if create {
		actorID := middleware.CurrentUserID(c)
		post.CreatedBy = &actorID
	}
	if post.ContentPostID == nil && post.URL != "" {
		board, err := unrecordedPostsByURL(h.DB, post.Channel)
		if err != nil {
			return utils.Internal(c, "Failed to save the post")
		}
		post.ContentPostID = board[postURLKey(post.URL)]
	}
	if err := h.DB.Save(post).Error; err != nil {
		return utils.Internal(c, "Failed to save the post")
	}
	if create {
		return utils.Created(c, post)
	}
	return utils.OK(c, post)
}

// DeletePost godoc
// @Summary Delete a social post's results (Admin/Sales Manager/Marketing)
// @Tags marketing
// @Security BearerAuth
// @Param id path int true "Social post ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Post not found"
// @Router /marketing/social-posts/{id} [delete]
func (h *SocialHandler) DeletePost(c *fiber.Ctx) error {
	var post models.SocialPost
	if err := utils.FindByID(c, h.DB, &post, "Post not found"); err != nil {
		return nil
	}
	if err := h.DB.Delete(&post).Error; err != nil {
		return utils.Internal(c, "Failed to delete the post")
	}
	return utils.NoContent(c)
}

type socialImportForm struct {
	Channel models.SocialChannel         `json:"channel"`
	Rows    []map[string]json.RawMessage `json:"rows" swaggertype:"array,object"`
}

type socialImportSkip struct {
	Row    int    `json:"row"`
	Reason string `json:"reason"`
}

type socialImportResult struct {
	Created int                `json:"created"`
	Updated int                `json:"updated"`
	Skipped []socialImportSkip `json:"skipped"`
}

// readSocialImport parses and bounds an import body, writing the error
// response itself (ok = false).
func readSocialImport(c *fiber.Ctx) (form socialImportForm, ok bool) {
	if err := c.BodyParser(&form); err != nil {
		_ = utils.BadRequest(c, "Invalid request body")
		return form, false
	}
	errs := map[string][]string{}
	if !models.IsValidSocialChannel(form.Channel) {
		errs["channel"] = []string{"invalid"}
	}
	switch {
	case len(form.Rows) == 0:
		errs["rows"] = []string{"required"}
	case len(form.Rows) > maxSocialImportRows:
		errs["rows"] = []string{"too_many"}
	}
	if len(errs) > 0 {
		_ = utils.ValidationError(c, "Validation failed", errs)
		return form, false
	}
	return form, true
}

// importDay reads an import row's date: YYYY-MM-DD or an ISO datetime.
func importDay(s string) (models.DateOnly, bool) {
	if d, err := calendar.Parse(s); err == nil {
		return models.DateOnly(d), true
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04:05.000", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return models.DateOnly(calendar.Day(t)), true
		}
	}
	return models.DateOnly{}, false
}

// importCounts copies a row's count cells onto dst by column name. A missing
// or empty cell keeps the stored number; ok is false for one that isn't a
// number >= 0.
func importCounts(row map[string]json.RawMessage, dst map[string]*int64) (ok bool) {
	for name, target := range dst {
		raw, sent := row[name]
		if !sent || rawString(raw) == "" {
			continue
		}
		v, valid := importSpendAmount(raw)
		if !valid {
			return false
		}
		*target = int64(math.Round(v))
	}
	return true
}

// ImportPosts godoc
// @Summary Import a platform's post export (Admin/Sales Manager/Marketing)
// @Description Body {channel, rows: [{title, date, format, url, views, reach, likes, comments, saves, shares}]}, 1 to 5000 rows. title keeps its first line (max 300 characters); date is YYYY-MM-DD or an ISO datetime; an unknown format is left empty; counts are numbers or numeric strings, an empty cell keeps the stored number. A post already recorded (same URL, or same day and title without one) is updated, so importing the same export again changes nothing. A post whose URL is on a content card's posted post becomes that post's results. All in one transaction. Returns created, updated and skipped [{row (1-based), reason: missing_title | invalid_date | invalid_number}].
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body socialImportForm true "Channel and rows"
// @Success 200 {object} handlers.socialImportResult
// @Failure 422 {object} map[string]interface{} "channel invalid, rows missing or more than 5000"
// @Router /marketing/social-posts/import [post]
func (h *SocialHandler) ImportPosts(c *fiber.Ctx) error {
	form, ok := readSocialImport(c)
	if !ok {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	result := socialImportResult{Skipped: []socialImportSkip{}}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		var stored []models.SocialPost
		if err := tx.Where("channel = ?", form.Channel).Find(&stored).Error; err != nil {
			return err
		}
		byKey := make(map[string]*models.SocialPost, len(stored))
		// byURL catches the same address written another way (?igsh=..., www).
		byURL := map[string]*models.SocialPost{}
		for i := range stored {
			byKey[stored[i].MatchKey] = &stored[i]
			if key := postURLKey(stored[i].URL); key != "" {
				byURL[key] = &stored[i]
			}
		}
		board, err := unrecordedPostsByURL(tx, form.Channel)
		if err != nil {
			return err
		}
		for i, row := range form.Rows {
			skip := func(reason string) {
				result.Skipped = append(result.Skipped, socialImportSkip{Row: i + 1, Reason: reason})
			}
			post := models.SocialPost{Channel: form.Channel, Title: firstLine(rawString(row["title"]), 300), CreatedBy: &actorID}
			if post.Title == "" {
				skip("missing_title")
				continue
			}
			day, valid := importDay(rawString(row["date"]))
			if !valid {
				skip("invalid_date")
				continue
			}
			post.PostedOn = day
			if v := rawString(row["url"]); isWebURL(v) && len(v) <= models.ContentMaxURL {
				post.URL = v
			}
			post.MatchKey = socialPostKey(&post)
			urlKey := postURLKey(post.URL)
			known, exists := byKey[post.MatchKey]
			if !exists && urlKey != "" {
				known, exists = byURL[urlKey]
			}
			if exists {
				title := post.Title
				post = *known
				post.Title, post.PostedOn = title, day
				if post.URL == "" {
					// Its key is the day and title: keep it in step with them.
					post.MatchKey = socialPostKey(&post)
				}
			}
			if post.ContentPostID == nil && urlKey != "" && board[urlKey] != nil {
				post.ContentPostID = board[urlKey]
				delete(board, urlKey)
			}
			if f := models.ContentFormat(strings.ToLower(rawString(row["format"]))); models.IsValidContentFormat(f) {
				post.Format = f
			}
			if !importCounts(row, map[string]*int64{
				"views": &post.Views, "reach": &post.Reach, "likes": &post.Likes,
				"comments": &post.Comments, "saves": &post.Saves, "shares": &post.Shares,
			}) {
				skip("invalid_number")
				continue
			}
			if err := tx.Save(&post).Error; err != nil {
				return err
			}
			if exists {
				result.Updated++
			} else {
				result.Created++
			}
			saved := post
			byKey[post.MatchKey] = &saved
			if urlKey != "" {
				byURL[urlKey] = &saved
			}
		}
		return utils.WriteAuditLog(tx, "social_posts", 0, "imported", nil,
			models.JSONMap{"channel": form.Channel, "created": result.Created, "updated": result.Updated}, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to import posts")
	}
	return utils.OK(c, result)
}

// socialStatForm documents the daily totals body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type socialStatForm struct {
	Channel      string `json:"channel"`
	Day          string `json:"day"`
	Views        int64  `json:"views"`
	Reach        int64  `json:"reach"`
	Engagements  int64  `json:"engagements"`
	Shares       int64  `json:"shares"`
	NewFollowers int64  `json:"new_followers"`
	Followers    *int64 `json:"followers"`
}

// ListStats godoc
// @Summary List daily account totals (Admin/Sales Manager/Marketing)
// @Description Paginated, newest day first. Filters: channel, day_from/day_to (YYYY-MM-DD).
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param channel query string false "instagram, tiktok, youtube or facebook"
// @Param day_from query string false "YYYY-MM-DD"
// @Param day_to query string false "YYYY-MM-DD"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 200 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope of daily totals"
// @Router /marketing/social-stats [get]
func (h *SocialHandler) ListStats(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.SocialDailyStat{})
	if v := c.Query("channel"); v != "" {
		query = query.Where("channel = ?", v)
	}
	from, to, ok := queryDates(c, "day_from", "day_to")
	if !ok {
		return nil
	}
	if from != nil {
		query = query.Where("day >= ?", *from)
	}
	if to != nil {
		query = query.Where("day <= ?", *to)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return utils.Internal(c, "Failed to list daily totals")
	}
	rows := []models.SocialDailyStat{}
	if err := query.Order("day DESC, channel, id").Limit(perPage).Offset(offset).Find(&rows).Error; err != nil {
		return utils.Internal(c, "Failed to list daily totals")
	}
	return utils.List(c, rows, page, perPage, total)
}

// UpsertStat godoc
// @Summary Set an account's totals for a day (Admin/Sales Manager/Marketing)
// @Description channel and day (YYYY-MM-DD, not in the future) are required. Creates that day's row or changes the numbers sent, keeping the others. followers is the account's total that day (null = not recorded).
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body socialStatForm true "Totals"
// @Success 200 {object} models.SocialDailyStat
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/social-stats [put]
func (h *SocialHandler) UpsertStat(c *fiber.Ctx) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	r := newFieldReader(keys, true)
	var channel models.SocialChannel
	readEnum(r, "channel", models.ValidSocialChannels, true, false, &channel)
	var day *models.DateOnly
	r.date("day", &day)
	switch {
	case r.errs["day"] != nil:
	case day == nil:
		r.fail("day", "required")
	case day.Time().After(calendar.Today(time.Now())):
		r.fail("day", "in_future")
	}
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	row := models.SocialDailyStat{Channel: channel, Day: *day}
	if err := h.DB.Where("channel = ? AND day = ?", channel, *day).Limit(1).Find(&row).Error; err != nil {
		return utils.Internal(c, "Failed to save daily totals")
	}
	r.count("views", &row.Views)
	r.count("reach", &row.Reach)
	r.count("engagements", &row.Engagements)
	r.count("shares", &row.Shares)
	r.count("new_followers", &row.NewFollowers)
	r.optionalCount("followers", &row.Followers)
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	if err := h.DB.Save(&row).Error; err != nil {
		return utils.Internal(c, "Failed to save daily totals")
	}
	return utils.OK(c, row)
}

// DeleteStat godoc
// @Summary Delete a day's totals (Admin/Sales Manager/Marketing)
// @Tags marketing
// @Security BearerAuth
// @Param id path int true "Row ID"
// @Success 204 "No Content"
// @Failure 404 {object} map[string]interface{} "Not found"
// @Router /marketing/social-stats/{id} [delete]
func (h *SocialHandler) DeleteStat(c *fiber.Ctx) error {
	var row models.SocialDailyStat
	if err := utils.FindByID(c, h.DB, &row, "Daily totals not found"); err != nil {
		return nil
	}
	if err := h.DB.Delete(&row).Error; err != nil {
		return utils.Internal(c, "Failed to delete daily totals")
	}
	return utils.NoContent(c)
}

// ImportStats godoc
// @Summary Import a platform's daily export (Admin/Sales Manager/Marketing)
// @Description Body {channel, rows: [{date, views, reach, engagements, shares, new_followers, followers}]}, 1 to 5000 rows, one per day. A day already recorded is updated; an empty cell keeps the stored number. Same result shape and rules as the post import; skipped reasons: invalid_date (also a future day) | invalid_number.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body socialImportForm true "Channel and rows"
// @Success 200 {object} handlers.socialImportResult
// @Failure 422 {object} map[string]interface{} "channel invalid, rows missing or more than 5000"
// @Router /marketing/social-stats/import [post]
func (h *SocialHandler) ImportStats(c *fiber.Ctx) error {
	form, ok := readSocialImport(c)
	if !ok {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	today := calendar.Today(time.Now())
	result := socialImportResult{Skipped: []socialImportSkip{}}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		var stored []models.SocialDailyStat
		if err := tx.Where("channel = ?", form.Channel).Find(&stored).Error; err != nil {
			return err
		}
		byDay := make(map[string]models.SocialDailyStat, len(stored))
		for _, s := range stored {
			byDay[s.Day.Time().Format("2006-01-02")] = s
		}
		for i, raw := range form.Rows {
			day, valid := importDay(rawString(raw["date"]))
			if !valid || day.Time().After(today) {
				result.Skipped = append(result.Skipped, socialImportSkip{Row: i + 1, Reason: "invalid_date"})
				continue
			}
			key := day.Time().Format("2006-01-02")
			row, exists := byDay[key]
			if !exists {
				row = models.SocialDailyStat{Channel: form.Channel, Day: day}
			}
			followers := int64(-1)
			if !importCounts(raw, map[string]*int64{
				"views": &row.Views, "reach": &row.Reach, "engagements": &row.Engagements,
				"shares": &row.Shares, "new_followers": &row.NewFollowers, "followers": &followers,
			}) {
				result.Skipped = append(result.Skipped, socialImportSkip{Row: i + 1, Reason: "invalid_number"})
				continue
			}
			if followers >= 0 {
				row.Followers = &followers
			}
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
			if exists {
				result.Updated++
			} else {
				result.Created++
			}
			byDay[key] = row
		}
		return utils.WriteAuditLog(tx, "social_stats", 0, "imported", nil,
			models.JSONMap{"channel": form.Channel, "created": result.Created, "updated": result.Updated}, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to import daily totals")
	}
	return utils.OK(c, result)
}

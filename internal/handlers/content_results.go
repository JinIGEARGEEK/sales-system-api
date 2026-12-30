package handlers

import (
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/marketing"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// A posted content post's results. They live on the SocialPost behind it
// (SocialPost.ContentPostID), so the numbers are entered once, on the card or
// by import, and Analytics and the hook library read the same row.

// contentResultsForm documents the results body.
//
//nolint:unused // referenced only by the swagger @Param annotations
type contentResultsForm struct {
	Views    int64  `json:"views"`
	Reach    int64  `json:"reach"`
	Likes    int64  `json:"likes"`
	Comments int64  `json:"comments"`
	Saves    int64  `json:"saves"`
	Shares   int64  `json:"shares"`
	PostURL  string `json:"post_url"`
}

// resultsDuePosts are the live cards' posts whose numbers are due: the SQL
// side of marketing.ResultsDue.
func resultsDuePosts(db *gorm.DB, now time.Time) *gorm.DB {
	from, to := marketing.ResultsDueWindow(now)
	return db.Model(&models.ContentPost{}).
		Joins("JOIN content_cards c ON c.id = content_posts.card_id AND c.deleted_at IS NULL").
		Where("content_posts.status = ? AND content_posts.posted_at BETWEEN ? AND ?", models.ContentPostPosted, from, to).
		Where("NOT EXISTS (SELECT 1 FROM social_posts s WHERE s.content_post_id = content_posts.id)")
}

// fillPostResults sets Results and ResultsDue on posts, one query for all.
func fillPostResults(db *gorm.DB, posts []models.ContentPost) error {
	if len(posts) == 0 {
		return nil
	}
	ids := make([]uint, len(posts))
	for i := range posts {
		ids[i] = posts[i].ID
	}
	var rows []models.SocialPost
	if err := db.Where("content_post_id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	byPost := make(map[uint]*models.ContentPostResults, len(rows))
	for _, s := range rows {
		byPost[*s.ContentPostID] = &models.ContentPostResults{
			SocialPostID: s.ID, Views: s.Views, Reach: s.Reach, Likes: s.Likes,
			Comments: s.Comments, Saves: s.Saves, Shares: s.Shares, UpdatedAt: s.UpdatedAt,
		}
	}
	now := time.Now()
	for i := range posts {
		posts[i].Results = byPost[posts[i].ID]
		posts[i].ResultsDue = marketing.ResultsDue(posts[i], now)
	}
	return nil
}

// postURLKey reduces a post's address to what identifies it: host and path,
// plus the id some platforms keep in the query. Sharing tags (?igsh=...), www
// and a trailing slash don't matter. "" when it doesn't name a post.
func postURLKey(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."), "m.")
	id := strings.TrimRight(u.Path, "/")
	query := u.Query()
	for _, name := range []string{"v", "story_fbid", "fbid"} {
		if v := query.Get(name); v != "" {
			id += "?" + name + "=" + v
		}
	}
	if id == "" {
		return ""
	}
	return host + id
}

// unrecordedPostsByURL maps postURLKey to the live posted content posts of
// channel that have no results yet, so a typed-in or imported result finds
// its card.
func unrecordedPostsByURL(db *gorm.DB, channel models.SocialChannel) (map[string]*uint, error) {
	var posts []models.ContentPost
	err := db.Select("content_posts.id", "content_posts.post_url").
		Joins("JOIN content_cards c ON c.id = content_posts.card_id AND c.deleted_at IS NULL").
		Where("content_posts.channel = ? AND content_posts.status = ? AND content_posts.post_url <> ''", channel, models.ContentPostPosted).
		Where("NOT EXISTS (SELECT 1 FROM social_posts s WHERE s.content_post_id = content_posts.id)").
		Find(&posts).Error
	byURL := make(map[string]*uint, len(posts))
	for i := range posts {
		if key := postURLKey(posts[i].PostURL); key != "" {
			byURL[key] = &posts[i].ID
		}
	}
	return byURL, err
}

// findPostResults is the SocialPost post's results go on: the linked one,
// else an unlinked one with the same address, else a new one.
func findPostResults(db *gorm.DB, card models.ContentCard, post models.ContentPost) (models.SocialPost, error) {
	var linked []models.SocialPost
	if err := db.Where("content_post_id = ?", post.ID).Limit(1).Find(&linked).Error; err != nil {
		return models.SocialPost{}, err
	}
	if len(linked) > 0 {
		return linked[0], nil
	}
	if key := postURLKey(post.PostURL); key != "" {
		var rows []models.SocialPost
		if err := db.Where("channel = ? AND url <> '' AND content_post_id IS NULL", post.Channel).Find(&rows).Error; err != nil {
			return models.SocialPost{}, err
		}
		for _, s := range rows {
			if postURLKey(s.URL) == key {
				return s, nil
			}
		}
	}
	day := post.PostDate
	if post.PostedAt != nil {
		day = models.DateOnly(calendar.Day(post.PostedAt.In(time.Local)))
	}
	title := card.Title
	if card.SelectedHook < len(card.HookOptions) {
		title = card.HookOptions[card.SelectedHook]
	}
	return models.SocialPost{Channel: post.Channel, Title: title, Format: card.Format, PostedOn: day}, nil
}

// SaveResults godoc
// @Summary Record a posted post's results on its card (Admin/Sales Manager/Marketing)
// @Description Body: views, reach, likes, comments, saves, shares (whole numbers; one left out keeps the stored number, 0 at first; views is required the first time), and optionally post_url. The numbers are kept as the post's social post (GET /marketing/social-posts), so Analytics shows them without a second entry; an imported row with the same address is reused. Returns the card. 409 when the post isn't marked as posted, or its address is already recorded for another card.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Post ID"
// @Param body body contentResultsForm true "Results"
// @Success 200 {object} models.ContentCard
// @Failure 404 {object} map[string]interface{} "Post not found"
// @Failure 409 {object} map[string]interface{} "Not posted yet, or recorded for another card"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/posts/{id}/results [put]
func (h *ContentHandler) SaveResults(c *fiber.Ctx) error {
	var post models.ContentPost
	if err := utils.FindByID(c, h.DB, &post, "Post not found"); err != nil {
		return nil
	}
	cards := make([]models.ContentCard, 1)
	if err := h.DB.First(&cards[0], post.CardID).Error; err != nil {
		return utils.NotFound(c, "Post not found")
	}
	if post.Status != models.ContentPostPosted {
		return utils.Conflict(c, "This post isn't marked as posted")
	}
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	r := newFieldReader(keys, false)
	address := post.PostURL
	r.link("post_url", models.ContentMaxURL, &post.PostURL)
	results, err := findPostResults(h.DB, cards[0], post)
	if err != nil {
		return utils.Internal(c, "Failed to save the results")
	}
	if results.ID == 0 && !keys.has("views") {
		r.fail("views", "required")
	}
	r.count("views", &results.Views)
	r.count("reach", &results.Reach)
	r.count("likes", &results.Likes)
	r.count("comments", &results.Comments)
	r.count("saves", &results.Saves)
	r.count("shares", &results.Shares)
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	if results.URL == "" || address != post.PostURL {
		results.URL = post.PostURL
	}
	if utf8.RuneCountInString(results.Title) > 300 {
		results.Title = string([]rune(results.Title)[:300])
	}
	results.ContentPostID = &post.ID
	results.MatchKey = socialPostKey(&results)
	var same []models.SocialPost
	if err := h.DB.Where("match_key = ? AND id <> ?", results.MatchKey, results.ID).Limit(1).Find(&same).Error; err != nil {
		return utils.Internal(c, "Failed to save the results")
	}
	if len(same) > 0 {
		if results.ID != 0 || same[0].ContentPostID != nil {
			return utils.Conflict(c, "This post is already recorded")
		}
		// The same day and first line, recorded before without an address.
		results.ID, results.CreatedBy, results.CreatedAt = same[0].ID, same[0].CreatedBy, same[0].CreatedAt
	}
	actorID := middleware.CurrentUserID(c)
	if results.CreatedBy == nil {
		results.CreatedBy = &actorID
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if address != post.PostURL {
			if err := tx.Model(&post).Update("post_url", post.PostURL).Error; err != nil {
				return err
			}
		}
		if err := tx.Save(&results).Error; err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityContentCard, post.CardID, "results_saved", nil,
			models.JSONMap{"channel": post.Channel, "views": results.Views}, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to save the results")
	}
	if err := fillContentCards(h.DB, cards); err != nil {
		return utils.Internal(c, "Failed to load content")
	}
	return utils.OK(c, cards[0])
}

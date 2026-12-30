package handlers

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/contentalert"
	"github.com/igeargeek/sales-system-api/internal/marketing"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// The schedule of a content card: one slot per channel. Nothing is published
// from here; the team posts by hand and marks each slot.

var clockRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

type contentSlotForm struct {
	Channel  models.SocialChannel `json:"channel"`
	PostDate string               `json:"post_date"`
	PostTime string               `json:"post_time"`
}

type contentScheduleForm struct {
	Posts    []contentSlotForm `json:"posts"`
	Captions json.RawMessage   `json:"captions" swaggertype:"object"`
}

type contentPostForm struct {
	Status        models.ContentPostStatus `json:"status"`
	PostDate      *string                  `json:"post_date"`
	PostTime      *string                  `json:"post_time"`
	PostURL       *string                  `json:"post_url"`
	FailureReason *string                  `json:"failure_reason"`
}

// parseSlot reads a slot's date and time. code is "" when it is a valid
// moment that hasn't passed (server-local), else invalid or in_past.
func parseSlot(date, clock string, now time.Time) (day models.DateOnly, code string) {
	d, err := calendar.Parse(date)
	if err != nil || !clockRe.MatchString(clock) {
		return day, "invalid"
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", d.Format("2006-01-02")+" "+clock, time.Local)
	if err != nil {
		return day, "invalid"
	}
	if at.Before(now) {
		return models.DateOnly(d), "in_past"
	}
	return models.DateOnly(d), ""
}

// settleCard re-derives card's stage and due date from its posts and saves
// it, writing the move when the stage changed.
func settleCard(tx *gorm.DB, card *models.ContentCard, settings models.MarketingSettings, actorID uint) error {
	from := card.Stage
	if to := marketing.SettledStage(card.Posts); to != from {
		enterStage(card, to, settings, false)
		if to == models.ContentStagePosted {
			if err := addNextRepeat(tx, card, settings, actorID); err != nil {
				return err
			}
		}
	} else {
		card.DueDate = marketing.DueDate(card.Stage, card.Format, settings.StageDays, card.Posts, calendar.Today(time.Now()))
	}
	card.UpdatedBy = &actorID
	if err := tx.Save(card).Error; err != nil {
		return err
	}
	if card.Stage == from {
		return nil
	}
	return writeContentMove(tx, *card, from, actorID)
}

// addNextRepeat adds the next piece of a repeating card that has just been
// posted: at Script, starting from the same text, for a marketer to finish.
// The repeat moves on to the new card, so undoing a post and marking it again
// never adds two.
func addNextRepeat(tx *gorm.DB, card *models.ContentCard, settings models.MarketingSettings, actorID uint) error {
	if card.Repeat == models.ContentRepeatNone || card.Repeat == "" {
		return nil
	}
	owners, err := contentalert.Owners(tx, []models.ContentCard{*card}, models.MarketingRoles)
	if err != nil {
		return err
	}
	assignees := owners[card.ID]
	if len(assignees) > models.ContentMaxAssignees {
		assignees = assignees[:models.ContentMaxAssignees]
	}
	posted := calendar.Today(time.Now())
	for _, p := range card.Posts {
		if p.Status == models.ContentPostPosted && p.PostDate.Time().Before(posted) {
			posted = p.PostDate.Time()
		}
	}
	next := models.ContentCard{
		Title: card.Title, Format: card.Format, Source: card.Source, Note: card.Note,
		HookOptions: append(pq.StringArray{}, card.HookOptions...), SelectedHook: card.SelectedHook, Script: card.Script,
		Stage: models.ContentStageIdea, IdeaStatus: models.ContentIdeaNew, Repeat: card.Repeat, AssigneeIDs: assignees,
	}
	next.CreatedBy = &actorID
	if len(assignees) > 0 {
		next.CreatedBy = &assignees[0]
	}
	enterStage(&next, models.ContentStageScript, settings, true)
	due := models.DateOnly(marketing.RepeatDue(posted, card.Repeat, card.Format, settings.StageDays, calendar.Today(time.Now())))
	next.DueDate = &due
	if err := tx.Create(&next).Error; err != nil {
		return err
	}
	after := contentSnapshot(next)
	after["repeated_from"] = card.ID
	if err := utils.WriteAuditLog(tx, entityContentCard, next.ID, "created", nil, after, actorID); err != nil {
		return err
	}
	card.Repeat = models.ContentRepeatNone
	return saveContentAssignees(tx, next, []uint{}, actorID, false)
}

// Schedule godoc
// @Summary Set when and where a content card is posted (Admin/Sales Manager/Marketing)
// @Description Body {posts: [{channel, post_date: YYYY-MM-DD, post_time: HH:MM}], captions?: {channel: text}}: the whole plan, at least one channel, each once. The card must be ready, scheduled or posted (409 otherwise). A channel left out is cancelled unless it is already posted; a failed one gets its new slot. 422 error.fields: posts required/invalid/duplicate, posts.<channel> invalid, in_past (server time) or already_posted. The card moves to scheduled, due on its first post date. The CRM never publishes: mark each post with PATCH /marketing/posts/{id}.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Card ID"
// @Param body body contentScheduleForm true "Schedule"
// @Success 200 {object} models.ContentCard
// @Failure 404 {object} map[string]interface{} "Content not found"
// @Failure 409 {object} map[string]interface{} "The card isn't ready to schedule"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/contents/{id}/schedule [put]
func (h *ContentHandler) Schedule(c *fiber.Ctx) error {
	card, ok := h.loadContentCard(c)
	if !ok {
		return nil
	}
	var form contentScheduleForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if !slices.Contains([]models.ContentStage{models.ContentStageReady, models.ContentStageScheduled, models.ContentStagePosted}, card.Stage) {
		return utils.Conflict(c, "This content isn't ready to schedule")
	}
	settings, err := loadMarketingSettings(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to load marketing settings")
	}

	errs := map[string][]string{}
	if len(form.Posts) == 0 {
		errs["posts"] = []string{"required"}
	}
	if len(form.Captions) > 0 {
		if captions, code := parseCaptions(form.Captions); code != "" {
			errs["captions"] = []string{code}
		} else {
			card.Captions = captions
		}
	}
	stored := map[models.SocialChannel]*models.ContentPost{}
	for i := range card.Posts {
		stored[card.Posts[i].Channel] = &card.Posts[i]
	}
	now := time.Now()
	plan := map[models.SocialChannel]models.ContentPost{}
	for _, p := range form.Posts {
		if !models.IsValidSocialChannel(p.Channel) {
			errs["posts"] = []string{"invalid"}
			continue
		}
		if _, dup := plan[p.Channel]; dup {
			errs["posts"] = []string{"duplicate"}
			continue
		}
		key := "posts." + string(p.Channel)
		old := stored[p.Channel]
		if old != nil && old.Status == models.ContentPostPosted {
			errs[key] = []string{"already_posted"}
			continue
		}
		day, code := parseSlot(p.PostDate, p.PostTime, now)
		if code == "in_past" && old != nil && old.Status == models.ContentPostScheduled &&
			old.PostTime == p.PostTime && old.PostDate.Time().Equal(day.Time()) {
			// Saving the plan again must not trip over a slot that has just
			// passed and nobody touched.
			code = ""
		}
		if code != "" {
			errs[key] = []string{code}
			continue
		}
		slot := models.ContentPost{CardID: card.ID, Channel: p.Channel}
		if old != nil {
			slot = *old
		}
		slot.PostDate, slot.PostTime = day, p.PostTime
		slot.Status, slot.FailureReason = models.ContentPostScheduled, ""
		plan[p.Channel] = slot
	}
	if len(errs) > 0 {
		return utils.ValidationError(c, "Validation failed", errs)
	}

	actorID := middleware.CurrentUserID(c)
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		slots := []models.JSONMap{}
		for _, ch := range models.ValidSocialChannels {
			slot, wanted := plan[ch]
			old := stored[ch]
			switch {
			case wanted:
				if err := tx.Save(&slot).Error; err != nil {
					return err
				}
				slots = append(slots, models.JSONMap{"channel": ch, "post_date": slot.PostDate, "post_time": slot.PostTime})
			case old != nil && (old.Status == models.ContentPostScheduled || old.Status == models.ContentPostFailed):
				if err := tx.Model(old).Update("status", models.ContentPostCancelled).Error; err != nil {
					return err
				}
			}
		}
		if err := reloadContentPosts(tx, &card); err != nil {
			return err
		}
		if err := utils.WriteAuditLog(tx, entityContentCard, card.ID, "scheduled", nil, models.JSONMap{"posts": slots}, actorID); err != nil {
			return err
		}
		return settleCard(tx, &card, settings, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to schedule content")
	}
	return utils.OK(c, card)
}

func reloadContentPosts(tx *gorm.DB, card *models.ContentCard) error {
	card.Posts = []models.ContentPost{}
	if err := tx.Where("card_id = ?", card.ID).Order("post_date, post_time, id").Find(&card.Posts).Error; err != nil {
		return err
	}
	return fillPostResults(tx, card.Posts)
}

// CancelSchedule godoc
// @Summary Call off a content card's schedule (Admin/Sales Manager/Marketing)
// @Description Every post still scheduled or failed becomes cancelled. With nothing posted yet the card goes back to ready, otherwise it ends up in posted. 409 when the card isn't scheduled.
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param id path int true "Card ID"
// @Success 200 {object} models.ContentCard
// @Failure 404 {object} map[string]interface{} "Content not found"
// @Failure 409 {object} map[string]interface{} "The card isn't scheduled"
// @Router /marketing/contents/{id}/schedule [delete]
func (h *ContentHandler) CancelSchedule(c *fiber.Ctx) error {
	card, ok := h.loadContentCard(c)
	if !ok {
		return nil
	}
	if card.Stage != models.ContentStageScheduled {
		return utils.Conflict(c, "This content isn't scheduled")
	}
	settings, err := loadMarketingSettings(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to load marketing settings")
	}
	actorID := middleware.CurrentUserID(c)
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.ContentPost{}).
			Where("card_id = ? AND status IN ?", card.ID, []models.ContentPostStatus{models.ContentPostScheduled, models.ContentPostFailed}).
			Update("status", models.ContentPostCancelled).Error; err != nil {
			return err
		}
		if err := reloadContentPosts(tx, &card); err != nil {
			return err
		}
		if err := utils.WriteAuditLog(tx, entityContentCard, card.ID, "schedule_cancelled", nil, nil, actorID); err != nil {
			return err
		}
		return settleCard(tx, &card, settings, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to cancel the schedule")
	}
	return utils.OK(c, card)
}

// PatchPost godoc
// @Summary Mark a scheduled post, or edit it (Admin/Sales Manager/Marketing)
// @Description Body, all optional: status posted (stamps posted_at; post_url may come with it), failed (failure_reason, max 300) or scheduled (a failed post needs a new post_date and post_time that haven't passed; a posted one is put back, for a wrong click). Without a status it edits post_url, or a scheduled post's date and time. The card follows its posts: scheduled while any is to go out, posted once the rest is settled and at least one is out. The first post of an idea sent in by Sales alerts its sender (content_request_posted). A card that repeats gets its next one added at script when it becomes posted, and its own repeat goes back to none. Returns the card. 409 for a cancelled post.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Post ID"
// @Param body body contentPostForm true "Changes"
// @Success 200 {object} models.ContentCard
// @Failure 404 {object} map[string]interface{} "Post not found"
// @Failure 409 {object} map[string]interface{} "The post was cancelled"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/posts/{id} [patch]
func (h *ContentHandler) PatchPost(c *fiber.Ctx) error {
	var post models.ContentPost
	if err := utils.FindByID(c, h.DB, &post, "Post not found"); err != nil {
		return nil
	}
	cards := make([]models.ContentCard, 1)
	if err := h.DB.First(&cards[0], post.CardID).Error; err != nil {
		return utils.NotFound(c, "Post not found")
	}
	if err := fillContentCards(h.DB, cards); err != nil {
		return utils.Internal(c, "Failed to load content")
	}
	card := cards[0]
	var form contentPostForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if post.Status == models.ContentPostCancelled {
		return utils.Conflict(c, "This post was cancelled")
	}

	was := post.Status
	next := was
	errs := map[string][]string{}
	if form.Status != "" {
		next = form.Status
		if !slices.Contains(models.ValidContentPostStatuses, next) || next == models.ContentPostCancelled {
			errs["status"] = []string{"invalid"}
		}
	}
	if form.PostURL != nil {
		v := strings.TrimSpace(*form.PostURL)
		switch {
		case utf8.RuneCountInString(v) > models.ContentMaxURL:
			errs["post_url"] = []string{"too_long"}
		case v != "" && !isWebURL(v):
			errs["post_url"] = []string{"invalid"}
		default:
			post.PostURL = v
		}
	}
	retry := was == models.ContentPostFailed && next == models.ContentPostScheduled
	movesSlot := form.PostDate != nil || form.PostTime != nil
	if retry || (movesSlot && next == models.ContentPostScheduled) {
		date, clock := post.PostDate.Time().Format("2006-01-02"), post.PostTime
		if form.PostDate != nil {
			date = *form.PostDate
		}
		if form.PostTime != nil {
			clock = *form.PostTime
		}
		if day, code := parseSlot(date, clock, time.Now()); code != "" {
			errs["post_date"] = []string{code}
		} else {
			post.PostDate, post.PostTime = day, clock
		}
	}
	action := ""
	details := models.JSONMap{"channel": post.Channel}
	switch {
	case next == models.ContentPostPosted && was != next:
		now := time.Now().Truncate(time.Microsecond)
		post.PostedAt, post.FailureReason = &now, ""
		action = "post_posted"
		if post.PostURL != "" {
			details["post_url"] = post.PostURL
		}
	case next == models.ContentPostFailed:
		if form.FailureReason != nil {
			v := strings.TrimSpace(*form.FailureReason)
			if utf8.RuneCountInString(v) > models.ContentMaxReason {
				errs["failure_reason"] = []string{"too_long"}
			}
			post.FailureReason = v
		}
		post.PostedAt = nil
		if was != next {
			action = "post_failed"
			details["reason"] = post.FailureReason
		}
	case next == models.ContentPostScheduled:
		post.PostedAt, post.FailureReason = nil, ""
		if was != next || movesSlot {
			action = "post_rescheduled"
			details["post_date"], details["post_time"] = post.PostDate, post.PostTime
		}
	}
	if len(errs) > 0 {
		return utils.ValidationError(c, "Validation failed", errs)
	}
	post.Status = next

	settings, err := loadMarketingSettings(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to load marketing settings")
	}
	actorID := middleware.CurrentUserID(c)
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&post).Error; err != nil {
			return err
		}
		if err := reloadContentPosts(tx, &card); err != nil {
			return err
		}
		if action != "" {
			if err := utils.WriteAuditLog(tx, entityContentCard, card.ID, action, nil, details, actorID); err != nil {
				return err
			}
		}
		if action == "post_posted" {
			if err := notifyRequestPosted(tx, card, actorID); err != nil {
				return err
			}
		}
		return settleCard(tx, &card, settings, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to update the post")
	}
	return utils.OK(c, card)
}

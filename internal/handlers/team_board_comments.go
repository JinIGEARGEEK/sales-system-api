package handlers

import (
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

const (
	entityTeamBoardComment = "team_board_comment"
)

// notifyTeamCardAssigned tells each newly added assignee (never the actor)
// that a card is theirs. Users who stay on a card are not in added.
func notifyTeamCardAssigned(tx *gorm.DB, card models.TeamBoardCard, added []uint, actorID uint) error {
	cardID, actor := card.ID, actorID
	rows := make([]models.Notification, 0, len(added))
	for _, id := range added {
		if id == actorID {
			continue
		}
		rows = append(rows, models.Notification{
			UserID: id, Kind: models.NotificationKindTeamCardAssigned,
			TeamCardID: &cardID, ActorID: &actor, Title: card.Title,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	return tx.Create(&rows).Error
}

// notifyTeamCardMentions writes one team_card_mention per mentioned user.
func notifyTeamCardMentions(tx *gorm.DB, card models.TeamBoardCard, body string, users []models.User, actorID uint) error {
	if len(users) == 0 {
		return nil
	}
	cardID, actor := card.ID, actorID
	rows := make([]models.Notification, 0, len(users))
	for _, u := range users {
		rows = append(rows, models.Notification{
			UserID: u.ID, Kind: models.NotificationKindTeamCardMention, TeamCardID: &cardID, ActorID: &actor,
			Title: card.Title, Body: mentionExcerpt(body),
		})
	}
	return tx.Create(&rows).Error
}

// TeamBoardCommentHandler serves a Team Board card's comments.
type TeamBoardCommentHandler struct {
	DB *gorm.DB
}

func NewTeamBoardCommentHandler(db *gorm.DB) *TeamBoardCommentHandler {
	return &TeamBoardCommentHandler{DB: db}
}

type teamBoardCommentForm struct {
	Body             string `json:"body"`
	MentionedUserIDs []uint `json:"mentioned_user_ids"`
}

// validate trims the body and returns the 422 fields (nil when valid).
func (f *teamBoardCommentForm) validate() map[string][]string {
	// The body is rich text: sanitized HTML or legacy plain text. The limits
	// are the raw HTML cap and the plain-text rendering's length.
	if len(f.Body) > utils.MaxRichTextBytes {
		return map[string][]string{"body": {"too_long"}}
	}
	f.Body = strings.TrimSpace(utils.SanitizeRichText(strings.TrimSpace(f.Body)))
	switch {
	case utils.RichTextIsEmpty(f.Body):
		return map[string][]string{"body": {"required"}}
	case utf8.RuneCountInString(utils.HTMLToText(f.Body)) > models.TeamBoardMaxCommentLen:
		return map[string][]string{"body": {"too_long"}}
	}
	return nil
}

// List godoc
// @Summary List a Team Board card's comments
// @Description Oldest first, paginated envelope, per_page up to 200 (default 20). Any authenticated role.
// @Tags team-board
// @Security BearerAuth
// @Produce json
// @Param id path int true "Card ID"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 200 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope of comments"
// @Failure 404 {object} map[string]interface{} "Card not found"
// @Router /team-board/cards/{id}/comments [get]
func (h *TeamBoardCommentHandler) List(c *fiber.Ctx) error {
	var card models.TeamBoardCard
	if err := utils.FindByID(c, h.DB, &card, "Card not found"); err != nil {
		return nil
	}
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.TeamBoardComment{}).Where("card_id = ?", card.ID)
	var total int64
	query.Count(&total)
	var comments []models.TeamBoardComment
	if err := query.Order("created_at ASC, id ASC").Limit(perPage).Offset(offset).Find(&comments).Error; err != nil {
		return utils.Internal(c, "Failed to list comments")
	}
	return utils.List(c, comments, page, perPage, total)
}

// Create godoc
// @Summary Comment on a Team Board card
// @Description Body {body (required; sanitized HTML or legacy plain text, max 4000 characters of its plain-text rendering and 20000 raw bytes), mentioned_user_ids? (omitted: taken from <span data-mention="id"> in the body)}. @mentions work like Activity notes (mentions.go): an id counts only while its user is active, is not the author and "@First Last" is still in the body; each is notified (team_card_mention). 201 with the comment. Any authenticated role.
// @Tags team-board
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Card ID"
// @Param body body teamBoardCommentForm true "Comment"
// @Success 201 {object} models.TeamBoardComment
// @Failure 404 {object} map[string]interface{} "Card not found"
// @Failure 422 {object} map[string]interface{} "body required/too_long"
// @Router /team-board/cards/{id}/comments [post]
func (h *TeamBoardCommentHandler) Create(c *fiber.Ctx) error {
	var card models.TeamBoardCard
	if err := utils.FindByID(c, h.DB, &card, "Card not found"); err != nil {
		return nil
	}
	var form teamBoardCommentForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if fields := form.validate(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	actorID := middleware.CurrentUserID(c)
	mentioned, err := resolveMentions(h.DB, form.Body, form.MentionedUserIDs, actorID)
	if err != nil {
		return utils.Internal(c, "Failed to resolve mentions")
	}
	comment := models.TeamBoardComment{CardID: card.ID, Body: form.Body, AuthorID: actorID, MentionedUserIDs: pq.Int64Array{}}
	for _, u := range mentioned {
		comment.MentionedUserIDs = append(comment.MentionedUserIDs, int64(u.ID))
	}
	comment.CreatedBy = &actorID
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&comment).Error; err != nil {
			return err
		}
		if err := utils.WriteAuditLog(tx, entityTeamBoardComment, comment.ID, "created", nil, models.JSONMap{"card_id": card.ID}, actorID); err != nil {
			return err
		}
		return notifyTeamCardMentions(tx, card, comment.Body, mentioned, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to create comment")
	}
	return utils.Created(c, comment)
}

// Update godoc
// @Summary Edit a Team Board comment (author only)
// @Description Body {body, mentioned_user_ids?}. Only the author may edit (403 otherwise). Mentions are re-resolved against the new body; only a user the comment did not already mention is notified.
// @Tags team-board
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Comment ID"
// @Param body body teamBoardCommentForm true "Comment"
// @Success 200 {object} models.TeamBoardComment
// @Failure 403 {object} map[string]interface{} "Not the author"
// @Failure 404 {object} map[string]interface{} "Comment not found"
// @Failure 422 {object} map[string]interface{} "body required/too_long"
// @Router /team-board/comments/{id} [put]
func (h *TeamBoardCommentHandler) Update(c *fiber.Ctx) error {
	var comment models.TeamBoardComment
	if err := utils.FindByID(c, h.DB, &comment, "Comment not found"); err != nil {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	if comment.AuthorID != actorID {
		return utils.Forbidden(c, "Only the author can edit this comment")
	}
	var card models.TeamBoardCard
	if err := h.DB.First(&card, comment.CardID).Error; err != nil {
		return utils.NotFound(c, "Comment not found")
	}
	var form teamBoardCommentForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	if fields := form.validate(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	mentioned, err := resolveMentions(h.DB, form.Body, form.MentionedUserIDs, actorID)
	if err != nil {
		return utils.Internal(c, "Failed to resolve mentions")
	}
	already := make(map[int64]bool, len(comment.MentionedUserIDs))
	for _, id := range comment.MentionedUserIDs {
		already[id] = true
	}
	ids := pq.Int64Array{}
	var fresh []models.User
	for _, u := range mentioned {
		ids = append(ids, int64(u.ID))
		if !already[int64(u.ID)] {
			fresh = append(fresh, u)
		}
	}
	comment.Body, comment.MentionedUserIDs = form.Body, ids
	comment.UpdatedBy = &actorID
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&comment).Error; err != nil {
			return err
		}
		if err := utils.WriteAuditLog(tx, entityTeamBoardComment, comment.ID, "updated", nil, models.JSONMap{"card_id": comment.CardID}, actorID); err != nil {
			return err
		}
		return notifyTeamCardMentions(tx, card, comment.Body, fresh, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to update comment")
	}
	return utils.OK(c, comment)
}

// Delete godoc
// @Summary Delete a Team Board comment (author, Admin or Sales Manager)
// @Description Soft-delete. Anyone else is 403.
// @Tags team-board
// @Security BearerAuth
// @Param id path int true "Comment ID"
// @Success 204 "No Content"
// @Failure 403 {object} map[string]interface{} "Not the author or a manager"
// @Failure 404 {object} map[string]interface{} "Comment not found"
// @Router /team-board/comments/{id} [delete]
func (h *TeamBoardCommentHandler) Delete(c *fiber.Ctx) error {
	var comment models.TeamBoardComment
	if err := utils.FindByID(c, h.DB, &comment, "Comment not found"); err != nil {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	if comment.AuthorID != actorID && !middleware.IsManager(c) {
		return utils.Forbidden(c, "Only the author or a manager can delete this comment")
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := utils.GenericSoftDelete(tx, &comment, actorID); err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityTeamBoardComment, comment.ID, "deleted", nil, models.JSONMap{"card_id": comment.CardID}, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to delete comment")
	}
	return utils.NoContent(c)
}

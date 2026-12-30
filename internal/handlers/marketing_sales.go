package handlers

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/contentalert"
	"github.com/igeargeek/sales-system-api/internal/middleware"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

// Where Sales and Marketing meet (api-system-spec.md §7.10 "With Sales"):
// ideas sent in from a Lead or Deal, posts to pass on to a customer, and what
// became of the people Marketing handed over.

// contentLink is one public address of a piece of content.
type contentLink struct {
	Channel models.SocialChannel `json:"channel"`
	URL     string               `json:"url"`
}

// postedLinks are the addresses of cards' posted posts, by card.
func postedLinks(db *gorm.DB, cardIDs []uint) (map[uint][]contentLink, error) {
	links := map[uint][]contentLink{}
	if len(cardIDs) == 0 {
		return links, nil
	}
	var posts []models.ContentPost
	if err := db.Where("card_id IN ? AND status = ? AND post_url <> ''", cardIDs, models.ContentPostPosted).
		Order("post_date, post_time, id").Find(&posts).Error; err != nil {
		return nil, err
	}
	for _, p := range posts {
		links[p.CardID] = append(links[p.CardID], contentLink{p.Channel, p.PostURL})
	}
	return links, nil
}

type ideaRequestForm struct {
	Title       string                     `json:"title"`
	Note        string                     `json:"note"`
	RelatedType models.ActivityRelatedType `json:"related_type"`
	RelatedID   *uint                      `json:"related_id"`
}

// ideaRequest is what a sender sees of an idea: never the script or the
// marketing notes.
type ideaRequest struct {
	ID        uint                `json:"id"`
	Title     string              `json:"title"`
	Stage     models.ContentStage `json:"stage"`
	CreatedAt time.Time           `json:"created_at"`
	// DropReason: why Marketing dropped it, "" otherwise.
	DropReason string `json:"drop_reason"`
	// Links: where it is live, never null.
	Links []contentLink `json:"links"`
}

// relatedRecordTables are the tables an idea may point at.
var relatedRecordTables = map[models.ActivityRelatedType]string{
	models.RelatedTypeDeal: "deals", models.RelatedTypeLead: "leads", models.RelatedTypeProspect: "prospects",
	models.RelatedTypeCompany: "companies", models.RelatedTypeContact: "contacts",
}

// CreateIdeaRequest godoc
// @Summary Send a content idea to Marketing (Admin/Sales Manager/Sales Rep/Marketing)
// @Description Body {title (required, max 200): the customer's question or the idea in one line, note?, related_type? + related_id?: the deal, lead, prospect, company or contact it came up on}. It becomes an idea on the content board (source customer_question, requested_by the caller, nobody assigned). The Marketing team is told (content_idea_received); the caller gets content_request_posted when its first post goes live, or content_request_dropped with the reason when it is dropped.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body ideaRequestForm true "Idea"
// @Success 201 {object} handlers.ideaRequest
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/idea-requests [post]
func (h *ContentHandler) CreateIdeaRequest(c *fiber.Ctx) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	var form ideaRequestForm
	if err := c.BodyParser(&form); err != nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	actorID := middleware.CurrentUserID(c)
	card := models.ContentCard{
		Format: models.ContentFormatReel, Source: models.ContentSourceCustomerQuestion,
		Stage: models.ContentStageIdea, IdeaStatus: models.ContentIdeaNew, Repeat: models.ContentRepeatNone, RequestedBy: &actorID,
	}
	card.CreatedBy = &actorID
	r := newFieldReader(keys, true)
	r.text("title", models.ContentMaxTitle, true, &card.Title)
	r.text("note", models.ContentMaxNote, false, &card.Note)
	if form.RelatedType != "" || form.RelatedID != nil {
		table, known := relatedRecordTables[form.RelatedType]
		switch {
		case !known:
			r.fail("related_type", "invalid")
		case form.RelatedID == nil:
			r.fail("related_id", "required")
		default:
			var n int64
			if err := h.DB.Table(table).Where("id = ? AND deleted_at IS NULL", *form.RelatedID).Count(&n).Error; err != nil {
				return utils.Internal(c, "Failed to validate the idea")
			}
			if n == 0 {
				r.fail("related_id", "invalid")
			}
			card.RelatedType, card.RelatedID = form.RelatedType, form.RelatedID
		}
	}
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	settings, err := loadMarketingSettings(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to load marketing settings")
	}
	enterStage(&card, models.ContentStageIdea, settings, false)
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&card).Error; err != nil {
			return err
		}
		if err := utils.WriteAuditLog(tx, entityContentCard, card.ID, "created", nil, contentSnapshot(card), actorID); err != nil {
			return err
		}
		team, err := contentalert.Team(tx)
		if err != nil {
			return err
		}
		return contentalert.Send(tx, models.NotificationKindContentIdeaReceived, card, mentionExcerpt(card.Note), team, &actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to send the idea")
	}
	return utils.Created(c, ideaRequest{ID: card.ID, Title: card.Title, Stage: card.Stage, CreatedAt: card.CreatedAt, Links: []contentLink{}})
}

// ListIdeaRequests godoc
// @Summary The ideas I sent to Marketing (Admin/Sales Manager/Sales Rep/Marketing)
// @Description The caller's own, newest first, paginated: {id, title, stage, created_at, drop_reason, links: [{channel, url}]}. links: where it is live; drop_reason: why it was dropped.
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 200 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope of ideas"
// @Router /marketing/idea-requests [get]
func (h *ContentHandler) ListIdeaRequests(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.ContentCard{}).Where("requested_by = ?", middleware.CurrentUserID(c))
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return utils.Internal(c, "Failed to list ideas")
	}
	var cards []models.ContentCard
	if err := query.Order("created_at DESC, id DESC").Limit(perPage).Offset(offset).Find(&cards).Error; err != nil {
		return utils.Internal(c, "Failed to list ideas")
	}
	ids := make([]uint, len(cards))
	for i, card := range cards {
		ids[i] = card.ID
	}
	links, err := postedLinks(h.DB, ids)
	if err != nil {
		return utils.Internal(c, "Failed to list ideas")
	}
	out := make([]ideaRequest, len(cards))
	for i, card := range cards {
		out[i] = ideaRequest{ID: card.ID, Title: card.Title, Stage: card.Stage, CreatedAt: card.CreatedAt, DropReason: card.DropReason, Links: links[card.ID]}
		if out[i].Links == nil {
			out[i].Links = []contentLink{}
		}
	}
	return utils.List(c, out, page, perPage, total)
}

// notifyRequestPosted tells whoever sent an idea in that it is live: once
// per card, on its first post, and not when they posted it themselves.
func notifyRequestPosted(tx *gorm.DB, card models.ContentCard, actorID uint) error {
	if card.RequestedBy == nil || *card.RequestedBy == actorID {
		return nil
	}
	var told int64
	if err := tx.Model(&models.Notification{}).
		Where("content_card_id = ? AND kind = ?", card.ID, models.NotificationKindContentRequestPosted).
		Count(&told).Error; err != nil || told > 0 {
		return err
	}
	cardID := card.ID
	return tx.Create(&models.Notification{
		UserID: *card.RequestedBy, Kind: models.NotificationKindContentRequestPosted,
		ContentCardID: &cardID, ActorID: &actorID, Title: card.Title,
	}).Error
}

// sharedContentSQL is every live piece with a public address: the board's
// posted cards, and recorded social posts made outside the board.
const sharedContentSQL = `
	SELECT c.id AS card_id, 0 AS social_id, c.title, c.format, MAX(p.post_date) AS posted_on,
		c.captions::text AS captions, array_to_string(c.hook_options, ' ') AS hooks
	FROM content_cards c
	JOIN content_posts p ON p.card_id = c.id AND p.status = 'posted' AND p.post_url <> ''
	WHERE c.deleted_at IS NULL
	GROUP BY c.id
	UNION ALL
	SELECT 0, s.id, s.title, s.format, s.posted_on, '', ''
	FROM social_posts s
	WHERE s.url <> '' AND NOT EXISTS (
		SELECT 1 FROM content_posts p JOIN content_cards c ON c.id = p.card_id AND c.deleted_at IS NULL
		WHERE p.status = 'posted' AND p.post_url <> '' AND (p.id = s.content_post_id OR p.post_url = s.url))`

type sharedContent struct {
	// Key is stable per piece: "card-12" or "post-7".
	Key      string               `json:"key"`
	CardID   *uint                `json:"card_id"`
	Title    string               `json:"title"`
	Text     string               `json:"text"`
	Format   models.ContentFormat `json:"format"`
	PostedOn models.DateOnly      `json:"posted_on"`
	Links    []contentLink        `json:"links"`
}

// SharedContent godoc
// @Summary Live posts to pass on to a customer (Admin/Sales Manager/Sales Rep/Marketing)
// @Description Everything with a public address, newest first, paginated: posted content cards, and recorded social posts made outside the board. {key, card_id | null, title, text (the caption), format, posted_on, links: [{channel, url}]}. q searches the title, opening lines and caption; card_id narrows to one card (the content_request_posted alert).
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param q query string false "Search"
// @Param card_id query int false "One card"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 200 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope of content"
// @Router /marketing/shared-content [get]
func (h *ContentHandler) SharedContent(c *fiber.Ctx) error {
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Table("(" + sharedContentSQL + ") AS pieces")
	if v := strings.TrimSpace(c.Query("q")); v != "" {
		like := utils.LikePattern(v)
		query = query.Where("(title ILIKE ? ESCAPE '\\' OR hooks ILIKE ? ESCAPE '\\' OR captions ILIKE ? ESCAPE '\\')", like, like, like)
	}
	if v := c.QueryInt("card_id"); v > 0 {
		query = query.Where("card_id = ?", v)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return utils.Internal(c, "Failed to list content")
	}
	var rows []struct {
		CardID   uint
		SocialID uint
		Title    string
		Format   models.ContentFormat
		PostedOn models.DateOnly
	}
	if err := query.Order("posted_on DESC, card_id DESC, social_id DESC").Limit(perPage).Offset(offset).Scan(&rows).Error; err != nil {
		return utils.Internal(c, "Failed to list content")
	}
	var cardIDs, socialIDs []uint
	for _, row := range rows {
		if row.CardID != 0 {
			cardIDs = append(cardIDs, row.CardID)
		} else {
			socialIDs = append(socialIDs, row.SocialID)
		}
	}
	links, err := postedLinks(h.DB, cardIDs)
	if err != nil {
		return utils.Internal(c, "Failed to list content")
	}
	var cards []models.ContentCard
	var socials []models.SocialPost
	if len(cardIDs) > 0 {
		if err := h.DB.Where("id IN ?", cardIDs).Find(&cards).Error; err != nil {
			return utils.Internal(c, "Failed to list content")
		}
	}
	if len(socialIDs) > 0 {
		if err := h.DB.Where("id IN ?", socialIDs).Find(&socials).Error; err != nil {
			return utils.Internal(c, "Failed to list content")
		}
	}
	out := make([]sharedContent, len(rows))
	for i, row := range rows {
		item := sharedContent{Title: row.Title, Format: row.Format, PostedOn: row.PostedOn}
		if row.CardID != 0 {
			id := row.CardID
			item.Key, item.CardID, item.Links = "card-"+strconv.Itoa(int(id)), &id, links[id]
			if n := slices.IndexFunc(cards, func(card models.ContentCard) bool { return card.ID == id }); n >= 0 {
				for _, link := range item.Links {
					if item.Text == "" {
						item.Text = cards[n].Captions[link.Channel]
					}
				}
			}
		} else {
			item.Key = "post-" + strconv.Itoa(int(row.SocialID))
			if n := slices.IndexFunc(socials, func(s models.SocialPost) bool { return s.ID == row.SocialID }); n >= 0 {
				item.Links = []contentLink{{socials[n].Channel, socials[n].URL}}
			}
		}
		if item.Links == nil {
			item.Links = []contentLink{}
		}
		out[i] = item
	}
	return utils.List(c, out, page, perPage, total)
}

// maxPostOptions bounds the "which post" picker; typing narrows it.
const maxPostOptions = 50

type postOption struct {
	ID    uint   `json:"id"`
	Title string `json:"title"`
}

// PostOptions godoc
// @Summary Posts a customer may have come from (Admin/Sales Manager/Sales Rep/Marketing)
// @Description For the "came from this post" picker on Potential Customers, Leads and Deals: up to 50 content cards that are out or scheduled, newest first, as {id, title}. q searches the title; include=<id> always returns that card too (a record's current one).
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param q query string false "Search the title"
// @Param include query int false "A card id to always return"
// @Success 200 {array} handlers.postOption
// @Router /marketing/post-options [get]
func (h *ContentHandler) PostOptions(c *fiber.Ctx) error {
	out := []postOption{}
	live := []models.ContentStage{models.ContentStageScheduled, models.ContentStagePosted}
	query := h.DB.Model(&models.ContentCard{}).Where("stage IN ?", live)
	if v := strings.TrimSpace(c.Query("q")); v != "" {
		query = query.Where("title ILIKE ? ESCAPE '\\'", utils.LikePattern(v))
	}
	if err := query.Order("stage_entered_at DESC, id DESC").Limit(maxPostOptions).Scan(&out).Error; err != nil {
		return utils.Internal(c, "Failed to list posts")
	}
	if id := uint(max(c.QueryInt("include"), 0)); id > 0 &&
		!slices.ContainsFunc(out, func(o postOption) bool { return o.ID == id }) {
		var kept []postOption
		// Unscoped: a record keeps pointing at a deleted card.
		if err := h.DB.Unscoped().Model(&models.ContentCard{}).Where("id = ?", id).Scan(&kept).Error; err != nil {
			return utils.Internal(c, "Failed to list posts")
		}
		out = append(kept, out...)
	}
	return utils.OK(c, out)
}

// Handover results: what became of a Lead that came from Marketing.
const (
	handoverOpen       = "open"
	handoverWon        = "won"
	handoverTurnedDown = "turned_down"

	handoverDefaultDays = 90
	handoverMaxDays     = 3650
	handoverRecent      = 20
)

type handoverReason struct {
	// Source says which list Reason is from: lead (disqualified_reason) or
	// deal (lost_reason). Reason "" = none given.
	Source string `json:"source"`
	Reason string `json:"reason"`
	Count  int64  `json:"count"`
}

type handoverLead struct {
	LeadID       uint      `json:"lead_id"`
	DealID       *uint     `json:"deal_id"`
	ProspectID   uint      `json:"prospect_id"`
	Name         string    `json:"name"`
	CompanyName  string    `json:"company_name"`
	AssignedTo   *uint     `json:"assigned_to"`
	HandedOverAt time.Time `json:"handed_over_at"`
	Result       string    `json:"result"`
	// Stage: the Deal's stage once there is one, else the Lead's status.
	Stage  string `json:"stage"`
	Reason string `json:"reason"`
	// Value: the Deal's value; null without a Deal.
	Value *float64 `json:"value"`
}

type handoverSummary struct {
	Days       int     `json:"days"`
	HandedOver int64   `json:"handed_over"`
	Open       int64   `json:"open"`
	Won        int64   `json:"won"`
	TurnedDown int64   `json:"turned_down"`
	WonValue   float64 `json:"won_value"`
	// Unassigned: still open with no owner.
	Unassigned int64            `json:"unassigned"`
	Reasons    []handoverReason `gorm:"-" json:"reasons"`
	// Recent: the newest hand-overs, at most 20.
	Recent []handoverLead `gorm:"-" json:"recent"`
}

// queryDays reads ?days= (1 to max), writing the 422 itself.
func queryDays(c *fiber.Ctx, fallback, max int) (days int, ok bool) {
	v := c.Query("days")
	if v == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > max {
		_ = utils.ValidationError(c, "days is invalid", map[string][]string{"days": {"invalid"}})
		return 0, false
	}
	return n, true
}

// Handover godoc
// @Summary What became of the leads Marketing handed over (Admin/Sales Manager/Marketing)
// @Description Leads converted from a Potential Customer in the last days (default 90): won (its Deal is won), turned_down (its Deal is lost, or the Lead was disqualified) or open. {days, handed_over, open, won, turned_down, won_value, unassigned (open with no owner), reasons: [{source: lead | deal, reason ("" = none given), count}] most frequent first, recent: the 20 newest}.
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param days query int false "How far back, 1 to 3650 (default 90)"
// @Success 200 {object} handlers.handoverSummary
// @Failure 422 {object} map[string]interface{} "Invalid days"
// @Router /marketing/handover [get]
func (h *ContentHandler) Handover(c *fiber.Ctx) error {
	days, ok := queryDays(c, handoverDefaultDays, handoverMaxDays)
	if !ok {
		return nil
	}
	disqualified := utils.DisqualifiedLeadStage(h.DB)
	rows := func() *gorm.DB {
		inner := h.DB.Table("leads AS l").
			Select(`l.id AS lead_id, d.id AS deal_id, l.prospect_id, l.name, COALESCE(co.name, '') AS company_name,
				COALESCE(d.assigned_to, l.assigned_to) AS assigned_to, l.created_at AS handed_over_at,
				CASE WHEN d.status = ? THEN ?
					WHEN d.status = ? OR (l.converted_deal_id IS NULL AND l.status = ?) THEN ?
					ELSE ? END AS result,
				COALESCE(d.stage, l.status) AS stage,
				CASE WHEN d.id IS NOT NULL THEN 'deal' ELSE 'lead' END AS source,
				COALESCE(CASE WHEN d.id IS NOT NULL THEN d.lost_reason ELSE l.disqualified_reason END, '') AS reason,
				d.value`,
				models.DealStatusWon, handoverWon, models.DealStatusLost, disqualified, handoverTurnedDown, handoverOpen).
			Joins("LEFT JOIN deals d ON d.id = l.converted_deal_id AND d.deleted_at IS NULL").
			Joins("LEFT JOIN companies co ON co.id = l.company_id").
			Where("l.deleted_at IS NULL AND l.prospect_id IS NOT NULL AND l.created_at >= ?", time.Now().AddDate(0, 0, -days))
		return h.DB.Table("(?) AS handed", inner)
	}
	out := handoverSummary{Days: days}
	if err := rows().Select(`COUNT(*) AS handed_over,
		COUNT(*) FILTER (WHERE result = ?) AS open,
		COUNT(*) FILTER (WHERE result = ?) AS won,
		COUNT(*) FILTER (WHERE result = ?) AS turned_down,
		COUNT(*) FILTER (WHERE result = ? AND assigned_to IS NULL) AS unassigned,
		COALESCE(SUM(value) FILTER (WHERE result = ?), 0) AS won_value`,
		handoverOpen, handoverWon, handoverTurnedDown, handoverOpen, handoverWon).Scan(&out).Error; err != nil {
		return utils.Internal(c, "Failed to load the handover")
	}
	out.Days, out.WonValue = days, utils.RoundSatang(out.WonValue)
	out.Reasons, out.Recent = []handoverReason{}, []handoverLead{}
	if err := rows().Select("source, reason, COUNT(*) AS count").Where("result = ?", handoverTurnedDown).
		Group("source, reason").Order("count DESC, source, reason").Scan(&out.Reasons).Error; err != nil {
		return utils.Internal(c, "Failed to load the handover")
	}
	if err := rows().Order("handed_over_at DESC, lead_id DESC").Limit(handoverRecent).Scan(&out.Recent).Error; err != nil {
		return utils.Internal(c, "Failed to load the handover")
	}
	return utils.OK(c, out)
}

type contentLeadsRow struct {
	CardID   uint                 `json:"card_id"`
	Title    string               `json:"title"`
	Format   models.ContentFormat `json:"format"`
	Leads    int64                `json:"leads"`
	Deals    int64                `json:"deals"`
	WonDeals int64                `json:"won_deals"`
	WonValue float64              `json:"won_value"`
}

// ContentLeads godoc
// @Summary Which posts brought in leads (Admin/Sales Manager/Marketing)
// @Description Content cards that Potential Customers, Leads or Deals of the last days (default 90) came from (content_card_id), most won value first: {card_id, title, format, leads, deals, won_deals, won_value}. Counted like GET /reports/ad-performance: leads are Potential Customers plus Leads that didn't come from one, so nobody counts twice.
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param days query int false "How far back, 1 to 3650 (default 90)"
// @Success 200 {array} handlers.contentLeadsRow
// @Failure 422 {object} map[string]interface{} "Invalid days"
// @Router /marketing/content-leads [get]
func (h *ContentHandler) ContentLeads(c *fiber.Ctx) error {
	days, ok := queryDays(c, handoverDefaultDays, handoverMaxDays)
	if !ok {
		return nil
	}
	since := time.Now().AddDate(0, 0, -days)
	out := []contentLeadsRow{}
	if err := h.DB.Raw(`
		SELECT c.id AS card_id, c.title, c.format, SUM(x.leads) AS leads, SUM(x.deals) AS deals,
			SUM(x.won) AS won_deals, SUM(x.won_value) AS won_value
		FROM (
			SELECT content_card_id, 1 AS leads, 0 AS deals, 0 AS won, 0::float8 AS won_value FROM prospects
			WHERE deleted_at IS NULL AND content_card_id IS NOT NULL AND created_at >= @since
			UNION ALL
			SELECT content_card_id, 1, 0, 0, 0 FROM leads
			WHERE deleted_at IS NULL AND content_card_id IS NOT NULL AND prospect_id IS NULL AND created_at >= @since
			UNION ALL
			SELECT content_card_id, 0, 1, CASE WHEN status = @won THEN 1 ELSE 0 END, CASE WHEN status = @won THEN value ELSE 0 END FROM deals
			WHERE deleted_at IS NULL AND content_card_id IS NOT NULL AND created_at >= @since
		) x JOIN content_cards c ON c.id = x.content_card_id
		GROUP BY c.id
		ORDER BY won_value DESC, leads DESC, c.id DESC`,
		map[string]interface{}{"since": since, "won": models.DealStatusWon}).Scan(&out).Error; err != nil {
		return utils.Internal(c, "Failed to load leads by post")
	}
	for i := range out {
		out[i].WonValue = utils.RoundSatang(out[i].WonValue)
	}
	return utils.OK(c, out)
}

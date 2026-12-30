package handlers

import (
	"encoding/json"
	"slices"
	"strconv"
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

// Marketing mode's content board (api-system-spec.md §7.10).

const (
	contentMaxPerPage = 500
	entityContentCard = "content_card"
)

// ContentHandler serves /marketing/contents and /marketing/posts.
type ContentHandler struct {
	DB *gorm.DB
}

func NewContentHandler(db *gorm.DB) *ContentHandler { return &ContentHandler{DB: db} }

// contentCardForm documents the POST body (PATCH takes any subset).
//
//nolint:unused // referenced only by the swagger @Param annotations
type contentCardForm struct {
	Title        string            `json:"title"`
	Format       string            `json:"format"`
	Source       string            `json:"source"`
	Stage        string            `json:"stage"`
	IdeaStatus   string            `json:"idea_status"`
	HotReason    string            `json:"hot_reason"`
	Note         string            `json:"note"`
	HookOptions  []string          `json:"hook_options"`
	SelectedHook int               `json:"selected_hook"`
	Script       string            `json:"script"`
	FileURL      string            `json:"file_url"`
	FilePublic   bool              `json:"file_public"`
	Length       string            `json:"length"`
	Captions     map[string]string `json:"captions"`
	AssigneeIDs  []uint            `json:"assignee_ids"`
	DueDate      *string           `json:"due_date"`
	Repeat       string            `json:"repeat"`
	// DropReason (PATCH only), with stage dropped.
	DropReason string `json:"drop_reason"`
	// TrendID (POST only): the trend the idea was made from.
	TrendID *uint `json:"trend_id"`
}

// makerFields are the keys someone who isn't in MarketingRoles (Operation:
// the video editor or designer) may PATCH on a card assigned to them.
var makerFields = []string{"note", "file_url", "file_public", "length", "stage"}

// isMarketer reports whether the caller runs marketing mode.
func isMarketer(c *fiber.Ctx) bool {
	return slices.Contains(models.MarketingRoles, middleware.CurrentRole(c))
}

// fillContentCards sets AssigneeIDs and Posts on cards, one query each for
// the whole page.
func fillContentCards(db *gorm.DB, cards []models.ContentCard) error {
	if len(cards) == 0 {
		return nil
	}
	ids := make([]uint, len(cards))
	for i := range cards {
		ids[i] = cards[i].ID
	}
	var assignees []models.ContentCardAssignee
	if err := db.Where("card_id IN ?", ids).Order("id").Find(&assignees).Error; err != nil {
		return err
	}
	var posts []models.ContentPost
	if err := db.Where("card_id IN ?", ids).Order("post_date, post_time, id").Find(&posts).Error; err != nil {
		return err
	}
	if err := fillPostResults(db, posts); err != nil {
		return err
	}
	users, slots := map[uint][]uint{}, map[uint][]models.ContentPost{}
	for _, a := range assignees {
		users[a.CardID] = append(users[a.CardID], a.UserID)
	}
	for _, p := range posts {
		slots[p.CardID] = append(slots[p.CardID], p)
	}
	for i := range cards {
		cards[i].AssigneeIDs, cards[i].Posts = users[cards[i].ID], slots[cards[i].ID]
		if cards[i].AssigneeIDs == nil {
			cards[i].AssigneeIDs = []uint{}
		}
		if cards[i].Posts == nil {
			cards[i].Posts = []models.ContentPost{}
		}
	}
	fillContentRelated(db, cards)
	return nil
}

// fillContentRelated names the record each sent-in idea came up on.
func fillContentRelated(db *gorm.DB, cards []models.ContentCard) {
	refs := map[models.ActivityRelatedType][]uint{}
	for _, card := range cards {
		if card.RelatedID != nil {
			refs[card.RelatedType] = append(refs[card.RelatedType], *card.RelatedID)
		}
	}
	if len(refs) == 0 {
		return
	}
	names := relatedRecordNames(db, refs)
	for i := range cards {
		if cards[i].RelatedID != nil {
			cards[i].RelatedName = names[relatedRef{cards[i].RelatedType, *cards[i].RelatedID}]
		}
	}
}

// loadContentCard reads the :id card with its assignees and posts, writing
// the 404/500 itself (ok = false).
func (h *ContentHandler) loadContentCard(c *fiber.Ctx) (card models.ContentCard, ok bool) {
	if err := utils.FindByID(c, h.DB, &card, "Content not found"); err != nil {
		return card, false
	}
	one := []models.ContentCard{card}
	if err := fillContentCards(h.DB, one); err != nil {
		_ = utils.Internal(c, "Failed to load content")
		return card, false
	}
	return one[0], true
}

// List godoc
// @Summary List content cards (Admin/Sales Manager/Marketing/Operation)
// @Description Paginated content cards with their assignee_ids and posts, due first (cards without a due date last). Filters: stage (one or several, comma-separated), assigned_to (user id: cards with that user among the assignees), q (title, note or opening line, case-insensitive), posted_within_days=N (drops Posted cards that entered Posted more than N days ago; the rest is kept), results_due=true (cards with a post that has been out for 7 to 60 days and has no results yet), open_posts=true (cards with a post still to go out or failed), post_from/post_to (YYYY-MM-DD: only cards with a post that isn't cancelled in that range, for the calendar). per_page up to 500 (default 20; a larger or invalid value falls back to 20). api-system-spec.md §7.10.
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param stage query string false "idea, script, production, ready, scheduled, posted, dropped (comma-separated)"
// @Param assigned_to query int false "User id"
// @Param q query string false "Search"
// @Param posted_within_days query int false "Hide cards posted more than N days ago"
// @Param results_due query bool false "Only cards whose results are due"
// @Param open_posts query bool false "Only cards with a post still to go out or failed"
// @Param post_from query string false "YYYY-MM-DD"
// @Param post_to query string false "YYYY-MM-DD"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 500 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope of cards"
// @Failure 422 {object} map[string]interface{} "Invalid filter"
// @Router /marketing/contents [get]
func (h *ContentHandler) List(c *fiber.Ctx) error {
	page := max(c.QueryInt("page", 1), 1)
	perPage := c.QueryInt("per_page", 20)
	if perPage < 1 || perPage > contentMaxPerPage {
		perPage = 20
	}
	query := h.DB.Model(&models.ContentCard{})
	if v := c.Query("stage"); v != "" {
		stages := strings.Split(v, ",")
		for _, s := range stages {
			if !models.IsValidContentStage(models.ContentStage(s)) {
				return utils.ValidationError(c, "stage is invalid", map[string][]string{"stage": {"invalid"}})
			}
		}
		query = query.Where("stage IN ?", stages)
	}
	if v := c.Query("assigned_to"); v != "" {
		id, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return utils.ValidationError(c, "assigned_to must be a user id", map[string][]string{"assigned_to": {"invalid"}})
		}
		query = query.Where("EXISTS (SELECT 1 FROM content_card_assignees a WHERE a.card_id = content_cards.id AND a.user_id = ?)", id)
	}
	if v := strings.TrimSpace(c.Query("q")); v != "" {
		like := utils.LikePattern(v)
		query = query.Where("(title ILIKE ? ESCAPE '\\' OR note ILIKE ? ESCAPE '\\' OR array_to_string(hook_options, ' ') ILIKE ? ESCAPE '\\')", like, like, like)
	}
	if v := c.Query("posted_within_days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return utils.ValidationError(c, "posted_within_days must be an integer of at least 1", map[string][]string{"posted_within_days": {"invalid"}})
		}
		query = query.Where("NOT (stage = ? AND stage_entered_at < ?)", models.ContentStagePosted, time.Now().AddDate(0, 0, -n))
	}
	if c.QueryBool("results_due") {
		query = query.Where("content_cards.id IN (?)", contentalert.ResultsDuePosts(h.DB, time.Now()).Select("content_posts.card_id"))
	}
	if c.QueryBool("open_posts") {
		query = query.Where("EXISTS (SELECT 1 FROM content_posts p WHERE p.card_id = content_cards.id AND p.status IN ?)",
			[]models.ContentPostStatus{models.ContentPostScheduled, models.ContentPostFailed})
	}
	from, to, ok := queryDates(c, "post_from", "post_to")
	if !ok {
		return nil
	}
	if from != nil || to != nil {
		slot := h.DB.Model(&models.ContentPost{}).Select("1").
			Where("content_posts.card_id = content_cards.id AND content_posts.status <> ?", models.ContentPostCancelled)
		if from != nil {
			slot = slot.Where("content_posts.post_date >= ?", *from)
		}
		if to != nil {
			slot = slot.Where("content_posts.post_date <= ?", *to)
		}
		query = query.Where("EXISTS (?)", slot)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return utils.Internal(c, "Failed to list content")
	}
	cards := []models.ContentCard{}
	if err := query.Order("due_date ASC NULLS LAST, id").Limit(perPage).Offset((page - 1) * perPage).Find(&cards).Error; err != nil {
		return utils.Internal(c, "Failed to list content")
	}
	if err := fillContentCards(h.DB, cards); err != nil {
		return utils.Internal(c, "Failed to list content")
	}
	return utils.List(c, cards, page, perPage, total)
}

// queryDates reads two optional YYYY-MM-DD query params. ok is false after
// writing the 422 for a malformed or reversed pair.
func queryDates(c *fiber.Ctx, fromName, toName string) (from, to *models.DateOnly, ok bool) {
	read := func(name string) (*models.DateOnly, bool) {
		v := c.Query(name)
		if v == "" {
			return nil, true
		}
		d, err := calendar.Parse(v)
		if err != nil {
			_ = utils.ValidationError(c, name+" must be YYYY-MM-DD", map[string][]string{name: {"invalid"}})
			return nil, false
		}
		only := models.DateOnly(d)
		return &only, true
	}
	if from, ok = read(fromName); !ok {
		return nil, nil, false
	}
	if to, ok = read(toName); !ok {
		return nil, nil, false
	}
	if from != nil && to != nil && to.Time().Before(from.Time()) {
		_ = utils.ValidationError(c, toName+" is before "+fromName, map[string][]string{toName: {"invalid"}})
		return nil, nil, false
	}
	return from, to, true
}

// Get godoc
// @Summary Get a content card (Admin/Sales Manager/Marketing/Operation)
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param id path int true "Card ID"
// @Success 200 {object} models.ContentCard
// @Failure 404 {object} map[string]interface{} "Content not found"
// @Router /marketing/contents/{id} [get]
func (h *ContentHandler) Get(c *fiber.Ctx) error {
	card, ok := h.loadContentCard(c)
	if !ok {
		return nil
	}
	return utils.OK(c, card)
}

// applyContentKeys lays the body's plain fields over card (stage and
// assignees are the caller's). Errors land on r.
func applyContentKeys(r *fieldReader, card *models.ContentCard) {
	r.text("title", models.ContentMaxTitle, true, &card.Title)
	readEnum(r, "format", models.ValidContentFormats, false, false, &card.Format)
	readEnum(r, "source", models.ValidContentSources, false, false, &card.Source)
	readEnum(r, "idea_status", models.ValidContentIdeaStatuses, false, false, &card.IdeaStatus)
	readEnum(r, "repeat", models.ValidContentRepeats, false, false, &card.Repeat)
	r.text("hot_reason", models.ContentMaxHotReason, false, &card.HotReason)
	r.text("note", models.ContentMaxNote, false, &card.Note)
	r.text("script", models.ContentMaxScript, false, &card.Script)
	r.link("file_url", models.ContentMaxURL, &card.FileURL)
	r.flag("file_public", &card.FilePublic)
	r.text("length", models.ContentMaxLength, false, &card.Length)
	r.date("due_date", &card.DueDate)
	if card.FileURL == "" {
		// The tick is about the link: no link, nothing to vouch for.
		card.FilePublic = false
	}

	if r.keys.has("hook_options") {
		if hooks, code := parseHookOptions(r.keys["hook_options"]); code != "" {
			r.fail("hook_options", code)
		} else {
			card.HookOptions = hooks
			if card.SelectedHook >= len(hooks) {
				card.SelectedHook = 0
			}
		}
	}
	if r.keys.has("selected_hook") {
		var n int64
		r.count("selected_hook", &n)
		if n >= int64(max(len(card.HookOptions), 1)) {
			r.fail("selected_hook", "invalid")
		} else {
			card.SelectedHook = int(n)
		}
	}
	if r.keys.has("captions") {
		if captions, code := parseCaptions(r.keys["captions"]); code != "" {
			r.fail("captions", code)
		} else {
			card.Captions = captions
		}
	}
}

// parseHookOptions reads up to ContentMaxHooks opening lines, dropping blank
// ones. code is "" when valid.
func parseHookOptions(raw json.RawMessage) (hooks pq.StringArray, code string) {
	hooks = pq.StringArray{}
	if isJSONNull(raw) {
		return hooks, ""
	}
	var in []string
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, "invalid"
	}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if utf8.RuneCountInString(v) > models.ContentMaxHook {
			return nil, "too_long"
		}
		hooks = append(hooks, v)
	}
	if len(hooks) > models.ContentMaxHooks {
		return nil, "too_many"
	}
	return hooks, ""
}

// parseCaptions reads {channel: caption}, dropping blank ones. code is ""
// when valid.
func parseCaptions(raw json.RawMessage) (captions map[models.SocialChannel]string, code string) {
	captions = map[models.SocialChannel]string{}
	if isJSONNull(raw) {
		return captions, ""
	}
	var in map[models.SocialChannel]string
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, "invalid"
	}
	for ch, v := range in {
		if !models.IsValidSocialChannel(ch) {
			return nil, "invalid"
		}
		if utf8.RuneCountInString(v) > models.ContentMaxCaption {
			return nil, "too_long"
		}
		if v = strings.TrimSpace(v); v != "" {
			captions[ch] = v
		}
	}
	return captions, ""
}

// readContentAssignees reads assignee_ids: up to 10 unique active users in
// MarketingContentRoles. Only newly added users are checked, so a card keeps
// someone who has since left. The list keeps the order people were added.
func (h *ContentHandler) readContentAssignees(r *fieldReader, current []uint) ([]uint, error) {
	if !r.keys.has("assignee_ids") {
		return current, nil
	}
	wanted, errs, _ := parseTeamBoardAssigneeKeys(r.keys)
	if errs != nil {
		r.errs["assignee_ids"] = errs["assignee_ids"]
		return current, nil
	}
	final, added, _ := teamBoardAssigneeDiff(current, wanted)
	valid, err := h.areContentMembers(added)
	if err != nil {
		return current, err
	}
	if !valid {
		r.fail("assignee_ids", "invalid")
		return current, nil
	}
	return final, nil
}

// areContentMembers reports whether every id is an active user who can open
// the content board.
func (h *ContentHandler) areContentMembers(ids []uint) (bool, error) {
	if len(ids) == 0 {
		return true, nil
	}
	var n int64
	err := h.DB.Model(&models.User{}).
		Where("id IN ? AND is_active = ? AND role IN ?", ids, true, models.MarketingContentRoles).
		Count(&n).Error
	return int(n) == len(ids), err
}

// checkStageNeeds records what is still missing for card to enter to.
func checkStageNeeds(r *fieldReader, card *models.ContentCard, to models.ContentStage) {
	switch to {
	case models.ContentStageProduction:
		if card.Script == "" {
			r.fail("script", "required")
		}
	case models.ContentStageReady:
		if card.FileURL == "" {
			r.fail("file_url", "required")
		} else if !card.FilePublic {
			r.fail("file_public", "required")
		}
	}
}

// enterStage puts card in stage: its clock, approval mark and, unless the
// request set one itself, the due date.
func enterStage(card *models.ContentCard, stage models.ContentStage, settings models.MarketingSettings, keepDue bool) {
	from := card.Stage
	card.Stage = stage
	// Postgres keeps microseconds; truncate so this response and later reads
	// return the same instant.
	now := time.Now().Truncate(time.Microsecond)
	card.StageEnteredAt = now
	switch {
	case stage == models.ContentStageScript && from == models.ContentStageIdea:
		card.ApprovedAt = &now
	case stage == models.ContentStageIdea:
		card.ApprovedAt = nil
		card.IdeaStatus = models.ContentIdeaNew
	}
	if stage != models.ContentStageDropped {
		card.DropReason = ""
	}
	if !keepDue {
		card.DueDate = marketing.DueDate(stage, card.Format, settings.StageDays, card.Posts, calendar.Today(now))
	}
}

// handOff returns who a card entering production goes to: the video or
// graphics maker from the settings, when nobody but its creator is on it.
func (h *ContentHandler) handOff(card *models.ContentCard, settings models.MarketingSettings) ([]uint, error) {
	for _, id := range card.AssigneeIDs {
		if card.CreatedBy == nil || id != *card.CreatedBy {
			return card.AssigneeIDs, nil
		}
	}
	maker := settings.GraphicsMakerID
	if card.Format.IsVideo() {
		maker = settings.VideoMakerID
	}
	if maker == nil {
		return card.AssigneeIDs, nil
	}
	// Someone who has left since the settings were saved is skipped.
	ok, err := h.areContentMembers([]uint{*maker})
	if err != nil || !ok {
		return card.AssigneeIDs, err
	}
	return []uint{*maker}, nil
}

func contentSnapshot(card models.ContentCard) models.JSONMap {
	return models.JSONMap{
		"title": card.Title, "format": card.Format, "source": card.Source, "stage": card.Stage,
		"assignee_ids": card.AssigneeIDs, "due_date": card.DueDate, "file_url": card.FileURL,
	}
}

// contentChangedFields names what an edit changed, apart from stage and
// assignees (they have their own history entries).
func contentChangedFields(a, b models.ContentCard) []string {
	changed := []string{}
	add := func(name string, differs bool) {
		if differs {
			changed = append(changed, name)
		}
	}
	add("title", a.Title != b.Title)
	add("format", a.Format != b.Format)
	add("source", a.Source != b.Source)
	add("idea_status", a.IdeaStatus != b.IdeaStatus)
	add("hot_reason", a.HotReason != b.HotReason)
	add("note", a.Note != b.Note)
	add("hook_options", !slices.Equal(a.HookOptions, b.HookOptions))
	add("selected_hook", a.SelectedHook != b.SelectedHook)
	add("script", a.Script != b.Script)
	add("file_url", a.FileURL != b.FileURL)
	add("file_public", a.FilePublic != b.FilePublic)
	add("length", a.Length != b.Length)
	add("due_date", !sameDueDate(a.DueDate, b.DueDate))
	add("repeat", a.Repeat != b.Repeat)
	ca, _ := json.Marshal(a.Captions)
	cb, _ := json.Marshal(b.Captions)
	add("captions", string(ca) != string(cb))
	return changed
}

// saveContentAssignees stores an assignee change, its history entry and the
// alerts to the people added.
func saveContentAssignees(tx *gorm.DB, card models.ContentCard, before []uint, actorID uint, audit bool) error {
	_, added, removed := teamBoardAssigneeDiff(before, card.AssigneeIDs)
	if len(added)+len(removed) == 0 {
		return nil
	}
	if len(removed) > 0 {
		if err := tx.Where("card_id = ? AND user_id IN ?", card.ID, removed).Delete(&models.ContentCardAssignee{}).Error; err != nil {
			return err
		}
	}
	var alerts []models.Notification
	for _, id := range added {
		if err := tx.Create(&models.ContentCardAssignee{CardID: card.ID, UserID: id}).Error; err != nil {
			return err
		}
		if id != actorID {
			cardID, actor := card.ID, actorID
			alerts = append(alerts, models.Notification{
				UserID: id, Kind: models.NotificationKindContentCardAssigned,
				ContentCardID: &cardID, ActorID: &actor, Title: card.Title,
			})
		}
	}
	if len(alerts) > 0 {
		if err := tx.Create(&alerts).Error; err != nil {
			return err
		}
	}
	if !audit {
		return nil
	}
	return utils.WriteAuditLog(tx, entityContentCard, card.ID, "reassigned",
		models.JSONMap{"assignee_ids": before},
		models.JSONMap{"assignee_ids": card.AssigneeIDs, "added": added, "removed": removed}, actorID)
}

// Create godoc
// @Summary Add a content card (Admin/Sales Manager/Marketing)
// @Description title is required (max 200). stage may be idea (default) or script; a card added at script counts as approved. format defaults to reel, source to manual. hook_options: up to 3 opening lines, selected_hook the index in use. captions: {channel: text}. repeat: none (default), weekly, biweekly or monthly: once the card is posted the next one is added at script. due_date defaults to today plus the stage's days (GET /marketing/settings). assignee_ids: up to 10 active Admin/Sales Manager/Marketing/Operation users, default the caller; each one but the caller is notified (content_card_assigned). trend_id marks that trend as used and links it to the card. 422 error.fields name each bad field.
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param body body contentCardForm true "Card"
// @Success 201 {object} models.ContentCard
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/contents [post]
func (h *ContentHandler) Create(c *fiber.Ctx) error {
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	settings, err := loadMarketingSettings(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to load marketing settings")
	}
	actorID := middleware.CurrentUserID(c)
	card := models.ContentCard{
		Format: models.ContentFormatReel, Source: models.ContentSourceManual,
		Stage: models.ContentStageIdea, IdeaStatus: models.ContentIdeaNew, Repeat: models.ContentRepeatNone,
	}
	card.CreatedBy = &actorID
	r := newFieldReader(keys, true)
	applyContentKeys(r, &card)
	stage := models.ContentStageIdea
	readEnum(r, "stage", []models.ContentStage{models.ContentStageIdea, models.ContentStageScript}, false, false, &stage)
	if card.AssigneeIDs, err = h.readContentAssignees(r, []uint{}); err != nil {
		return utils.Internal(c, "Failed to validate the content")
	}
	if !keys.has("assignee_ids") {
		card.AssigneeIDs = []uint{actorID}
	}
	var trendID *uint
	r.id("trend_id", &trendID)
	if trendID != nil {
		var n int64
		if err := h.DB.Model(&models.MarketingTrend{}).Where("id = ?", *trendID).Count(&n).Error; err != nil {
			return utils.Internal(c, "Failed to validate the content")
		}
		if n == 0 {
			r.fail("trend_id", "invalid")
		}
	}
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	ideaStatus := card.IdeaStatus
	enterStage(&card, stage, settings, card.DueDate != nil)
	card.IdeaStatus = ideaStatus

	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&card).Error; err != nil {
			return err
		}
		if err := utils.WriteAuditLog(tx, entityContentCard, card.ID, "created", nil, contentSnapshot(card), actorID); err != nil {
			return err
		}
		if trendID != nil {
			if err := tx.Model(&models.MarketingTrend{}).Where("id = ?", *trendID).
				Updates(map[string]interface{}{"content_card_id": card.ID, "decision": models.TrendUse, "updated_by": actorID}).Error; err != nil {
				return err
			}
		}
		return saveContentAssignees(tx, card, []uint{}, actorID, false)
	})
	if err != nil {
		return utils.Internal(c, "Failed to add content")
	}
	return utils.Created(c, card)
}

// Patch godoc
// @Summary Edit a content card or move it to another stage
// @Description Only the keys sent change. stage moves the card along the workflow (contract marketing.stage_moves): idea → script; script → production (needs a script); production → ready (needs file_url and file_public true, 422 on the missing field); one step back; any stage before scheduled → dropped; dropped → idea. drop_reason (max 300) goes with a move to dropped (422 invalid otherwise). Whoever sent the idea in from Sales is told it was dropped and why (content_request_dropped); an Operation user moving their card to ready tells the marketers on it (content_card_ready). Scheduled and Posted are entered through the schedule. A move the card's current stage doesn't allow is 409 (it was moved meanwhile). A stage change resets due_date unless the body sends one, and a card entering production with nobody but its creator on it is handed to the video or graphics maker from the settings, unless the body sends assignee_ids; an idea with nobody on it goes to whoever approves it. Admin/Sales Manager/Marketing edit every card; Operation only cards assigned to them: note, file_url, file_public, length, and production → ready (403 otherwise).
// @Tags marketing
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Card ID"
// @Param body body contentCardForm true "Fields to change"
// @Success 200 {object} models.ContentCard
// @Failure 403 {object} map[string]interface{} "Not the caller's card, or a field Operation can't change"
// @Failure 404 {object} map[string]interface{} "Content not found"
// @Failure 409 {object} map[string]interface{} "The card can't move there from its current stage"
// @Failure 422 {object} map[string]interface{} "Validation error"
// @Router /marketing/contents/{id} [patch]
func (h *ContentHandler) Patch(c *fiber.Ctx) error {
	card, ok := h.loadContentCard(c)
	if !ok {
		return nil
	}
	keys, ok := bodyKeys(c)
	if !ok || keys == nil {
		return utils.BadRequest(c, "Invalid request body")
	}
	actorID := middleware.CurrentUserID(c)
	marketer := isMarketer(c)
	if !marketer {
		if !slices.Contains(card.AssigneeIDs, actorID) {
			return utils.Forbidden(c, "You can only edit content assigned to you")
		}
		for k := range keys {
			if !slices.Contains(makerFields, k) {
				return utils.Forbidden(c, "Only the marketing team can change "+k)
			}
		}
	}
	settings, err := loadMarketingSettings(h.DB)
	if err != nil {
		return utils.Internal(c, "Failed to load marketing settings")
	}

	before := card
	r := newFieldReader(keys, false)
	applyContentKeys(r, &card)
	stage := card.Stage
	readEnum(r, "stage", models.ValidContentStages, true, false, &stage)
	moved := stage != card.Stage
	if moved {
		if !models.CanMoveContentStage(card.Stage, stage) {
			return utils.Conflict(c, "This content can't move from "+string(card.Stage)+" to "+string(stage))
		}
		if !marketer && stage != models.ContentStageReady {
			return utils.Forbidden(c, "Only the marketing team can move content there")
		}
		checkStageNeeds(r, &card, stage)
	}
	if keys.has("drop_reason") {
		if stage != models.ContentStageDropped {
			r.fail("drop_reason", "invalid")
		} else {
			r.text("drop_reason", models.ContentMaxReason, false, &card.DropReason)
		}
	}
	if card.AssigneeIDs, err = h.readContentAssignees(r, card.AssigneeIDs); err != nil {
		return utils.Internal(c, "Failed to validate the content")
	}
	if fields := r.failed(); fields != nil {
		return utils.ValidationError(c, "Validation failed", fields)
	}
	if moved {
		enterStage(&card, stage, settings, keys.has("due_date"))
		if stage == models.ContentStageProduction && !keys.has("assignee_ids") {
			if card.AssigneeIDs, err = h.handOff(&card, settings); err != nil {
				return utils.Internal(c, "Failed to hand the content over")
			}
		}
		if stage == models.ContentStageScript && marketer && len(card.AssigneeIDs) == 0 && !keys.has("assignee_ids") {
			// An idea from Sales has nobody on it: whoever approves it takes it.
			card.AssigneeIDs = []uint{actorID}
		}
	}

	changed := contentChangedFields(before, card)
	if moved {
		// The move's own entry covers the due date it reset.
		changed = slices.DeleteFunc(changed, func(f string) bool {
			return (f == "due_date" && !keys.has("due_date")) || f == "idea_status"
		})
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		card.UpdatedBy = &actorID
		if err := tx.Save(&card).Error; err != nil {
			return err
		}
		if len(changed) > 0 {
			after := contentSnapshot(card)
			after["changed"] = changed
			if err := utils.WriteAuditLog(tx, entityContentCard, card.ID, "updated", contentSnapshot(before), after, actorID); err != nil {
				return err
			}
		}
		if moved {
			if err := writeContentMove(tx, card, before.Stage, actorID); err != nil {
				return err
			}
			if err := alertContentMove(tx, card, marketer, actorID); err != nil {
				return err
			}
		}
		return saveContentAssignees(tx, card, before.AssigneeIDs, actorID, true)
	})
	if err != nil {
		return utils.Internal(c, "Failed to update content")
	}
	return utils.OK(c, card)
}

func writeContentMove(tx *gorm.DB, card models.ContentCard, from models.ContentStage, actorID uint) error {
	after := models.JSONMap{"stage": card.Stage}
	if card.DropReason != "" {
		after["reason"] = card.DropReason
	}
	return utils.WriteAuditLog(tx, entityContentCard, card.ID, "moved", models.JSONMap{"stage": from}, after, actorID)
}

// alertContentMove tells the next person a move concerns: whoever sent the
// idea in when it is dropped, and the marketers when its maker hands in the
// finished file.
func alertContentMove(tx *gorm.DB, card models.ContentCard, byMarketer bool, actorID uint) error {
	switch {
	case card.Stage == models.ContentStageDropped && card.RequestedBy != nil:
		return contentalert.Send(tx, models.NotificationKindContentRequestDropped, card, card.DropReason, []uint{*card.RequestedBy}, &actorID)
	case card.Stage == models.ContentStageReady && !byMarketer:
		owners, err := contentalert.Owners(tx, []models.ContentCard{card}, models.MarketingRoles)
		if err != nil {
			return err
		}
		return contentalert.Send(tx, models.NotificationKindContentCardReady, card, "", owners[card.ID], &actorID)
	}
	return nil
}

// Delete godoc
// @Summary Delete a content card (its creator, or Admin/Sales Manager)
// @Description Soft delete; its posts leave the calendar with it. To put an idea aside, move it to dropped instead.
// @Tags marketing
// @Security BearerAuth
// @Param id path int true "Card ID"
// @Success 204 "No Content"
// @Failure 403 {object} map[string]interface{} "Not the creator or a manager"
// @Failure 404 {object} map[string]interface{} "Content not found"
// @Router /marketing/contents/{id} [delete]
func (h *ContentHandler) Delete(c *fiber.Ctx) error {
	card, ok := h.loadContentCard(c)
	if !ok {
		return nil
	}
	actorID := middleware.CurrentUserID(c)
	if (card.CreatedBy == nil || *card.CreatedBy != actorID) && !middleware.IsManager(c) {
		return utils.Forbidden(c, "Only the creator or a manager can delete this content")
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := utils.GenericSoftDelete(tx, &card, actorID); err != nil {
			return err
		}
		return utils.WriteAuditLog(tx, entityContentCard, card.ID, "deleted", contentSnapshot(card), nil, actorID)
	})
	if err != nil {
		return utils.Internal(c, "Failed to delete content")
	}
	return utils.NoContent(c)
}

// contentHistoryDetails is what the history shows for an entry: names and
// stages, never the text that was edited.
func contentHistoryDetails(e models.AuditLogEntry) map[string]interface{} {
	switch e.Action {
	case "moved":
		details := map[string]interface{}{"from": e.Before["stage"], "to": e.After["stage"]}
		if reason := e.After["reason"]; reason != nil {
			details["reason"] = reason
		}
		return details
	case "reassigned":
		return map[string]interface{}{"added": auditUserIDs(e.After["added"]), "removed": auditUserIDs(e.After["removed"])}
	case "updated":
		return map[string]interface{}{"fields": e.After["changed"]}
	case "scheduled", "results_saved", "post_posted", "post_failed", "post_rescheduled":
		return e.After
	}
	return nil
}

// History godoc
// @Summary A content card's history (Admin/Sales Manager/Marketing/Operation)
// @Description Newest first, paginated envelope: {id, action, user_id, user_name, details, created_at}. action: created, updated ({fields}), moved ({from, to} stages, with reason when it was dropped with one), reassigned ({added, removed} user ids), scheduled ({posts: [{channel, post_date, post_time}]}), schedule_cancelled, post_posted, post_failed, post_rescheduled and results_saved ({channel, ...}).
// @Tags marketing
// @Security BearerAuth
// @Produce json
// @Param id path int true "Card ID"
// @Param page query int false "Page (default 1)"
// @Param per_page query int false "Page size, max 200 (default 20)"
// @Success 200 {object} map[string]interface{} "Paginated envelope of history items"
// @Failure 404 {object} map[string]interface{} "Content not found"
// @Router /marketing/contents/{id}/history [get]
func (h *ContentHandler) History(c *fiber.Ctx) error {
	var card models.ContentCard
	if err := utils.FindByID(c, h.DB, &card, "Content not found"); err != nil {
		return nil
	}
	page, perPage, offset := utils.Pagination(c)
	query := h.DB.Model(&models.AuditLogEntry{}).Where("entity_type = ? AND entity_id = ?", entityContentCard, card.ID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return utils.Internal(c, "Failed to load history")
	}
	var entries []models.AuditLogEntry
	if err := query.Order("created_at DESC, id DESC").Limit(perPage).Offset(offset).Find(&entries).Error; err != nil {
		return utils.Internal(c, "Failed to load history")
	}
	actorIDs := make([]uint, len(entries))
	for i, e := range entries {
		actorIDs[i] = e.ActorID
	}
	names := userNamesByID(h.DB, actorIDs)
	items := make([]teamBoardHistoryItem, len(entries))
	for i, e := range entries {
		items[i] = teamBoardHistoryItem{ID: e.ID, Action: e.Action, Details: contentHistoryDetails(e), CreatedAt: e.CreatedAt}
		if e.ActorID != 0 {
			id := e.ActorID
			items[i].UserID, items[i].UserName = &id, names[id]
		}
	}
	return utils.List(c, items, page, perPage, total)
}

// Package digest builds and delivers the weekly Overview Pipeline summary to
// Admins and Sales Managers (FR-CRM-124): a notification in the app's bell
// with last week's figures and, when SMTP is configured, an email that also
// lists what needs a question (stale Deals, slips, losses). Built from
// internal/overview, the same code as GET /pipeline/overview, so the summary
// and the page always agree. Its own package so both the scheduler
// (notifier.StartWeeklyDigest) and the Admin preview/test endpoints
// (handlers) can use it without an import cycle.
package digest

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/config"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/overview"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

const (
	// weeklyDigestSendHour is the local hour on Monday from which the digest
	// is due; the hourly check sends it on the first tick at or after it.
	weeklyDigestSendHour = 8
	// digestListLimit caps each list (stale, slipped, lost) in the email.
	digestListLimit = 10
	// digestCardScan is how many cards per lane the digest reads to pick
	// those lists from. Open lanes rank longest-waiting first, so a Deal that
	// slipped back this week sits at the end of its lane: reading only the
	// top digestListLimit would leave "Slipped back" empty on a busy lane.
	digestCardScan = 500
)

// SendMail delivers one digest email. A variable so tests can capture sends
// instead of dialing SMTP; production code never reassigns it.
var SendMail = utils.SendMail

// Weekly is one rendered digest: what would be (or was) sent, to whom,
// for which week.
type Weekly struct {
	// Subject and Body are the email.
	Subject string
	Body    string
	// UserIDs: every active Admin and Sales Manager, who get it in the bell.
	UserIDs []uint
	// Recipients: the email addresses of those who have one.
	Recipients []string
	Week       overview.Window
	Highlights Highlights
}

// Highlights are the week's headline figures, stored as the notification's
// data so the app can word them in the reader's language.
type Highlights struct {
	WeekFrom          string  `json:"week_from"` // Monday, YYYY-MM-DD
	WeekTo            string  `json:"week_to"`   // Sunday, YYYY-MM-DD
	NewLeads          int64   `json:"new_leads"`
	NewDeals          int64   `json:"new_deals"`
	Won               int64   `json:"won"`
	WonValue          float64 `json:"won_value"`
	Lost              int64   `json:"lost"`
	StaleDeals        int64   `json:"stale_deals"`
	StaleValue        float64 `json:"stale_value"`
	OpenPipelineValue float64 `json:"open_pipeline_value"`
	// Test: sent by an Admin from CRM Settings, not by the Monday schedule.
	Test bool `json:"test"`
}

func (h Highlights) data() (models.JSONMap, error) {
	raw, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	var m models.JSONMap
	err = json.Unmarshal(raw, &m)
	return m, err
}

// Notify puts the digest in the bell of each of userIDs. The scheduled one
// (test false) reaches a person once per week however often it is called, so
// a retry after a failed email doesn't notify anyone twice.
func Notify(db *gorm.DB, w Weekly, userIDs []uint, test bool, now time.Time) error {
	w.Highlights.Test = test
	data, err := w.Highlights.data()
	if err != nil {
		return fmt.Errorf("encode highlights: %w", err)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var told []uint
		if !test {
			if err := tx.Model(&models.Notification{}).
				Where("kind = ? AND data->>'week_from' = ? AND data->>'test' = 'false'", models.NotificationKindWeeklyDigest, w.Highlights.WeekFrom).
				Pluck("user_id", &told).Error; err != nil {
				return fmt.Errorf("load earlier notifications: %w", err)
			}
		}
		rows := make([]models.Notification, 0, len(userIDs))
		for _, id := range userIDs {
			if !slices.Contains(told, id) {
				rows = append(rows, models.Notification{
					UserID: id, Kind: models.NotificationKindWeeklyDigest, Title: w.Subject, Data: data, CreatedAt: now,
				})
			}
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Create(&rows).Error
	})
}

// MaybeSendWeekly delivers last week's digest if it's due: the digest is
// enabled, it's past Monday 08:00 local, and it hasn't gone out since this
// Monday began. If the server was down Monday morning, the next check
// catches up. Everyone gets it in the bell; the email goes out as well when
// SMTP is configured. Called hourly by notifier.StartWeeklyDigest.
func MaybeSendWeekly(db *gorm.DB, cfg *config.Config, now time.Time) error {
	var settings models.AppSettings
	if err := db.First(&settings).Error; err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	monday := calendar.WeekStart(now)
	if !settings.WeeklyDigestEnabled || now.Before(monday.Add(weeklyDigestSendHour*time.Hour)) {
		return nil
	}
	// Claim the week before sending, in one conditional UPDATE, so two API
	// instances (or an overlapping check) can't both send it. Released
	// again below if it couldn't be delivered, so the next check retries.
	claim := db.Model(&models.AppSettings{}).Where("id = ?", settings.ID).
		Where("last_weekly_digest_at IS NULL OR last_weekly_digest_at < ?", monday).
		UpdateColumn("last_weekly_digest_at", now)
	if claim.Error != nil {
		return fmt.Errorf("claim week: %w", claim.Error)
	}
	if claim.RowsAffected == 0 {
		return nil
	}
	release := func() error {
		return db.Model(&models.AppSettings{}).Where("id = ?", settings.ID).
			UpdateColumn("last_weekly_digest_at", settings.LastWeeklyDigestAt).Error
	}

	digest, err := BuildWeekly(db, cfg, now)
	if err == nil {
		err = Notify(db, digest, digest.UserIDs, false, now)
	}
	if err != nil {
		if rerr := release(); rerr != nil {
			log.Printf("weekly digest: release claim: %v", rerr)
		}
		return err
	}
	if !utils.MailEnabled(cfg) {
		return nil
	}
	sent := 0
	for _, to := range digest.Recipients {
		if err := SendMail(cfg, to, digest.Subject, digest.Body); err != nil {
			log.Printf("weekly digest: send to %s: %v", to, err)
			continue
		}
		sent++
	}
	// The week stays claimed unless every email failed (then retry the emails
	// next hour; the bell isn't filled twice). No recipients at all also
	// counts as done.
	if len(digest.Recipients) > 0 && sent == 0 {
		if err := release(); err != nil {
			return fmt.Errorf("every send failed; release claim: %w", err)
		}
		return fmt.Errorf("every send failed; will retry")
	}
	return nil
}

// BuildWeekly renders the digest for the full week (Monday–Sunday)
// before now's week, compared with the week before that.
func BuildWeekly(db *gorm.DB, cfg *config.Config, now time.Time) (Weekly, error) {
	monday := calendar.WeekStart(now)
	week := overview.Window{From: monday.AddDate(0, 0, -7), To: monday}
	ov, err := overview.Build(db, overview.Filters{}, week, overview.PreviousWindow(week), digestCardScan)
	if err != nil {
		return Weekly{}, fmt.Errorf("build overview: %w", err)
	}

	var recipients []models.User
	if err := db.Where("role IN ? AND is_active = ?", []models.Role{models.RoleAdmin, models.RoleSalesManager}, true).
		Order("id").Find(&recipients).Error; err != nil {
		return Weekly{}, fmt.Errorf("load recipients: %w", err)
	}
	userIDs := make([]uint, 0, len(recipients))
	emails := make([]string, 0, len(recipients))
	for _, u := range recipients {
		userIDs = append(userIDs, u.ID)
		if u.Email != "" {
			emails = append(emails, u.Email)
		}
	}

	names, err := ownerNames(db, ov)
	if err != nil {
		return Weekly{}, err
	}
	appURL := ""
	if cfg != nil {
		appURL = cfg.AppURL
	}
	last := week.To.AddDate(0, 0, -1)
	return Weekly{
		Subject:    fmt.Sprintf("Weekly pipeline review: %s - %s", week.From.Format("2 Jan"), last.Format("2 Jan 2006")),
		Body:       renderDigest(ov, week, names, appURL, now),
		UserIDs:    userIDs,
		Recipients: emails,
		Week:       week,
		Highlights: highlightsOf(ov, week),
	}, nil
}

func highlightsOf(ov overview.PipelineOverview, week overview.Window) Highlights {
	var lost int64
	for _, z := range ov.Zones {
		if z.Key != "deal" {
			continue
		}
		for _, l := range z.Lanes {
			if l.Kind == "lost" {
				lost += l.Count
			}
		}
	}
	return Highlights{
		WeekFrom: week.From.Format(time.DateOnly), WeekTo: week.To.AddDate(0, 0, -1).Format(time.DateOnly),
		NewLeads: ov.Summary.NewLeads.Current, NewDeals: ov.Summary.NewDeals.Current,
		Won: ov.Summary.Won.Current, WonValue: ov.Summary.Won.Value, Lost: lost,
		StaleDeals: ov.Highlight.StaleDeals, StaleValue: ov.Highlight.StaleDealValue,
		OpenPipelineValue: ov.Summary.OpenPipeline.Value,
	}
}

// ownerNames resolves every card owner in the payload to "First Last".
func ownerNames(db *gorm.DB, ov overview.PipelineOverview) (map[uint]string, error) {
	ids := map[uint]bool{}
	for _, z := range ov.Zones {
		for _, l := range z.Lanes {
			for _, c := range l.Cards {
				if c.AssignedTo != nil {
					ids[*c.AssignedTo] = true
				}
			}
		}
	}
	names := map[uint]string{}
	if len(ids) == 0 {
		return names, nil
	}
	list := make([]uint, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	var users []models.User
	if err := db.Unscoped().Where("id IN ?", list).Find(&users).Error; err != nil {
		return nil, fmt.Errorf("load owners: %w", err)
	}
	for _, u := range users {
		names[u.ID] = strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	return names, nil
}

var lostReasonLabels = map[string]string{
	"price": "Price", "timing": "Timing", "competitor": "Competitor", "no_budget": "No budget", "other": "Other",
}

// baht formats a value compactly with at most one decimal (฿850K, ฿1.6K,
// ฿4.7M), like the page's priceFormatCompact ('0,0.[0]a').
func baht(v float64) string {
	oneDecimal := func(x float64) string {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", math.Round(x*10)/10), ".0")
	}
	// Decide the unit on the rounded thousands figure, so ฿999,960 (which
	// rounds to 1,000.0K) reads ฿1M rather than ฿1000K.
	switch k := math.Round(v/100) / 10; {
	case k >= 1000:
		return "฿" + oneDecimal(v/1e6) + "M"
	case k >= 1:
		return "฿" + oneDecimal(v/1e3) + "K"
	default:
		return fmt.Sprintf("฿%.0f", v)
	}
}

func signed(n int64) string {
	if n > 0 {
		return fmt.Sprintf("+%d", n)
	}
	return fmt.Sprintf("%d", n)
}

// cohortLine reads e.g. "2 of 7 new Potential Customers became Leads (29%)"; verb is
// the rest of the sentence ("became Leads", "were Won").
func cohortLine(c overview.Cohort, from, verb string) string {
	if c.Cohort == 0 {
		return ""
	}
	pct := int64(math.Round(float64(c.Converted) * 100 / float64(c.Cohort))) // rounded, as on the page
	return fmt.Sprintf("   %d of %d new %s %s (%d%%)", c.Converted, c.Cohort, from, verb, pct)
}

// daysIn is whole calendar days since the card entered its lane.
func daysIn(c overview.Card, now time.Time) int {
	entered := c.CreatedAt
	if c.StageEnteredAt != nil {
		entered = *c.StageEnteredAt
	}
	d0 := time.Date(entered.Year(), entered.Month(), entered.Day(), 0, 0, 0, 0, time.Local)
	d1 := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	return int(d1.Sub(d0).Hours() / 24)
}

type digestRow struct {
	card overview.Card
	lane string
	days int
}

func renderDigest(ov overview.PipelineOverview, week overview.Window, names map[uint]string, appURL string, now time.Time) string {
	s := ov.Summary
	var b strings.Builder
	line := func(format string, a ...interface{}) { fmt.Fprintf(&b, format+"\n", a...) }
	owner := func(c overview.Card) string {
		if c.AssignedTo == nil {
			return "Unassigned"
		}
		if n := names[*c.AssignedTo]; n != "" {
			return n
		}
		return "Unassigned"
	}

	line("Weekly pipeline review: %s - %s", week.From.Format("Mon 2 Jan"), week.To.AddDate(0, 0, -1).Format("Mon 2 Jan 2006"))
	line("Compared with the week before.")
	line("")
	line("SUMMARY")
	// Labels padded to one width so the figures line up.
	label := func(name string) string { return fmt.Sprintf("  %-24s", name) }
	line("%s%d (%s)", label("New Potential Customers"), s.NewProspects.Current, signed(s.NewProspects.Current-s.NewProspects.Previous))
	line("%s%d (%s)%s", label("New Leads"), s.NewLeads.Current, signed(s.NewLeads.Current-s.NewLeads.Previous), cohortLine(s.Conversion.ProspectToLead, "Potential Customers", "became Leads"))
	line("%s%d (%s)%s", label("New Deals"), s.NewDeals.Current, signed(s.NewDeals.Current-s.NewDeals.Previous), cohortLine(s.Conversion.LeadToDeal, "Leads", "became Deals"))
	line("%s%d, %s (%s)%s", label("Won"), s.Won.Current, baht(s.Won.Value), signed(s.Won.Current-s.Won.Previous), cohortLine(s.Conversion.DealToWon, "Deals", "were Won"))
	line("%s%s across %d deals, weighted %s", label("Open pipeline"), baht(s.OpenPipeline.Value), s.OpenPipeline.Count, baht(s.OpenPipeline.WeightedValue))
	line("")

	var stale, slipped, lost []digestRow
	for _, z := range ov.Zones {
		if z.Key != "deal" {
			continue
		}
		for _, l := range z.Lanes {
			for _, c := range l.Cards {
				row := digestRow{card: c, lane: l.Name, days: daysIn(c, now)}
				switch {
				case l.Kind == "lost":
					lost = append(lost, row)
				case !l.Terminal:
					if l.StaleDays > 0 && row.days > l.StaleDays {
						stale = append(stale, row)
					}
					entered := c.CreatedAt
					if c.StageEnteredAt != nil {
						entered = *c.StageEnteredAt
					}
					if c.Direction == "backward" && !entered.Before(week.From) && entered.Before(week.To) {
						slipped = append(slipped, row)
					}
				}
			}
		}
	}
	sort.SliceStable(stale, func(i, j int) bool { return stale[i].days > stale[j].days })
	limitRows := func(rows []digestRow) []digestRow {
		if len(rows) > digestListLimit {
			return rows[:digestListLimit]
		}
		return rows
	}

	h := ov.Highlight
	line("NEEDS ATTENTION")
	if h.StaleDeals == 0 && h.Slipped == 0 && len(lost) == 0 {
		line("  Nothing stale, slipped or lost. Nice week.")
	}
	if h.StaleDeals > 0 {
		line("  %d open deals worth %s are past their stage's stale limit. Longest waiting:", h.StaleDeals, baht(h.StaleDealValue))
		for _, r := range limitRows(stale) {
			line("    - %s (%s): %s for %d days, %s, %s", r.card.Name, r.card.CompanyName, r.lane, r.days, baht(r.card.Value), owner(r.card))
		}
	}
	if len(slipped) > 0 {
		line("  Slipped back this week:")
		for _, r := range limitRows(slipped) {
			line("    - %s (%s): %s -> %s, %s, %s", r.card.Name, r.card.CompanyName, r.card.PreviousStage, r.lane, baht(r.card.Value), owner(r.card))
		}
	}
	if len(lost) > 0 {
		line("  Lost this week:")
		for _, r := range limitRows(lost) {
			reason := "no reason recorded"
			if r.card.LostReason != nil && *r.card.LostReason != "" {
				reason = lostReasonLabels[*r.card.LostReason]
				if reason == "" {
					reason = *r.card.LostReason
				}
			}
			line("    - %s (%s): %s, %s", r.card.Name, r.card.CompanyName, baht(r.card.Value), reason)
		}
	}
	line("  Moved this week: %d, of which slipped back: %d. Stale across all stages: %d.", h.Moved, h.Slipped, h.Stale)
	line("")
	if appURL != "" {
		line("Open the Overview Pipeline for this week:")
		line("%s/crm/overview-pipeline?period=lastWeek", strings.TrimRight(appURL, "/"))
		line("")
	}
	line("You get this because you're an Admin or Sales Manager. An Admin can turn it off in CRM Settings.")
	return b.String()
}

package handlers

import (
	"time"

	"gorm.io/gorm"

	"github.com/igeargeek/sales-system-api/internal/calendar"
	"github.com/igeargeek/sales-system-api/internal/models"
	"github.com/igeargeek/sales-system-api/internal/utils"
)

const (
	// coverageMinClosedDeals: with fewer Won + Lost Deals in the last 12
	// months than this, the win rate says too little to plan on.
	coverageMinClosedDeals = 10
	// coverageDefaultNeeded is the coverage asked for until then: the common
	// "3x pipeline" rule, a 1 in 3 win rate.
	coverageDefaultNeeded = 3.0
)

type coverageStatus string

const (
	coverageNoTarget  coverageStatus = "no_target"
	coverageTargetMet coverageStatus = "target_met"
	coverageOnTrack   coverageStatus = "on_track"
	coverageBelow     coverageStatus = "below"
)

// pipelineCoverage answers "is there enough in the pipeline to make this
// quarter's target?" (FR-CRM-058). Every figure is company-wide, whatever
// the dashboard's filters say: the target is, so one rep's pipeline against
// it would always look short.
type pipelineCoverage struct {
	Status coverageStatus `json:"status"`
	// Ratio is QuarterPipelineValue / RemainingTarget, 0 when nothing remains.
	Ratio float64 `json:"ratio"`
	// Needed is the ratio that makes the target at the current win rate:
	// winning 1 in 3 takes 3x. on_track means Ratio >= Needed.
	Needed float64 `json:"needed"`
	// WinRate over the last 12 months, in percent. Nil while too few Deals
	// closed to tell, and Needed is coverageDefaultNeeded.
	WinRate *float64 `json:"win_rate"`
	// QuarterPipelineValue: open Deals expected to close this quarter.
	QuarterPipelineValue float64 `json:"quarter_pipeline_value"`
	// QuarterWonValue: Deals won this quarter.
	QuarterWonValue float64 `json:"quarter_won_value"`
	// RemainingTarget: the quarter's target less QuarterWonValue, 0 once met.
	RemainingTarget float64 `json:"remaining_target"`
}

// newPipelineCoverage is the rule itself, apart from the queries.
func newPipelineCoverage(pipeline, won, target float64, wonCount, lostCount int64) pipelineCoverage {
	c := pipelineCoverage{Needed: coverageDefaultNeeded, QuarterPipelineValue: pipeline, QuarterWonValue: won}
	if wonCount > 0 && wonCount+lostCount >= coverageMinClosedDeals {
		rate := winRate(wonCount, lostCount)
		c.WinRate = &rate
		// 1 ÷ win rate, from the counts: 100 / 33.33… lands a hair above 3
		// and would call exactly enough short.
		c.Needed = float64(wonCount+lostCount) / float64(wonCount)
	}
	if target <= 0 {
		c.Status = coverageNoTarget
		return c
	}
	c.RemainingTarget = max(target-won, 0)
	if c.RemainingTarget == 0 {
		c.Status = coverageTargetMet
		return c
	}
	c.Ratio = pipeline / c.RemainingTarget
	c.Status = coverageBelow
	if c.Ratio >= c.Needed {
		c.Status = coverageOnTrack
	}
	return c
}

// coverageDeals is what newPipelineCoverage needs from the deals table, read
// apart from the target so both can run alongside the other aggregates.
type coverageDeals struct {
	Pipeline, Won       float64
	WonCount, LostCount int64
}

func (h *DashboardHandler) coverageDeals(now time.Time) coverageDeals {
	all := func() *gorm.DB { return h.DB.Model(&models.Deal{}) }
	d := coverageDeals{Pipeline: closeDatePipeline(openDealCloseDates(all()), now).QuarterValue}

	// Server-local midnight on the quarter's first day (QuarterStart is a
	// calendar day, not an instant).
	day := calendar.QuarterStart(calendar.Today(now))
	quarterStart := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)
	all().Where("status = ? AND won_at >= ?", models.DealStatusWon, quarterStart).
		Select("COALESCE(SUM(value), 0)").Scan(&d.Won)

	lastYear := newDealWindows(utils.DateRange{}, "last12")
	lastYear.won.apply(all()).Count(&d.WonCount)
	lastYear.lost.apply(all()).Count(&d.LostCount)
	return d
}

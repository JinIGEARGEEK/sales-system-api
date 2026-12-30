package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newPipelineCoverage judges the quarter's pipeline against what is left of
// the target at the real win rate, not against 1.0x of the whole target.
func TestNewPipelineCoverage(t *testing.T) {
	for name, tc := range map[string]struct {
		pipeline, won, target float64
		wonCount, lostCount   int64
		status                coverageStatus
		ratio, needed         float64
	}{
		"1.6x at a 1 in 3 win rate is short": {1_600_000, 0, 1_000_000, 10, 20, coverageBelow, 1.6, 3},
		"the same pipeline at 80% is enough": {1_600_000, 0, 1_000_000, 24, 6, coverageOnTrack, 1.6, 1.25},
		"what was won comes off the target":  {1_600_000, 500_000, 1_000_000, 10, 20, coverageOnTrack, 3.2, 3},
		"exactly enough":                     {3_000_000, 0, 1_000_000, 10, 20, coverageOnTrack, 3, 3},
		"target met":                         {100, 1_000_000, 1_000_000, 10, 20, coverageTargetMet, 0, 3},
		"no target":                          {1_600_000, 0, 0, 10, 20, coverageNoTarget, 0, 3},
		"too few closed deals: 3x":           {2_900_000, 0, 1_000_000, 9, 0, coverageBelow, 2.9, 3},
		"nothing won yet: 3x":                {3_100_000, 0, 1_000_000, 0, 30, coverageOnTrack, 3.1, 3},
	} {
		c := newPipelineCoverage(tc.pipeline, tc.won, tc.target, tc.wonCount, tc.lostCount)
		assert.Equal(t, tc.status, c.Status, name)
		assert.InDelta(t, tc.ratio, c.Ratio, 1e-9, name)
		assert.InDelta(t, tc.needed, c.Needed, 1e-9, name)
	}

	assert.Nil(t, newPipelineCoverage(1, 0, 1, 9, 0).WinRate, "9 closed Deals are too few")
	rate := newPipelineCoverage(1, 0, 1, 5, 5).WinRate
	require.NotNil(t, rate)
	assert.Equal(t, 50.0, *rate)
}

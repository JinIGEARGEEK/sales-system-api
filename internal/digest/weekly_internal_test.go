package digest

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/igeargeek/sales-system-api/internal/overview"
)

// baht matches the page's priceFormatCompact ('0,0.[0]a'): one decimal at
// most, and a value that rounds up to the next unit moves to it.
func TestBaht(t *testing.T) {
	for in, want := range map[float64]string{
		0: "฿0", 950: "฿1K", 1550: "฿1.6K", 850000: "฿850K",
		999949: "฿999.9K", 999950: "฿1M", 4700000: "฿4.7M", 12000000: "฿12M",
	} {
		assert.Equal(t, want, baht(in), "%v", in)
	}
}

// cohortLine rounds the percentage the way the page does (2 of 7 = 29%).
func TestCohortLineRounds(t *testing.T) {
	assert.Contains(t, cohortLine(overview.Cohort{Cohort: 7, Converted: 2}, "Prospects", "became Leads"), "(29%)")
	assert.Empty(t, cohortLine(overview.Cohort{}, "Prospects", "became Leads"))
}

// TestRenderDigest_PotentialCustomersWording guards the summary's wording
// (Prospects are "Potential Customers" in the product) and that the padded
// labels keep every figure in one column.
func TestRenderDigest_PotentialCustomersWording(t *testing.T) {
	var ov overview.PipelineOverview
	ov.Summary.NewProspects.Current = 7
	ov.Summary.NewLeads.Current = 2
	ov.Summary.Conversion.ProspectToLead = overview.Cohort{Cohort: 7, Converted: 2}
	out := renderDigest(ov, overview.Window{From: time.Now().AddDate(0, 0, -7), To: time.Now()}, nil, "", time.Now())

	if !strings.Contains(out, "  New Potential Customers 7 (+7)") {
		t.Fatalf("missing New Potential Customers line:\n%s", out)
	}
	if !strings.Contains(out, "2 of 7 new Potential Customers became Leads (29%)") {
		t.Fatalf("missing cohort wording:\n%s", out)
	}
	if strings.Contains(out, "Prospect") {
		t.Fatalf("digest still says Prospect:\n%s", out)
	}
	// Every summary figure starts in the same column.
	col := -1
	for _, l := range strings.Split(out, "\n") {
		for _, label := range []string{"New Potential Customers", "New Leads", "New Deals", "Won", "Open pipeline"} {
			if !strings.HasPrefix(l, "  "+label+" ") {
				continue
			}
			rest := l[2+len(label):]
			pos := len(l) - len(strings.TrimLeft(rest, " "))
			if col == -1 {
				col = pos
			} else if pos != col {
				t.Fatalf("figures not aligned (%d vs %d):\n%s", pos, col, out)
			}
		}
	}
}

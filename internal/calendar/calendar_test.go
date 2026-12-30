package calendar

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// A timestamp is read by its server-local date, so a JS Date for local
// midnight on the 1st ("…T17:00:00.000Z" the day before) stays on the 1st.
func TestParseLocalDay(t *testing.T) {
	cases := []struct {
		in   string
		want time.Time
		ok   bool
	}{
		{"2026-10-01", time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), true},
		{"2026-09-30T17:00:00.000Z", time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), true},
		{"2026-10-01T00:00:00.000Z", time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), true},
		{"2026-10-01T23:59:00+07:00", time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), true},
		{"not-a-date", time.Time{}, false},
		{"", time.Time{}, false},
	}
	for _, tc := range cases {
		got, ok := ParseLocalDay(tc.in)
		assert.Equal(t, tc.ok, ok, tc.in)
		assert.True(t, got.Equal(tc.want), "%s: got %s", tc.in, got)
	}
}

func TestLocalDaysBetween(t *testing.T) {
	now := time.Date(2026, 9, 27, 9, 0, 0, 0, time.Local)
	assert.Equal(t, 0, LocalDaysBetween(time.Date(2026, 9, 27, 0, 0, 0, 0, time.Local), now))
	assert.Equal(t, 31, LocalDaysBetween(time.Date(2026, 8, 27, 23, 0, 0, 0, time.Local), now))
	assert.Equal(t, -3, LocalDaysBetween(time.Date(2026, 9, 30, 0, 0, 0, 0, time.Local), now))
	assert.Equal(t, 1, LocalDaysBetween(time.Date(2026, 9, 27, 16, 59, 0, 0, time.UTC), time.Date(2026, 9, 27, 17, 0, 0, 0, time.UTC)), "local midnight")
}

func TestQuarterStart(t *testing.T) {
	cases := map[string]string{
		"2026-01-01": "2026-01-01",
		"2026-03-31": "2026-01-01",
		"2026-04-01": "2026-04-01",
		"2026-09-30": "2026-07-01",
		"2026-10-01": "2026-10-01",
		"2026-12-31": "2026-10-01",
	}
	for in, want := range cases {
		day, err := Parse(in)
		assert.NoError(t, err)
		assert.Equal(t, want, QuarterStart(day).Format(dateLayout), in)
	}
}

func TestAddMonthsAndWeekStart(t *testing.T) {
	jan31, _ := Parse("2027-01-31")
	assert.Equal(t, "2027-02-28", AddMonths(jan31, 1).Format(dateLayout))
	assert.Equal(t, "2027-03-31", AddMonths(jan31, 2).Format(dateLayout))
	for _, day := range []int{28, 30, 31} {
		assert.Equal(t, "2026-12-28", WeekStart(time.Date(2026, 12, day, 23, 0, 0, 0, time.Local)).Format(dateLayout), "Monday")
	}
	assert.Equal(t, "2026-12-28", WeekStart(time.Date(2027, 1, 3, 1, 0, 0, 0, time.Local)).Format(dateLayout), "Sunday ends the week")
}

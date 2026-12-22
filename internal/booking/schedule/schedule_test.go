package schedule

import (
	"testing"
	"time"
)

func TestUpcomingIST(t *testing.T) {
	for _, tc := range []struct {
		utc, date, first, last string
		n                      int
	}{
		{"2026-12-19T18:30:00Z", "20261220", "1000", "1100", 5},
		{"2026-12-20T04:29:59Z", "20261220", "1000", "1100", 5},
		{"2026-12-20T04:30:00Z", "20261220", "1015", "1115", 5},
		{"2026-12-20T13:30:00Z", "20261220", "1915", "1945", 3},
		{"2026-12-20T14:14:59Z", "20261220", "1945", "1945", 1},
		{"2026-12-20T14:15:00Z", "20261220", "", "", 0},
		{"2026-12-20T14:30:00Z", "20261220", "", "", 0},
		{"2026-12-20T18:30:00Z", "20261221", "1000", "1100", 5},
	} {
		now, err := time.Parse(time.RFC3339, tc.utc)
		date, ids := Upcoming(now)
		if err != nil || date != tc.date || len(ids) != tc.n || tc.n > 0 && (ids[0] != date+"-"+tc.first || ids[tc.n-1] != date+"-"+tc.last) {
			t.Errorf("%s: %s %v", tc.utc, date, ids)
		}
	}
}

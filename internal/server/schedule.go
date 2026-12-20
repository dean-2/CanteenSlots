package server

import (
	"context"
	"slices"
	"sync"
	"time"
)

var ist = time.FixedZone("IST", 19800)

// Both portals share one schedule. Hold a read lock for a whole request so
// menu reads and transactional writes always use the same service day.
var calendar struct {
	sync.RWMutex
	rolling bool
	date    string
}

func upcoming(now time.Time) (string, []string) {
	now = now.In(ist)
	day := now.Format("20060102")
	start := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, ist)
	ids := []string{}
	for end := start.Add(10 * time.Hour); start.Before(end) && len(ids) < 5; start = start.Add(15 * time.Minute) {
		if start.After(now) {
			ids = append(ids, start.Format("20060102-1504"))
		}
	}
	return day, ids
}

func (s store) lockSchedule(ctx context.Context, now func() time.Time) error {
	for {
		calendar.RLock()
		date, ids := upcoming(now())
		if date == calendar.date && slices.Equal(ids, windows) {
			return nil
		}
		calendar.RUnlock()
		calendar.Lock()
		date, ids = upcoming(now())
		var err error
		if date != calendar.date {
			previous := calendar.date
			calendar.date = date
			err = s.seedMenu(ctx)
			if err != nil {
				calendar.date = previous
			}
		}
		if err == nil && !slices.Equal(ids, windows) {
			var missing []string
			for _, id := range ids {
				if !slices.Contains(windows, id) {
					missing = append(missing, id)
				}
			}
			err = s.seedWindows(ctx, missing, 3)
			if err == nil {
				windows = ids
			}
		}
		calendar.Unlock()
		if err != nil {
			return err
		}
	}
}

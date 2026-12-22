package booking

import (
	"context"
	"slices"
	"time"

	"canteenslots/internal/booking/schedule"
)

// LockSchedule refreshes the service day and leaves the shared read lock held
// on success. The caller must defer schedule.Calendar.RUnlock().
func (s Store) LockSchedule(ctx context.Context, now func() time.Time) error {
	for {
		schedule.Calendar.RLock()
		date, ids := schedule.Upcoming(now())
		if date == schedule.Calendar.Date && slices.Equal(ids, schedule.Calendar.Windows) {
			return nil
		}
		schedule.Calendar.RUnlock()
		schedule.Calendar.Lock()
		date, ids = schedule.Upcoming(now())
		var err error
		if date != schedule.Calendar.Date {
			previous := schedule.Calendar.Date
			schedule.Calendar.Date = date
			err = s.SeedMenu(ctx)
			if err != nil {
				schedule.Calendar.Date = previous
			}
		}
		if err == nil && !slices.Equal(ids, schedule.Calendar.Windows) {
			var missing []string
			for _, id := range ids {
				if !slices.Contains(schedule.Calendar.Windows, id) {
					missing = append(missing, id)
				}
			}
			err = s.seedWindows(ctx, missing, 3)
			if err == nil {
				schedule.Calendar.Windows = ids
			}
		}
		schedule.Calendar.Unlock()
		if err != nil {
			return err
		}
	}
}

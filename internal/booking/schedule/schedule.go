package schedule

import (
	"sync"
	"time"
)

var IST = time.FixedZone("IST", 19800)

// Both portals share one schedule. Hold a read lock for a whole request so
// menu reads and transactional writes always use the same service day.
var Calendar = struct {
	sync.RWMutex
	Rolling bool
	Date    string
	Windows []string
}{Windows: []string{First, Later}}

func Upcoming(now time.Time) (string, []string) {
	now = now.In(IST)
	day := now.Format("20060102")
	start := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, IST)
	ids := []string{}
	for end := start.Add(10 * time.Hour); start.Before(end) && len(ids) < 5; start = start.Add(15 * time.Minute) {
		if start.After(now) {
			ids = append(ids, start.Format("20060102-1504"))
		}
	}
	return day, ids
}

func ServiceDate() string {
	if Calendar.Rolling {
		return Calendar.Date
	}
	return Calendar.Windows[0][:8]
}

const First = "20261227-1230"
const Later = "20261227-1245"

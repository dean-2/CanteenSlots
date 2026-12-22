package dashboard

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

// A single application instance owns writes. Share immutable rows between polls.
// Transactions still validate against storage. A cold start or reconciliation
// scans once, then committed changes only require reading the affected keys.
type Cache struct {
	sync.Mutex
	until                  time.Time
	day                    string
	rows                   map[string]storage.Item
	dirty                  map[string]bool
	menu, active, activity []storage.Item
	history                map[string][]storage.Item
}

type CacheKey struct{}
type PageKey struct{}
type AfterKey struct{}

func HistoryID(row storage.Item) string {
	pk := storage.Value(row, "pk")
	return pk[strings.LastIndexByte(pk, '#')+1:]
}

const PageSize = 25

func Changed(ctx context.Context, keys ...string) {
	d, _ := ctx.Value(CacheKey{}).(*Cache)
	if d == nil {
		return
	}
	d.Lock()
	defer d.Unlock()
	if d.rows == nil {
		return
	}
	for _, k := range keys {
		if !strings.HasPrefix(k, "IMAGE#") {
			d.dirty[k] = true
		}
	}
}

func (d *Cache) index() {
	d.menu, d.active, d.activity = nil, nil, nil
	d.history = map[string][]storage.Item{}
	for k, row := range d.rows {
		switch {
		case strings.HasPrefix(k, inventory.Key("")):
			d.menu = append(d.menu, row)
		case strings.HasPrefix(k, "AUDIT#"):
			d.activity = append(d.activity, row)
		case strings.HasPrefix(k, "BOOKING#"):
			u := storage.Value(row, "owner")
			if u == "" {
				continue
			}
			if Finished(storage.Value(row, "state")) {
				d.history[u] = append(d.history[u], row)
			} else {
				d.active = append(d.active, row)
			}
		}
	}
	newest := func(rows []storage.Item, field string) {
		sort.Slice(rows, func(i, j int) bool {
			a, b := storage.Integer(rows[i], field), storage.Integer(rows[j], field)
			if a == b {
				return storage.Value(rows[i], "pk") < storage.Value(rows[j], "pk")
			}
			return a > b
		})
	}
	newest(d.activity, "at")
	for _, h := range d.history {
		newest(h, "createdAt")
	}
}

func Finished(state string) bool { return state == "Collected" || state == "Missed" }

func (d *Cache) List(ctx context.Context, f storage.Table, menu bool) ([]storage.Item, bool, error) {
	page, ok := ctx.Value(PageKey{}).(int)
	if !ok {
		rows, err := f.Scan(ctx)
		return rows, false, err
	} // legacy API

	d.Lock()
	defer d.Unlock()
	if d.day != schedule.ServiceDate() || time.Now().After(d.until) {
		rows, err := f.Scan(ctx)
		if err != nil {
			return nil, false, err
		}
		d.rows = map[string]storage.Item{}
		for _, row := range rows {
			k := storage.Value(row, "pk")
			if strings.HasPrefix(k, "BOOKING#") || strings.HasPrefix(k, "SLOT#") || strings.HasPrefix(k, "AUDIT#") || strings.HasPrefix(k, inventory.Key("")) {
				d.rows[k] = row
			}
		}
		d.dirty = map[string]bool{}
		d.day = schedule.ServiceDate()
		d.until = time.Now().Add(5 * time.Minute)
		d.index()
	}
	for _, id := range schedule.Calendar.Windows {
		if d.rows["SLOT#"+id] == nil {
			d.dirty["SLOT#"+id] = true
		}
	}
	if len(d.dirty) > 0 {
		for k := range d.dirty {
			row, err := f.Read(ctx, k)
			if err != nil {
				return nil, false, err
			}
			if row != nil {
				d.rows[k] = row
			}
		}
		clear(d.dirty)
		d.index()
	}
	if menu {
		return d.menu, false, nil
	}
	u := auth.Owner(ctx)
	staff := auth.RoleFor(u) == "canteen"
	history := d.history[u]
	if staff {
		history = d.activity
	}
	start := min(page*PageSize, len(history))
	// Seek in this account's history only. Newer inserts must not shift older pages.
	if after, _ := ctx.Value(AfterKey{}).(string); after != "" {
		start = len(history)
		for n, row := range history {
			if HistoryID(row) == after {
				start = n + 1
				break
			}
		}
	}
	end := min(start+PageSize, len(history))
	rows := append([]storage.Item{}, history[start:end]...)
	for _, r := range d.active {
		if staff || storage.Value(r, "owner") == u {
			rows = append(rows, r)
		}
	}
	ids := map[string]bool{}
	for _, id := range schedule.Calendar.Windows {
		ids[id] = true
	}
	for _, row := range rows {
		if id := storage.Value(row, "slotId"); id != "" {
			ids[id] = true
		}
	}
	for id := range ids {
		if row := d.rows["SLOT#"+id]; row != nil {
			rows = append(rows, row)
		}
	}
	return rows, end < len(history), nil
}

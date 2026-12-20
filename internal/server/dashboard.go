package server

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// A single application instance owns writes. Share immutable rows between polls.
// Transactions still validate against storage. A cold start or reconciliation
// scans once, then committed changes only require reading the affected keys.
type dashboard struct {
	sync.Mutex
	until                  time.Time
	day                    string
	rows                   map[string]item
	dirty                  map[string]bool
	menu, active, activity []item
	history                map[string][]item
}
type dashboardKey struct{}
type pageKey struct{}
type afterKey struct{}

func historyID(row item) string {
	pk := value(row, "pk")
	return pk[strings.LastIndexByte(pk, '#')+1:]
}

const pageSize = 25

func changed(ctx context.Context, keys ...string) {
	d, _ := ctx.Value(dashboardKey{}).(*dashboard)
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

func (d *dashboard) index() {
	d.menu, d.active, d.activity = nil, nil, nil
	d.history = map[string][]item{}
	for k, row := range d.rows {
		switch {
		case strings.HasPrefix(k, menuKey("")):
			d.menu = append(d.menu, row)
		case strings.HasPrefix(k, "AUDIT#"):
			d.activity = append(d.activity, row)
		case strings.HasPrefix(k, "BOOKING#"):
			u := value(row, "owner")
			if u == "" {
				continue
			}
			if finished(value(row, "state")) {
				d.history[u] = append(d.history[u], row)
			} else {
				d.active = append(d.active, row)
			}
		}
	}
	newest := func(rows []item, field string) {
		sort.Slice(rows, func(i, j int) bool {
			a, b := integer(rows[i], field), integer(rows[j], field)
			if a == b {
				return value(rows[i], "pk") < value(rows[j], "pk")
			}
			return a > b
		})
	}
	newest(d.activity, "at")
	for _, h := range d.history {
		newest(h, "createdAt")
	}
}

func finished(state string) bool { return state == "Collected" || state == "Missed" }

func (f *fair) dashboardRows(ctx context.Context, menu bool) ([]item, bool, error) {
	page, ok := ctx.Value(pageKey{}).(int)
	if !ok {
		rows, err := f.scan(ctx)
		return rows, false, err
	} // legacy API
	d := &f.dashboard
	d.Lock()
	defer d.Unlock()
	if d.day != serviceDate() || time.Now().After(d.until) {
		rows, err := f.scan(ctx)
		if err != nil {
			return nil, false, err
		}
		d.rows = map[string]item{}
		for _, row := range rows {
			k := value(row, "pk")
			if strings.HasPrefix(k, "BOOKING#") || strings.HasPrefix(k, "SLOT#") || strings.HasPrefix(k, "AUDIT#") || strings.HasPrefix(k, menuKey("")) {
				d.rows[k] = row
			}
		}
		d.dirty = map[string]bool{}
		d.day = serviceDate()
		d.until = time.Now().Add(5 * time.Minute)
		d.index()
	}
	for _, id := range windows {
		if d.rows["SLOT#"+id] == nil {
			d.dirty["SLOT#"+id] = true
		}
	}
	if len(d.dirty) > 0 {
		for k := range d.dirty {
			row, err := f.read(ctx, k)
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
	u := owner(ctx)
	staff := roleFor(u) == "canteen"
	history := d.history[u]
	if staff {
		history = d.activity
	}
	start := min(page*pageSize, len(history))
	// Seek in this account's history only. Newer inserts must not shift older pages.
	if after, _ := ctx.Value(afterKey{}).(string); after != "" {
		start = len(history)
		for n, row := range history {
			if historyID(row) == after {
				start = n + 1
				break
			}
		}
	}
	end := min(start+pageSize, len(history))
	rows := append([]item{}, history[start:end]...)
	for _, r := range d.active {
		if staff || value(r, "owner") == u {
			rows = append(rows, r)
		}
	}
	ids := map[string]bool{}
	for _, id := range windows {
		ids[id] = true
	}
	for _, row := range rows {
		if id := value(row, "slotId"); id != "" {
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

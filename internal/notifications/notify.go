package notifications

import (
	"context"
	"time"

	"canteenslots/internal/booking"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

func (a *Alerts) Notify(f storage.Table, c booking.Change) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	a.Lock()
	targets := map[string]Device{}
	for k, d := range a.devices {
		if time.Now().Before(d.Until) {
			targets[k] = d
		}
	}
	a.Unlock()
	for k, d := range targets {
		if c.Action == "ready" && d.User != c.Student {
			continue
		}
		active, e := f.Read(ctx, "ACTIVE#"+d.User+"#frostbite")
		if e != nil || active == nil {
			continue
		}
		id := storage.Value(active, "requestId")
		row, e := f.Read(ctx, "BOOKING#"+d.User+"#"+id)
		if e != nil || row == nil {
			continue
		}
		name := inventory.BookedItem(row).ItemName
		msg := name + " is ready. Show your code at Frostbite Kitchen."
		if c.Action == "delay" {
			if storage.Value(row, "slotId") != c.Target || storage.Value(row, "state") != "Reserved" {
				continue
			}
			s, e := f.Read(ctx, "SLOT#"+c.Target)
			if e != nil || storage.Revision(s) != c.Revision+1 {
				continue
			}
			msg = "Updated pickup time for " + name + ": " + time.Unix(storage.Integer(s, "startsAt")+60*c.Amount, 0).In(time.FixedZone("IST", 19800)).Format("3:04 PM") + " IST. Check your booking."
		} else if id != c.Target || storage.Value(row, "state") != "Ready" {
			continue
		}
		a.deliver(ctx, k, d, msg)
	}
}

package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/dashboard"
	"canteenslots/internal/httpapi"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

type windowView struct {
	booking.Slot
	Capacity, Revision, Delay int64
	Paused                    bool
}

type orderView struct {
	inventory.Snapshot
	ID, Student, Slot, State, Code string
	Created, Revision              int64
}

type entry struct {
	Actor, Action, Target, Change string
	At                            int64
}

func (f *fair) board(ctx context.Context, w http.ResponseWriter) {
	rows, more, e := f.cache.List(ctx, f.Table, false)
	if e != nil {
		httpapi.Fail(w, 503, "Could not refresh. Try again.")
		return
	}
	user := auth.Owner(ctx)
	role := auth.RoleFor(user)
	slots := []windowView{}
	orders := []orderView{}
	events := []entry{}
	for _, row := range rows {
		pk := storage.Value(row, "pk")
		switch {
		case strings.HasPrefix(pk, "SLOT#"):
			s, ok := booking.DecodeSlot(row, storage.Value(row, "slotId"), time.Now().Unix())
			if !ok {
				httpapi.Fail(w, 503, "Invalid window")
				return
			}
			slots = append(slots, windowView{s, storage.Integer(row, "capacity"), storage.Revision(row), max(0, storage.Integer(row, "delay")), !row["open"].(*types.AttributeValueMemberBOOL).Value})
		case strings.HasPrefix(pk, "BOOKING#"):
			u := storage.Value(row, "owner")
			if u == "" || role != "canteen" && u != user {
				continue
			}
			code := ""
			if role == "student" && u == user {
				code = storage.Value(row, "pickupCode")
			}
			orders = append(orders, orderView{inventory.BookedItem(row), storage.Value(row, "requestId"), u, storage.Value(row, "slotId"), storage.Value(row, "state"), code, storage.Integer(row, "createdAt"), storage.Revision(row)})
		case role == "canteen" && strings.HasPrefix(pk, "AUDIT#"):
			events = append(events, entry{storage.Value(row, "actor"), storage.Value(row, "action"), storage.Value(row, "target"), storage.Value(row, "change"), storage.Integer(row, "at")})
		}
	}
	visible := map[string]bool{}
	for _, id := range schedule.Calendar.Windows {
		visible[id] = true
	}
	for _, o := range orders {
		if role != "canteen" || !dashboard.Finished(o.State) {
			visible[o.Slot] = true
		}
	}
	filtered := slots[:0]
	for _, s := range slots {
		if visible[s.ID] {
			filtered = append(filtered, s)
		}
	}
	// Cache.List puts the history slice before active orders and slots.
	next := ""
	if more {
		next = dashboard.HistoryID(rows[dashboard.PageSize-1])
	}
	httpapi.Respond(w, 200, map[string]any{"next": next, "more": more, "now": time.Now().Unix(), "upcoming": schedule.Calendar.Windows, "serviceDate": schedule.ServiceDate(), "rolling": schedule.Calendar.Rolling, "slots": filtered, "orders": orders, "events": events, "user": user})
}

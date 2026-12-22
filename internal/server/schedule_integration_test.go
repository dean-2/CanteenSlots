//go:build integration

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

func TestRollingService(t *testing.T) {
	old := schedule.Calendar.Windows
	defer func() {
		schedule.Calendar.Rolling = false
		schedule.Calendar.Date = ""
		schedule.Calendar.Windows = old
	}()
	now := time.Date(2099, 12, 27, 18, 44, 0, 0, schedule.IST)
	clock := func() time.Time { return now }
	schedule.Calendar.Rolling = true
	schedule.Calendar.Date, schedule.Calendar.Windows = schedule.Upcoming(now)
	s := fixture(t, "")
	advance := func(minutes int) {
		now = now.Add(time.Duration(minutes) * time.Minute)
		if err := s.LockSchedule(t.Context(), clock); err != nil {
			t.Fatal(err)
		}
		schedule.Calendar.RUnlock()
	}
	a := booking.Service{Repo: s, Now: clock}
	ctx := context.WithValue(t.Context(), auth.IdentityKey{}, "asha")
	r := booking.Request{RequestID: one, SlotID: schedule.Calendar.Windows[0]}
	status, res := a.Reserve(ctx, r)
	if status != 201 {
		t.Fatal(status, res.Status)
	}
	advance(1)
	if len(schedule.Calendar.Windows) != 4 || schedule.Calendar.Windows[0] != "20991227-1900" {
		t.Fatal(schedule.Calendar.Windows)
	}
	if status, res := a.Reserve(ctx, booking.Request{RequestID: two, SlotID: r.SlotID}); status != 409 || res.Status != "SLOT_CLOSED" {
		t.Fatal("expired slot accepted")
	}
	f := &fair{Store: s}
	payload, _ := json.Marshal(booking.Change{ID: actionID(), Action: "delay", Target: schedule.Calendar.Windows[3], Remaining: 2, Amount: 16})
	req := httptest.NewRequest("POST", "/api/action", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.Action(context.WithValue(t.Context(), auth.IdentityKey{}, "canteen"), f.push.Notify, w, req)
	if w.Code != 400 {
		t.Fatal("delay past closing", w.Code)
	}
	advance(60)
	if len(schedule.Calendar.Windows) != 0 {
		t.Fatal("bookings after cutoff")
	}
	advance(255)
	if schedule.ServiceDate() != "20991228" || len(schedule.Calendar.Windows) != 5 || schedule.Calendar.Windows[0] != "20991228-1000" {
		t.Fatal(schedule.ServiceDate(), schedule.Calendar.Windows)
	}
	if status, again := a.Reserve(ctx, r); status != 200 || again.Code != res.Code {
		t.Fatal("ticket lost after midnight")
	}
	dish, err := s.Read(ctx, inventory.Key(inventory.Noodles))
	if err != nil || storage.Integer(dish, "accepted") != 0 || storage.Value(dish, "name") != "Masala Noodles" {
		t.Fatal("daily menu not refreshed")
	}
	if status, res := a.Reserve(ctx, booking.Request{RequestID: two, SlotID: schedule.Calendar.Windows[0]}); status != 409 {
		t.Fatal("lost active order guard", status, res.Status)
	}
	advance(600)
	if len(schedule.Calendar.Windows) != 5 || schedule.Calendar.Windows[4] != "20991228-1115" {
		t.Fatal(schedule.Calendar.Windows)
	}
	row, err := s.Read(ctx, "SLOT#"+schedule.Calendar.Windows[4])
	if err != nil || storage.Integer(row, "remaining") != 3 {
		t.Fatal("new window missing")
	}
}

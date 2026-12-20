//go:build integration

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRollingService(t *testing.T) {
	old := windows
	defer func() { calendar.rolling = false; calendar.date = ""; windows = old }()
	now := time.Date(2099, 12, 27, 18, 44, 0, 0, ist)
	clock := func() time.Time { return now }
	calendar.rolling = true
	calendar.date, windows = upcoming(now)
	s := fixture(t, "")
	advance := func(minutes int) {
		now = now.Add(time.Duration(minutes) * time.Minute)
		if err := s.lockSchedule(t.Context(), clock); err != nil {
			t.Fatal(err)
		}
		calendar.RUnlock()
	}
	a := app{s, clock}
	ctx := context.WithValue(t.Context(), identityKey{}, "asha")
	r := request{RequestID: one, SlotID: windows[0]}
	status, res := a.reserve(ctx, r)
	if status != 201 {
		t.Fatal(status, res.Status)
	}
	advance(1)
	if len(windows) != 4 || windows[0] != "20991227-1900" {
		t.Fatal(windows)
	}
	if status, res := a.reserve(ctx, request{RequestID: two, SlotID: r.SlotID}); status != 409 || res.Status != "SLOT_CLOSED" {
		t.Fatal("expired slot accepted")
	}
	f := &fair{store: s}
	payload, _ := json.Marshal(change{ID: actionID(), Action: "delay", Target: windows[3], Remaining: 2, Amount: 16})
	req := httptest.NewRequest("POST", "/api/action", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.action(context.WithValue(t.Context(), identityKey{}, "canteen"), w, req)
	if w.Code != 400 {
		t.Fatal("delay past closing", w.Code)
	}
	advance(60)
	if len(windows) != 0 {
		t.Fatal("bookings after cutoff")
	}
	advance(255)
	if serviceDate() != "20991228" || len(windows) != 5 || windows[0] != "20991228-1000" {
		t.Fatal(serviceDate(), windows)
	}
	if status, again := a.reserve(ctx, r); status != 200 || again.Code != res.Code {
		t.Fatal("ticket lost after midnight")
	}
	dish, err := s.read(ctx, menuKey(noodles))
	if err != nil || integer(dish, "accepted") != 0 || value(dish, "name") != "Masala Noodles" {
		t.Fatal("daily menu not refreshed")
	}
	if status, res := a.reserve(ctx, request{RequestID: two, SlotID: windows[0]}); status != 409 {
		t.Fatal("lost active order guard", status, res.Status)
	}
	advance(600)
	if len(windows) != 5 || windows[4] != "20991228-1115" {
		t.Fatal(windows)
	}
	row, err := s.read(ctx, "SLOT#"+windows[4])
	if err != nil || integer(row, "remaining") != 3 {
		t.Fatal("new window missing")
	}
}

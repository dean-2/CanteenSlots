//go:build integration

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/dashboard"
	"canteenslots/internal/httpapi"
	"canteenslots/internal/menu"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

func TestMissedPickupAndDashboard(t *testing.T) {
	old := schedule.Calendar.Windows
	defer func() {
		schedule.Calendar.Windows = old
		schedule.Calendar.Rolling = false
		schedule.Calendar.Date = ""
	}()
	schedule.Calendar.Rolling = true
	schedule.Calendar.Date = "20200101"
	schedule.Calendar.Windows = []string{"20200101-1230", "20200101-1245"}
	s := fixture(t, "")
	f := &fair{Store: s}
	base := context.WithValue(t.Context(), dashboard.CacheKey{}, &f.cache)
	base = context.WithValue(base, dashboard.PageKey{}, 0)
	student := context.WithValue(base, auth.IdentityKey{}, "asha")
	staff := context.WithValue(base, auth.IdentityKey{}, "canteen")
	a := booking.Service{Repo: s, Now: func() time.Time { return time.Date(2020, 1, 1, 12, 0, 0, 0, schedule.IST) }}
	board := func(ctx context.Context, n int) {
		t.Helper()
		w := httptest.NewRecorder()
		f.board(ctx, w)
		var view struct{ Orders []orderView }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || len(view.Orders) != n {
			t.Fatalf("unexpected board for %s, status %d, count %d", auth.Owner(ctx), w.Code, len(view.Orders))
		}
	}
	board(student, 0)
	if status, _ := a.Reserve(student, booking.Request{RequestID: one, SlotID: schedule.Calendar.Windows[0]}); status != 201 {
		t.Fatal(status)
	}
	board(student, 1)
	board(staff, 1)
	board(context.WithValue(base, auth.IdentityKey{}, "dev"), 0)
	call := func(ctx context.Context, c booking.Change, want int) {
		t.Helper()
		payload, _ := json.Marshal(c)
		r := httptest.NewRequest("POST", "/api/action", bytes.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.Action(ctx, f.push.Notify, w, r)
		if w.Code != want {
			t.Fatalf("%s want %d got %d", c.Action, want, w.Code)
		}
	}
	call(staff, booking.Change{ID: actionID(), Action: "pause", Target: schedule.Calendar.Windows[0], Remaining: 1}, 409)
	call(staff, booking.Change{ID: actionID(), Action: "delay", Target: schedule.Calendar.Windows[0], Remaining: 1, Amount: 10}, 409)
	c := booking.Change{ID: actionID(), Action: "missed", Target: one, Student: "asha"}
	call(student, c, 403)
	call(staff, c, 200)
	call(staff, c, 200)
	c.ID = actionID()
	call(staff, c, 409)
	board(student, 1)
	board(staff, 0)
	rows, more, err := f.cache.List(staff, f.Table, false)
	if err != nil || more || len(rows) != 3 {
		t.Fatal("missing audit or slots")
	}
	row, _ := s.Read(student, booking.BookingKey(student, one))
	if storage.Value(row, "state") != "Missed" {
		t.Fatal("state")
	}
	slot, _ := s.Read(student, "SLOT#"+schedule.Calendar.Windows[0])
	if storage.Integer(slot, "remaining") != 1 {
		t.Fatal("capacity returned")
	}
	menuRows, _, err := f.cache.List(student, f.Table, true)
	if err != nil || len(menuRows) != 3 {
		t.Fatal("menu unavailable")
	}
	for _, d := range menuRows {
		if storage.Value(d, "itemId") == inventory.Noodles && storage.Integer(d, "accepted") != 1 {
			t.Fatal("stock returned")
		}
	}
	if status, _ := a.Reserve(student, booking.Request{RequestID: two, SlotID: schedule.Calendar.Windows[1]}); status != 201 {
		t.Fatal("active restriction not released", status)
	}
	for _, date := range []string{"", "20191231", "20200101"} {
		name := "Revised"
		revision := int64(3)
		in := menu.MenuEdit{ActionID: actionID(), Name: &name, Revision: &revision, ServiceDate: date}
		payload, _ := json.Marshal(in)
		r := httptest.NewRequest("PATCH", "/api/menu/"+inventory.Noodles, bytes.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		menu.Edit(staff, f.Table, w, r, inventory.Noodles)
		if date == schedule.ServiceDate() && w.Code != 200 || date != schedule.ServiceDate() && w.Code != 409 {
			t.Fatalf("menu date %q: %d", date, w.Code)
		}
	}
	board(student, 2)
}

func TestEarlyMissedPickup(t *testing.T) {
	old := schedule.Calendar.Windows
	defer func() { schedule.Calendar.Windows = old }()
	schedule.Calendar.Windows = []string{"20991227-1230", "20991227-1245"}
	s := fixture(t, "")
	f := &fair{Store: s}
	ctx := context.WithValue(t.Context(), auth.IdentityKey{}, "asha")
	if status, _ := (booking.Service{Repo: s, Now: time.Now}).Reserve(ctx, booking.Request{RequestID: one, SlotID: schedule.Calendar.Windows[0]}); status != 201 {
		t.Fatal(status)
	}
	payload, _ := json.Marshal(booking.Change{ID: actionID(), Action: "missed", Target: one, Student: "asha"})
	r := httptest.NewRequest("POST", "/api/action", bytes.NewReader(payload))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.Action(context.WithValue(ctx, auth.IdentityKey{}, "canteen"), f.push.Notify, w, r)
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
}

func TestDashboardCursorHTTP(t *testing.T) {
	f := menuFixture(t)
	if _, _, err := f.cache.List(context.WithValue(t.Context(), dashboard.PageKey{}, 0), f.Table, false); err != nil {
		t.Fatal(err)
	}

	add := func(n int) {
		pk := "AUDIT#canteen#" + actionID()
		row := storage.Key(pk)
		row["at"] = storage.Number(int64(n))
		if _, err := f.DB.PutItem(t.Context(), &dynamodb.PutItemInput{TableName: &f.Name, Item: row}); err != nil {
			t.Fatal(err)
		}
		dashboard.Changed(context.WithValue(t.Context(), dashboard.CacheKey{}, &f.cache), pk)
	}
	for i := 0; i <= dashboard.PageSize; i++ {
		add(i)
	}

	type result struct {
		Next   string
		Events []entry
	}
	requestPage := func(page, after string, want int) result {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/board", nil)
		r.AddCookie(&http.Cookie{Name: "staff_" + f.Name, Value: "canteen"})
		r.Header.Set("X-Canteen-Page", page)
		r.Header.Set("X-Canteen-After", after)
		w := httptest.NewRecorder()
		f.routes(true).ServeHTTP(w, r)
		var out result
		if w.Code != want || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("page %s: HTTP %d", page, w.Code)
		}
		return out
	}
	first := requestPage("0", "", 200)
	if len(first.Events) != dashboard.PageSize || !httpapi.UUID.MatchString(first.Next) {
		t.Fatal("missing continuation")
	}
	add(100)

	next := requestPage("1", first.Next, 200)
	if len(next.Events) != 1 || next.Events[0].At != 0 || next.Next != "" {
		t.Fatal("unstable continuation")
	}
	requestPage("1", "invalid", 400)
	requestPage("0", first.Next, 400)
}

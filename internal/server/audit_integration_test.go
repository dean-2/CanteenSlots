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
)

func TestMissedPickupAndDashboard(t *testing.T) {
	old := windows
	defer func() { windows = old; calendar.rolling = false; calendar.date = "" }()
	calendar.rolling = true
	calendar.date = "20200101"
	windows = []string{"20200101-1230", "20200101-1245"}
	s := fixture(t, "")
	f := &fair{store: s}
	base := context.WithValue(t.Context(), dashboardKey{}, &f.dashboard)
	base = context.WithValue(base, pageKey{}, 0)
	student := context.WithValue(base, identityKey{}, "asha")
	staff := context.WithValue(base, identityKey{}, "canteen")
	a := app{s, func() time.Time { return time.Date(2020, 1, 1, 12, 0, 0, 0, ist) }}
	board := func(ctx context.Context, n int) {
		t.Helper()
		w := httptest.NewRecorder()
		f.board(ctx, w)
		var view struct{ Orders []orderView }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || len(view.Orders) != n {
			t.Fatalf("unexpected board for %s, status %d, count %d", owner(ctx), w.Code, len(view.Orders))
		}
	}
	board(student, 0)
	if status, _ := a.reserve(student, request{RequestID: one, SlotID: windows[0]}); status != 201 {
		t.Fatal(status)
	}
	board(student, 1)
	board(staff, 1)
	board(context.WithValue(base, identityKey{}, "dev"), 0)
	call := func(ctx context.Context, c change, want int) {
		t.Helper()
		payload, _ := json.Marshal(c)
		r := httptest.NewRequest("POST", "/api/action", bytes.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.action(ctx, w, r)
		if w.Code != want {
			t.Fatalf("%s want %d got %d", c.Action, want, w.Code)
		}
	}
	call(staff, change{ID: actionID(), Action: "pause", Target: windows[0], Remaining: 1}, 409)
	call(staff, change{ID: actionID(), Action: "delay", Target: windows[0], Remaining: 1, Amount: 10}, 409)
	c := change{ID: actionID(), Action: "missed", Target: one, Student: "asha"}
	call(student, c, 403)
	call(staff, c, 200)
	call(staff, c, 200)
	c.ID = actionID()
	call(staff, c, 409)
	board(student, 1)
	board(staff, 0)
	rows, more, err := f.dashboardRows(staff, false)
	if err != nil || more || len(rows) != 3 {
		t.Fatal("missing audit or slots")
	}
	row, _ := s.read(student, bookingKey(student, one))
	if value(row, "state") != "Missed" {
		t.Fatal("state")
	}
	slot, _ := s.read(student, "SLOT#"+windows[0])
	if integer(slot, "remaining") != 1 {
		t.Fatal("capacity returned")
	}
	menu, _, err := f.dashboardRows(student, true)
	if err != nil || len(menu) != 3 {
		t.Fatal("menu unavailable")
	}
	for _, d := range menu {
		if value(d, "itemId") == noodles && integer(d, "accepted") != 1 {
			t.Fatal("stock returned")
		}
	}
	if status, _ := a.reserve(student, request{RequestID: two, SlotID: windows[1]}); status != 201 {
		t.Fatal("active restriction not released", status)
	}
	for _, date := range []string{"", "20191231", "20200101"} {
		name := "Revised"
		revision := int64(3)
		in := menuEdit{ActionID: actionID(), Name: &name, Revision: &revision, ServiceDate: date}
		payload, _ := json.Marshal(in)
		r := httptest.NewRequest("PATCH", "/api/menu/"+noodles, bytes.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.editMenu(staff, w, r, noodles)
		if date == serviceDate() && w.Code != 200 || date != serviceDate() && w.Code != 409 {
			t.Fatalf("menu date %q: %d", date, w.Code)
		}
	}
	board(student, 2)
}

func TestEarlyMissedPickup(t *testing.T) {
	old := windows
	defer func() { windows = old }()
	windows = []string{"20991227-1230", "20991227-1245"}
	s := fixture(t, "")
	f := &fair{store: s}
	ctx := context.WithValue(t.Context(), identityKey{}, "asha")
	if status, _ := (app{s, time.Now}).reserve(ctx, request{RequestID: one, SlotID: windows[0]}); status != 201 {
		t.Fatal(status)
	}
	payload, _ := json.Marshal(change{ID: actionID(), Action: "missed", Target: one, Student: "asha"})
	r := httptest.NewRequest("POST", "/api/action", bytes.NewReader(payload))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.action(context.WithValue(ctx, identityKey{}, "canteen"), w, r)
	if w.Code != 409 {
		t.Fatal(w.Code)
	}
}

func TestDashboardPagination(t *testing.T) {
	f := &fair{}
	d := &f.dashboard
	d.day = serviceDate()
	d.until = time.Now().Add(time.Minute)
	d.rows = map[string]item{}
	d.dirty = map[string]bool{}
	for _, id := range windows {
		d.rows["SLOT#"+id] = key("SLOT#" + id)
	}
	for i := 0; i < pageSize+2; i++ {
		pk := "AUDIT#canteen#" + actionID()
		row := key(pk)
		row["at"] = number(int64(i))
		d.rows[pk] = row
		pk = "BOOKING#asha#" + actionID()
		row = key(pk)
		row["createdAt"] = number(int64(i))
		row["owner"] = str("asha")
		row["state"] = str("Collected")
		d.rows[pk] = row
	}
	d.index()
	for _, user := range []string{"asha", "canteen"} {
		ctx := context.WithValue(t.Context(), identityKey{}, user)
		first, _, err := f.dashboardRows(context.WithValue(ctx, pageKey{}, 0), false)
		if err != nil {
			t.Fatal(err)
		}
		anchor := historyID(first[pageSize-1])
		for page, size := range []int{pageSize, 2, 0} {
			rows, more, err := f.dashboardRows(context.WithValue(ctx, pageKey{}, page), false)
			if err != nil || len(rows) != size+len(windows) || more != (page == 0) {
				t.Fatalf("page %d size %d", page, len(rows))
			}
			for i, row := range rows[:size] {
				field := "createdAt"
				if user == "canteen" {
					field = "at"
				}
				if integer(row, field) != int64(pageSize+1-page*pageSize-i) {
					t.Fatal("incorrect page order or visibility")
				}
			}
		}

		pk := "AUDIT#canteen#" + actionID()
		if user != "canteen" {
			pk = "BOOKING#asha#" + actionID()
		}
		row := key(pk)
		row["at"], row["createdAt"] = number(100), number(100)
		row["owner"], row["state"] = str(user), str("Collected")
		d.rows[pk] = row
		d.index()
		next, more, err := f.dashboardRows(context.WithValue(context.WithValue(ctx, pageKey{}, 1), afterKey{}, anchor), false)
		if err != nil || more || len(next) != 2+len(windows) || historyID(next[0]) == anchor {
			t.Fatal("new insertion shifted older page")
		}
	}
}

func TestDashboardCursorHTTP(t *testing.T) {
	f := menuFixture(t)
	if _, _, err := f.dashboardRows(context.WithValue(t.Context(), pageKey{}, 0), false); err != nil {
		t.Fatal(err)
	}
	d := &f.dashboard
	add := func(n int) {
		pk := "AUDIT#canteen#" + actionID()
		row := key(pk)
		row["at"] = number(int64(n))
		d.rows[pk] = row
	}
	for i := 0; i <= pageSize; i++ {
		add(i)
	}
	d.index()
	type result struct {
		Next   string
		Events []entry
	}
	requestPage := func(page, after string, want int) result {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/board", nil)
		r.AddCookie(&http.Cookie{Name: "staff_" + f.table, Value: "canteen"})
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
	if len(first.Events) != pageSize || !uuid.MatchString(first.Next) {
		t.Fatal("missing continuation")
	}
	add(100)
	d.index()
	next := requestPage("1", first.Next, 200)
	if len(next.Events) != 1 || next.Events[0].At != 0 || next.Next != "" {
		t.Fatal("unstable continuation")
	}
	requestPage("1", "invalid", 400)
	requestPage("0", first.Next, 400)
}

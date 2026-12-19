//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFair(t *testing.T) {
	s := fixture(t, "")
	f := newFair(s)
	// Keep the fixture date independent of the real wall clock.
	old := windows
	defer func() { windows = old }()
	windows = []string{"20991227-1230", "20991227-1245"}
	if e := s.initialize(t.Context(), 2); e != nil {
		t.Fatal(e)
	}
	student, staff := f.routes(false), f.routes(true)
	call := func(h http.Handler, ck *http.Cookie, path string, v any) *httptest.ResponseRecorder {
		data, _ := json.Marshal(v)
		method := "POST"
		if v == nil {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/"+path, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		if ck != nil {
			r.AddCookie(ck)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	check := func(w *httptest.ResponseRecorder, status int) string {
		t.Helper()
		if w.Code != status {
			t.Fatalf("want %d got %d %s", status, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	login := func(h http.Handler, name string) *http.Cookie {
		w := call(h, nil, "login", map[string]string{"user": name, "password": name + "-snow26"})
		check(w, 200)
		return w.Result().Cookies()[0]
	}
	check(call(student, nil, "board", nil), 401)
	a, b := login(student, "asha"), login(student, "dev")
	m, k, p := login(staff, "mira"), login(staff, "ravi"), login(staff, "tara")
	id := windows[0]
	r := request{one, id}
	check(call(student, a, "bookings", r), 201)
	var res result
	json.Unmarshal([]byte(check(call(student, a, "bookings", r), 200)), &res)
	if res.Code == "" || res.Status != "REPLAYED" {
		t.Fatal(res)
	}
	check(call(student, b, "bookings", request{two, id}), 409)
	if strings.Contains(check(call(student, b, "board", nil), 200), res.Code) {
		t.Fatal("private code exposed")
	}
	other := login(student, "asha")
	if !strings.Contains(check(call(student, other, "board", nil), 200), res.Code) {
		t.Fatal("missing booking")
	}
	check(call(student, other, "bookings", request{two, windows[1]}), 409)
	c := change{ID: one, Action: "pause", Target: id}
	check(call(staff, k, "action", c), 403)
	check(call(staff, m, "action", c), 200)
	check(call(staff, m, "action", c), 200)
	check(call(student, a, "bookings", r), 200)
	c.Action = "capacity"
	c.ID = two
	c.Revision = 1
	check(call(staff, m, "action", c), 400)
	c.Amount = 3
	check(call(staff, m, "action", c), 200)
	c = change{ID: one, Target: id, Action: "delay", Revision: 2, Amount: 10, Remaining: 2}
	check(call(staff, k, "action", c), 200)
	check(call(staff, p, "action", change{ID: one, Action: "collect", Target: one, Student: "asha", Code: res.Code}), 409)
	c = change{ID: two, Action: "ready", Target: one, Student: "asha"}
	check(call(staff, k, "action", c), 200)
	c.Action = "collect"
	c.Revision = 1
	check(call(staff, p, "action", c), 400)
	c.Code = res.Code
	done := make(chan int, 2)
	for _, key := range []string{one, two} {
		cc := c
		cc.ID = key
		go func() { done <- call(staff, p, "action", cc).Code }()
	}
	x, y := <-done, <-done
	if !(x == 200 && y == 409 || x == 409 && y == 200) {
		t.Fatalf("collection %d %d", x, y)
	}
	check(call(student, a, "bookings", request{two, windows[1]}), 201)
	check(call(student, a, "bookings", r), 200)
	active, err := s.read(t.Context(), "ACTIVE#asha#frostbite")
	if err != nil || value(active, "requestId") != two {
		t.Fatal("old replay disturbed current booking")
	}
	board := check(call(staff, m, "board", nil), 200)
	if strings.Count(board, "Collected") != 2 || strings.Contains(board, res.Code) {
		t.Fatal(board)
	}
	t.Log("Five accounts, ownership, pause, capacity, delay, readiness and single collection passed")
}
func TestAccountRace(t *testing.T) {
	for _, same := range []bool{true, false} {
		s := fixture(t, "")
		a := app{s, clock}
		done := make(chan string, 2)
		for i, u := range []string{"asha", "dev"} {
			id := first
			if same {
				u = "asha"
				if i == 1 {
					id = later
				}
			}
			ctx := context.WithValue(t.Context(), identityKey{}, u)
			go func() { _, v := a.reserve(ctx, request{[]string{one, two}[i], id}); done <- v.Status }()
		}
		x, y := <-done, <-done
		t.Log("same student", same, x, y)
		if y == "BOOKED" {
			x, y = y, x
		}
		if x != "BOOKED" || same && y != "ACTIVE_ORDER" || !same && y != "SLOT_FULL" {
			t.Fail()
		}
		rows, err := (&fair{store: s}).scan(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var remaining, bookings, claims int64
		for _, row := range rows {
			switch strings.Split(value(row, "pk"), "#")[0] {
			case "SLOT":
				remaining += integer(row, "remaining")
			case "BOOKING":
				bookings++
			case "ACTIVE":
				claims++
			}
		}
		if remaining != 2 || bookings != 1 || claims != 1 {
			t.Fatalf("remaining=%d bookings=%d claims=%d", remaining, bookings, claims)
		}
	}
}

func TestManagerRace(t *testing.T) {
	for _, action := range []string{"pause", "capacity"} {
		s := fixture(t, "")
		f := &fair{store: s}
		a := app{s, clock}
		body, _ := json.Marshal(change{ID: one, Action: action, Target: first, Remaining: 1, Amount: 0})
		r := httptest.NewRequest("POST", "/api/action", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		done := make(chan int, 1)
		go func() { f.action(context.WithValue(t.Context(), identityKey{}, "mira"), w, r); done <- w.Code }()
		code, _ := a.reserve(context.WithValue(t.Context(), identityKey{}, "asha"), request{one, first})
		manager := <-done
		if !(code == 201 && manager == 409 || code == 409 && manager == 200) {
			t.Fatalf("%s: student=%d manager=%d", action, code, manager)
		}
		row, e := s.read(t.Context(), "SLOT#"+first)
		if e != nil || integer(row, "remaining") < 0 || code == 201 && integer(row, "capacity") != 1 {
			t.Fatal("invalid capacity")
		}
	}
}

//go:build integration

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRenderedAccount(t *testing.T) {
	f := menuFixture(t)
	call := func(user, method, path, body string, accounts ...string) *httptest.ResponseRecorder {
		t.Helper()
		staff := user == "canteen"
		portal := "student_"
		if staff {
			portal = "staff_"
		}
		r := httptest.NewRequest(method, "/api/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		for _, account := range accounts {
			r.Header.Add("X-Canteen-Account", account)
		}
		if user != "" {
			r.AddCookie(&http.Cookie{Name: portal + f.table, Value: user})
		}
		w := httptest.NewRecorder()
		f.routes(staff).ServeHTTP(w, r)
		return w
	}
	rejected := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 409 || strings.TrimSpace(w.Body.String()) != `{"error":"SESSION_CHANGED"}` || w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("expected account conflict without cookie change, got HTTP %d", w.Code)
		}
	}
	payload, err := json.Marshal(request{RequestID: one, SlotID: windows[0], ItemID: "steamed-momos", ItemVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, accounts := range [][]string{{"dev"}, {""}, {"asha", "dev"}, {"asha", "asha"}} {
		rejected(call("asha", "POST", "bookings", string(payload), accounts...))
	}
	f.push.devices["asha"] = device{user: "asha"}
	rejected(call("asha", "POST", "alerts", "{}", "dev"))
	rejected(call("asha", "POST", "logout", "", "dev"))
	if f.sessions["asha"].user != "asha" || f.push.devices["asha"].user != "asha" {
		t.Fatal("stale tab changed session or push binding")
	}
	for _, route := range []struct{ method, path string }{
		{"POST", "menu"}, {"PATCH", "menu/" + noodles}, {"POST", "images"}, {"POST", "action"}, {"POST", "logout"},
	} {
		rejected(call("canteen", route.method, route.path, "", "asha"))
	}
	if f.sessions["canteen"].user != "canteen" {
		t.Fatal("stale logout removed operator")
	}
	if call("", "POST", "bookings", string(payload), "dev").Code != 401 || call("asha", "POST", "action", "{}", "asha").Code != 403 {
		t.Fatal("header granted authority")
	}
	if call("asha", "GET", "board", "", "dev").Code != 200 || call("asha", "POST", "login", "{}", "dev").Code != 401 {
		t.Fatal("guard applied to read or login")
	}
	checkTotals(t, f.store, 0, 0, 0)
	booked := call("dev", "POST", "bookings", string(payload), "dev")
	if booked.Code != 201 {
		t.Fatalf("owner booking HTTP %d", booked.Code)
	}
	rejected(call("asha", "POST", "bookings", string(payload), "dev"))
	replay := call("dev", "POST", "bookings", string(payload))
	var ticket result
	if json.Unmarshal(booked.Body.Bytes(), &ticket) != nil || ticket.Code == "" || replay.Code != 200 || !bytes.Contains(replay.Body.Bytes(), []byte(ticket.Code)) {
		t.Fatal("owner replay failed")
	}
	if strings.Contains(api(t, f, "asha", "GET", "board", nil, 200), ticket.Code) {
		t.Fatal("booking leaked")
	}
	checkTotals(t, f.store, 1, 1, 0)
	if call("asha", "POST", "logout", "", "asha").Code != 200 || f.sessions["asha"].user != "" {
		t.Fatal("matching logout failed")
	}
}

// Switch accounts after the request passes its initial cookie and header checks.
type switchOnRead struct {
	*strings.Reader
	switchAccount func()
}

func (b *switchOnRead) Read(p []byte) (int, error) {
	if b.switchAccount != nil {
		b.switchAccount()
		b.switchAccount = nil
	}
	return b.Reader.Read(p)
}

func TestAlertRebindAfterLogout(t *testing.T) {
	f := menuFixture(t)
	f.push.public = "fixture"
	sub := map[string]any{"endpoint": "https://fcm.googleapis.com/fixture", "keys": map[string]string{"auth": "mock", "p256dh": "mock"}}
	body, _ := json.Marshal(sub)
	old := &switchOnRead{strings.NewReader(string(body)), func() {
		api(t, f, "asha", "POST", "logout", struct{}{}, 200)
		api(t, f, "dev", "POST", "alerts", sub, 200)
	}}
	r := httptest.NewRequest("POST", "/api/alerts", old)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Canteen-Account", "asha")
	r.AddCookie(&http.Cookie{Name: "student_" + f.table, Value: "asha"})
	w := httptest.NewRecorder()
	f.routes(false).ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || len(f.push.devices) != 1 || f.push.devices["dev"].user != "dev" {
		t.Fatalf("stale subscription HTTP %d, current binding preserved: %t", w.Code, f.push.devices["dev"].user == "dev")
	}
}

func TestAlertDeliveryRechecksBinding(t *testing.T) {
	a := &alerts{devices: map[string]device{}}
	old := device{user: "asha", until: time.Now().Add(time.Hour)}
	old.sub.Endpoint = "https://fcm.googleapis.com/old"
	fresh := old
	fresh.sub.Endpoint = "https://fcm.googleapis.com/new"
	calls := 0
	a.send = func(_ context.Context, _ device, _ string) (int, error) {
		calls++
		a.Lock()
		a.devices["test"] = fresh
		a.Unlock()
		return http.StatusGone, nil
	}
	a.devices["test"] = old
	a.deliver(t.Context(), "test", old, "fixture")
	a.deliver(t.Context(), "test", old, "fixture")
	if calls != 1 || a.devices["test"] != fresh {
		t.Fatal("old dispatch replaced or sent to a stale subscription")
	}
	a.deliver(t.Context(), "test", fresh, "fixture")
	if calls != 2 || len(a.devices) != 0 {
		t.Fatal("gone subscription not removed")
	}
}

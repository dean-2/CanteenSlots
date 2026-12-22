//go:build integration

package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/notifications"
	"canteenslots/internal/storage"
)

func TestFair(t *testing.T) {
	// Keep the fixture date independent of the real wall clock.
	old := schedule.Calendar.Windows
	defer func() { schedule.Calendar.Windows = old }()
	schedule.Calendar.Windows = []string{"20991227-1230", "20991227-1245"}
	s := fixture(t, "")
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for user := range auth.BuiltinUsers() {
		t.Setenv("CANTEEN_"+strings.ToUpper(user)+"_PASSWORD", "")
	}
	f := newFair(s)
	pushes := make(chan string, 4)
	f.push.Bind("test", notifications.Device{User: "asha", Until: time.Now().Add(time.Hour)})
	f.push.Send = func(_ context.Context, _ notifications.Device, msg string) (int, error) {
		pushes <- msg
		return 201, nil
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
			t.Fatalf("want %d got %d", status, w.Code)
		}
		return w.Body.String()
	}
	login := func(h http.Handler, name string) *http.Cookie {
		w := call(h, nil, "login", map[string]string{"user": name, "password": name + "-snow26"})
		check(w, 200)
		return w.Result().Cookies()[0]
	}
	check(call(student, nil, "board", nil), 401)
	for _, name := range []string{"mira", "ravi", "tara", "asha"} {
		check(call(staff, nil, "login", map[string]string{"user": name, "password": name + "-snow26"}), 401)
	}
	check(call(staff, nil, "login", map[string]string{"user": "canteen", "password": "wrong"}), 401)
	a, b := login(student, "asha"), login(student, "dev")
	op := login(staff, "canteen")
	if !strings.Contains(check(call(staff, op, "session", nil), 200), `"role":"canteen"`) {
		t.Fatal("missing operator role")
	}
	forged := *a
	forged.Name = op.Name
	check(call(staff, &forged, "board", nil), 401)
	forged = *op
	forged.Name = a.Name
	check(call(student, &forged, "bookings", booking.Request{RequestID: one, SlotID: schedule.Calendar.Windows[0]}), 401)
	check(call(staff, op, "bookings", booking.Request{RequestID: one, SlotID: schedule.Calendar.Windows[0]}), 403)
	for _, action := range []string{"pause", "resume", "capacity", "delay", "ready", "collect", "missed"} {
		check(call(student, a, "action", booking.Change{ID: actionID(), Action: action}), 403)
	}
	check(call(staff, op, "action", booking.Change{ID: actionID(), Action: "unknown"}), 403)
	oldEvent := storage.Key("AUDIT#mira#" + one)
	oldEvent["actor"] = storage.String("mira")
	oldEvent["action"] = storage.String("pause")
	oldEvent["at"] = storage.Number(1)
	if _, err := s.DB.PutItem(t.Context(), &dynamodb.PutItemInput{TableName: &s.Name, Item: oldEvent}); err != nil {
		t.Fatal(err)
	}

	id := schedule.Calendar.Windows[0]
	r := booking.Request{RequestID: one, SlotID: id}
	var res booking.Result
	decode := func(body string, v any) {
		t.Helper()
		if err := json.Unmarshal([]byte(body), v); err != nil {
			t.Fatal(err)
		}
	}
	decode(check(call(student, a, "bookings", r), 201), &res)
	if res.Code == "" {
		t.Fatal("missing code")
	}
	other := login(student, "asha")
	if !strings.Contains(check(call(student, other, "board", nil), 200), res.Code) {
		t.Fatal("missing booking")
	}
	check(call(student, other, "bookings", booking.Request{RequestID: two, SlotID: schedule.Calendar.Windows[1]}), 409)
	// Simulate an ambiguous SDK result after a successful owner-scoped transaction.
	lost := intercept{s, func(ctx context.Context, r booking.Request, code string, now int64) error {
		if err := s.Commit(ctx, r, code, now); err != nil {
			return err
		}
		return context.DeadlineExceeded
	}}
	if strings.Contains(check(call(student, b, "board", nil), 200), one) {
		t.Fatal("another student's order exposed")
	}

	var codes = []string{res.Code}
	safe := func(w *httptest.ResponseRecorder, status int) string {
		t.Helper()
		for _, code := range codes {
			if strings.Contains(w.Body.String(), code) {
				t.Fatal("staff response exposed code")
			}
		}
		return check(w, status)
	}
	act := func(c booking.Change, status int) { t.Helper(); safe(call(staff, op, "action", c), status) }
	pause := booking.Change{ID: actionID(), Action: "pause", Target: id}
	act(pause, 200)
	act(pause, 200)
	act(booking.Change{ID: pause.ID, Action: "resume", Target: id, Revision: 1}, 409)
	act(booking.Change{ID: actionID(), Action: "capacity", Target: id, Revision: 1}, 400)
	act(booking.Change{ID: actionID(), Action: "capacity", Target: id, Revision: 1, Amount: 3}, 200)
	var retry booking.Result
	decode(check(call(student, other, "bookings", r), 200), &retry)
	if retry.Status != "REPLAYED" || retry.Code != res.Code {
		t.Fatal("lost booking during pause")
	}
	if !strings.Contains(check(call(student, b, "bookings", booking.Request{RequestID: two, SlotID: id}), 409), "SLOT_CLOSED") {
		t.Fatal("pause ignored")
	}
	act(booking.Change{ID: actionID(), Action: "resume", Target: id, Revision: 1, Remaining: 2}, 409)
	act(booking.Change{ID: actionID(), Action: "resume", Target: id, Revision: 2, Remaining: 2}, 200)
	act(booking.Change{ID: actionID(), Action: "delay", Target: id, Revision: 3, Remaining: 2, Amount: 10}, 200)
	expectPush(t, pushes, "Updated pickup time for Masala Noodles", res.Code)
	var second booking.Result
	status, recovered := (booking.Service{Repo: lost, Now: time.Now}).Reserve(context.WithValue(t.Context(), auth.IdentityKey{}, "dev"), booking.Request{RequestID: two, SlotID: id})
	decode(check(call(student, b, "bookings", booking.Request{RequestID: two, SlotID: id}), 200), &second)
	if status != 200 || recovered.Status != "REPLAYED" || recovered.Code != second.Code {
		t.Fatal("ambiguous transaction did not recover")
	}
	if second.Code == "" {
		t.Fatal("missing second code")
	}
	codes = append(codes, second.Code)
	collect := booking.Change{Action: "collect", Target: one, Student: "asha", Code: res.Code}
	collect.ID = actionID()
	lookup := map[string]string{"code": strings.ToLower(res.Code)}
	check(call(student, a, "pickup", lookup), 403)
	check(call(staff, nil, "pickup", lookup), 401)
	safe(call(staff, op, "pickup", map[string]string{"code": "bad"}), 400)
	safe(call(staff, op, "pickup", lookup), 409)
	act(collect, 409)
	act(booking.Change{ID: actionID(), Action: "ready", Target: one, Student: "asha"}, 200)
	expectPush(t, pushes, "Masala Noodles is ready", res.Code)
	var preview struct {
		Name, Item, Student, ID string
		Revision                int64
	}
	decode(safe(call(staff, op, "pickup", lookup), 200), &preview)
	if preview.Name != "asha" || preview.Item != "Masala Noodles" || preview.Student != "asha" || preview.ID != one || preview.Revision != 1 {
		t.Fatal("wrong pickup preview")
	}
	readBoard := func() (board struct {
		Slots  []windowView
		Orders []orderView
		Events []entry
	}) {
		decode(safe(call(staff, op, "board", nil), 200), &board)
		for _, order := range board.Orders {
			if order.Code != "" {
				t.Fatal("code visible")
			}
		}
		return
	}
	busy := readBoard()
	states := map[string]string{}
	for _, o := range busy.Orders {
		states[o.Student] = o.State
	}
	if len(busy.Slots) != 2 || len(busy.Orders) != 2 || states["asha"] != "Ready" || states["dev"] != "Reserved" {
		t.Fatal("incomplete queues")
	}
	start, _ := time.ParseInLocation("20060102-1504", id, time.FixedZone("IST", 19800))
	for _, slot := range busy.Slots {
		if slot.ID == id && (slot.Start != start.Unix() || slot.Delay != 10 || slot.Remaining != 1 || slot.Capacity != 3 || slot.Paused) {
			t.Fatal("wrong window after edits")
		}
	}
	collect.Revision = 1
	wrong := collect
	wrong.ID, wrong.Code = actionID(), "wrong"
	act(wrong, 400)
	type attempt struct {
		c booking.Change
		w *httptest.ResponseRecorder
	}
	done := make(chan attempt, 2)
	for range 2 {
		c := collect
		c.ID = actionID()
		go func() { done <- attempt{c, call(staff, op, "action", c)} }()
	}
	x, y := <-done, <-done
	if y.w.Code == 200 {
		x, y = y, x
	}
	safe(x.w, 200)
	safe(y.w, 409)
	safe(call(staff, op, "pickup", lookup), 409)
	act(x.c, 200)
	wrong.ID = x.c.ID
	act(wrong, 409)
	check(call(student, a, "bookings", booking.Request{RequestID: two, SlotID: schedule.Calendar.Windows[1]}), 201)
	decode(check(call(student, other, "bookings", r), 200), &retry)
	if retry.Status != "REPLAYED" || retry.Code != res.Code {
		t.Fatal("lost collected booking")
	}
	active, err := s.Read(t.Context(), "ACTIVE#asha#frostbite")
	if err != nil || storage.Value(active, "requestId") != two {
		t.Fatal("old replay disturbed current booking")
	}
	var history struct {
		Orders []orderView
		Events []entry
	}
	decode(check(call(student, other, "board", nil), 200), &history)
	if len(history.Events) != 0 || len(history.Orders) != 2 {
		t.Fatal("incorrect private history")
	}
	for _, o := range history.Orders {
		if o.Student != "asha" || o.ID == one && (o.State != "Collected" || o.Code != res.Code) {
			t.Fatal("incorrect historical order")
		}
	}
	board := readBoard()
	if len(board.Events) != 7 || len(board.Orders) != 3 {
		t.Fatal("incorrect audit or order count")
	}
	seen := map[string]int{}
	for _, e := range board.Events {
		seen[e.Actor+"/"+e.Action]++
	}
	if seen["mira/pause"] != 1 {
		t.Fatal("historical actor lost")
	}
	for action := range booking.OperatorActions() {
		want := 1
		if action == "missed" {
			want = 0
		} // This fixture completes pickup before expiry.
		if seen["canteen/"+action] != want {
			t.Fatalf("wrong audit count for %s", action)
		}
	}
	if d := stock(t, s, inventory.Noodles); d.Accepted != 3 || d.Remaining != 17 {
		t.Fatal("collection or replay disturbed stock")
	}
	safe(call(staff, op, "logout", struct{}{}), 200)
	check(call(staff, op, "board", nil), 401)
}

func actionID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func expectPush(t *testing.T, pushes <-chan string, prefix, code string) {
	t.Helper()
	select {
	case msg := <-pushes:
		if !strings.HasPrefix(msg, prefix) || strings.Contains(msg, code) {
			t.Fatal("unexpected notification")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing push")
	}
}

func TestAccountRace(t *testing.T) {
	for _, same := range []bool{true, false} {
		s := fixture(t, "")
		a := booking.Service{Repo: s, Now: clock}
		done := make(chan string, 2)
		for i, u := range []string{"asha", "dev"} {
			id := schedule.First
			if same {
				u = "asha"
				if i == 1 {
					id = schedule.Later
				}
			}
			ctx := context.WithValue(t.Context(), auth.IdentityKey{}, u)
			go func() {
				_, v := a.Reserve(ctx, booking.Request{RequestID: []string{one, two}[i], SlotID: id})
				done <- v.Status
			}()
		}
		x, y := <-done, <-done
		t.Log("same student", same, x, y)
		if y == "BOOKED" {
			x, y = y, x
		}
		if x != "BOOKED" || same && y != "ACTIVE_ORDER" || !same && y != "SLOT_FULL" {
			t.Fail()
		}
		rows, err := (&fair{Store: s}).Scan(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var remaining, bookings, claims int64
		for _, row := range rows {
			switch strings.Split(storage.Value(row, "pk"), "#")[0] {
			case "SLOT":
				remaining += storage.Integer(row, "remaining")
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

func TestOperatorRace(t *testing.T) {
	for _, action := range []string{"pause", "capacity"} {
		s := fixture(t, "")
		f := &fair{Store: s}
		a := booking.Service{Repo: s, Now: clock}
		body, _ := json.Marshal(booking.Change{ID: actionID(), Action: action, Target: schedule.First, Remaining: 1, Amount: 0})
		r := httptest.NewRequest("POST", "/api/action", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		done := make(chan int, 1)
		go func() {
			f.Action(context.WithValue(t.Context(), auth.IdentityKey{}, "canteen"), f.push.Notify, w, r)
			done <- w.Code
		}()
		code, _ := a.Reserve(context.WithValue(t.Context(), auth.IdentityKey{}, "asha"), booking.Request{RequestID: one, SlotID: schedule.First})
		operator := <-done
		if !(code == 201 && operator == 409 || code == 409 && operator == 200) {
			t.Fatalf("%s: student=%d operator=%d", action, code, operator)
		}
		row, e := s.Read(t.Context(), "SLOT#"+schedule.First)
		if e != nil || storage.Integer(row, "remaining") < 0 || code == 201 && storage.Integer(row, "capacity") != 1 {
			t.Fatal("invalid capacity")
		}
	}
}

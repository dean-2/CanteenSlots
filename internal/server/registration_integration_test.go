//go:build integration

package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"golang.org/x/crypto/bcrypt"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/notifications"
	"canteenslots/internal/storage"
)

func sampleRegistration() auth.Registration {
	return auth.Registration{FullName: "Test Student", Email: "student@example.invalid", StudentID: "TEST-01", Password: " sample password "}
}

func accountFixture(t *testing.T, s booking.Store) storage.Table {
	t.Helper()
	a := storage.Table{DB: s.DB, Name: "CanteenTest_" + rand.Text() + "_Accounts"}
	// Creation may succeed before the waiter fails. Register cleanup first.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := a.DB.DeleteTable(ctx, &dynamodb.DeleteTableInput{TableName: &a.Name})
		var missing *types.ResourceNotFoundException
		if err != nil && !errors.As(err, &missing) {
			t.Error(err)
		}
	})
	if err := a.EnsureTable(t.Context()); err != nil {
		t.Fatal(err)
	}
	return a
}

func studentRequest(f *fair, staff bool, ck *http.Cookie, path string, data any) *httptest.ResponseRecorder {
	body, _ := json.Marshal(data)
	method := "POST"
	if data == nil {
		method = "GET"
	}
	r := httptest.NewRequest(method, "/api/"+path, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if ck != nil {
		r.AddCookie(ck)
	}
	w := httptest.NewRecorder()
	f.routes(staff).ServeHTTP(w, r)
	return w
}

func TestSignupRaces(t *testing.T) {
	f := menuFixture(t)
	for _, sameEmail := range []bool{true, false} {
		a := accountFixture(t, f.Store)
		f.accounts = &a
		first := sampleRegistration()
		other := first
		if sameEmail {
			other.Email = " " + strings.ToUpper(first.Email) + " "
			other.StudentID = "TEST-02"
		} else {
			other.StudentID = " test-01 "
			other.Email = "other@example.invalid"
		}
		gate := make(chan struct{})
		done := make(chan *httptest.ResponseRecorder, 2)
		for _, in := range []auth.Registration{first, other} {
			go func() { <-gate; done <- studentRequest(f, false, nil, "register", in) }()
		}
		close(gate)
		x, y := <-done, <-done
		if y.Code == 201 {
			x, y = y, x
		}
		if x.Code != 201 || y.Code != 409 || strings.TrimSpace(y.Body.String()) != `{"error":"ACCOUNT_EXISTS"}` {
			t.Fatalf("signup race %d %d", x.Code, y.Code)
		}
		rows, err := a.Scan(t.Context())
		if err != nil || len(rows) != 3 {
			t.Fatal("partial registration")
		}
		for _, row := range rows {
			if strings.HasPrefix(storage.Value(row, "pk"), "EMAIL#") && bcrypt.CompareHashAndPassword([]byte(storage.Value(row, "passwordHash")), []byte(first.Password)) != nil {
				t.Fatal("invalid stored hash")
			}
		}
	}
}

func TestRegisteredStudent(t *testing.T) {
	f := menuFixture(t)
	a := accountFixture(t, f.Store)
	f.accounts = &a
	in := sampleRegistration()
	call := func(staff bool, ck *http.Cookie, path string, data any, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := studentRequest(f, staff, ck, path, data)
		if w.Code != want {
			t.Fatalf("%s HTTP %d expected %d", path, w.Code, want)
		}
		return w
	}
	call(true, nil, "register", in, 403)
	call(false, nil, "register", map[string]string{"role": "canteen"}, 400)
	if strings.Contains(call(true, nil, "session", nil, 200).Body.String(), "registration") {
		t.Fatal("staff signup advertised")
	}
	created := call(false, nil, "register", in, 201)
	if created.Header().Get("Set-Cookie") != "" || strings.TrimSpace(created.Body.String()) != "true" {
		t.Fatal("signup response")
	}
	credentials := map[string]string{"user": strings.ToUpper(in.Email), "password": strings.TrimSpace(in.Password)}
	call(false, nil, "login", credentials, 401)
	credentials["password"] = in.Password
	call(true, nil, "login", credentials, 401)
	login := func() *http.Cookie { return call(false, nil, "login", credentials, 200).Result().Cookies()[0] }
	student := login()
	var me struct {
		User, Role, DisplayName string
		Registration            bool
	}
	if json.Unmarshal(call(false, student, "session", nil, 200).Body.Bytes(), &me) != nil || !auth.RegisteredID.MatchString(me.User) || me.Role != "student" || me.DisplayName != in.FullName || !me.Registration {
		t.Fatal("invalid student session")
	}
	call(false, student, "action", booking.Change{}, 403)
	call(false, student, "login", map[string]string{"user": me.User, "password": in.Password}, 401)
	r := booking.Request{RequestID: one, SlotID: schedule.Calendar.Windows[0]}
	var booked booking.Result
	if json.Unmarshal(call(false, student, "bookings", r, 201).Body.Bytes(), &booked) != nil || booked.Code == "" {
		t.Fatal("missing booking")
	}
	call(false, student, "bookings", booking.Request{RequestID: two, SlotID: schedule.Calendar.Windows[1]}, 409)
	if strings.Contains(api(t, f, "asha", "GET", "board", nil, 200), me.User) {
		t.Fatal("other student saw booking")
	}
	api(t, f, "canteen", "POST", "action", booking.Change{ID: actionID(), Action: "ready", Student: me.User, Target: one}, 200)
	// Both current tickets and earlier tickets without a name snapshot must resolve privately.
	for _, legacy := range []bool{false, true} {
		if legacy {
			row, err := f.Read(t.Context(), "BOOKING#"+me.User+"#"+one)
			if err != nil {
				t.Fatal(err)
			}
			delete(row, "pickupName")
			if _, err := f.DB.PutItem(t.Context(), &dynamodb.PutItemInput{TableName: &f.Name, Item: row}); err != nil {
				t.Fatal(err)
			}
		}
		result := api(t, f, "canteen", "POST", "pickup", map[string]string{"code": booked.Code}, 200)
		var match struct{ Name, Item string }
		if json.Unmarshal([]byte(result), &match) != nil || match.Name != in.FullName || match.Item != "Masala Noodles" || strings.Contains(result, booked.Code) || strings.Contains(result, in.Email) {
			t.Fatal("pickup privacy or display name", legacy)
		}
	}
	api(t, f, "canteen", "POST", "action", booking.Change{ID: actionID(), Action: "collect", Student: me.User, Target: one, Revision: 1, Code: booked.Code}, 200)
	board := api(t, f, "canteen", "GET", "board", nil, 200)
	own := call(false, student, "board", nil, 200).Body.String()
	if !strings.Contains(own, "Collected") || !strings.Contains(board, me.User) || strings.Contains(board, booked.Code) {
		t.Fatal("operator privacy or lifecycle")
	}
	for _, private := range []string{in.Email, in.StudentID, in.FullName, in.Password} {
		if strings.Contains(board+own, private) {
			t.Fatal("registration data leaked")
		}
	}
	checkTotals(t, f.Store, 1, 0, 2)
	// Reopen the same account store with fresh in-memory state.
	f = &fair{Store: f.Store, accounts: &a, push: &notifications.Alerts{}, sessions: map[string]auth.Session{}}
	call(false, student, "board", nil, 401)
	student = login()
	if !strings.Contains(call(false, student, "bookings", r, 200).Body.String(), booked.Code) {
		t.Fatal("restart lost owner")
	}
	schedule.Calendar.Windows = []string{"20991228-1230", "20991228-1245"}
	f.Store = fixture(t, "")
	student = login()
	if !strings.Contains(call(false, student, "session", nil, 200).Body.String(), me.User) || strings.Contains(call(false, student, "board", nil, 200).Body.String(), booked.Code) {
		t.Fatal("date isolation")
	}
	isolated := accountFixture(t, f.Store)
	f.accounts = &isolated
	call(false, nil, "login", credentials, 401)
	call(false, nil, "register", in, 201)
	unavailable := storage.Table{DB: a.DB, Name: "Missing_" + rand.Text()}
	f.accounts = &unavailable
	call(false, nil, "login", credentials, 503)
	call(false, nil, "register", in, 503)
}

// TestPersistence selects an isolated table and a local client in both phases.
func verifyAccountPersistence(t *testing.T, event booking.Store, firstPhase bool) {
	t.Helper()
	a := storage.Table{DB: event.DB, Name: event.Name + "_Accounts"}
	if err := a.EnsureTable(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := &fair{Store: event, accounts: &a, sessions: map[string]auth.Session{}, push: &notifications.Alerts{}}
	in := sampleRegistration()
	if firstPhase {
		if studentRequest(f, false, nil, "register", in).Code != 201 {
			t.Fatal("persistence signup")
		}
	}
	w := studentRequest(f, false, nil, "login", map[string]string{"user": in.Email, "password": in.Password})
	if w.Code != 200 {
		t.Fatal("persistence login")
	}
	id := f.sessions[w.Result().Cookies()[0].Value].User
	if !auth.RegisteredID.MatchString(id) {
		t.Fatal("persistence identity")
	}
	if firstPhase {
		row := storage.Key("CHECK#student")
		row["user"] = storage.String(id)
		if _, err := event.DB.PutItem(t.Context(), &dynamodb.PutItemInput{TableName: &event.Name, Item: row}); err != nil {
			t.Fatal(err)
		}
		return
	}
	row, err := event.Read(t.Context(), "CHECK#student")
	if err != nil || storage.Value(row, "user") != id {
		t.Fatal("changed student identity")
	}
	if studentRequest(f, false, nil, "register", in).Code != 409 {
		t.Fatal("lost uniqueness after restart")
	}
	if _, err := a.DB.DeleteTable(t.Context(), &dynamodb.DeleteTableInput{TableName: &a.Name}); err != nil {
		t.Fatal(err)
	}
}

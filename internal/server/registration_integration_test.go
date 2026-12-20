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
)

func accountFixture(t *testing.T, s store) store {
	t.Helper()
	a := store{s.db, "CanteenTest_" + rand.Text() + "_Accounts"}
	// Creation may succeed before the waiter fails. Register cleanup first.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := a.db.DeleteTable(ctx, &dynamodb.DeleteTableInput{TableName: &a.table})
		var missing *types.ResourceNotFoundException
		if err != nil && !errors.As(err, &missing) {
			t.Error(err)
		}
	})
	if err := a.ensureTable(t.Context()); err != nil {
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
		a := accountFixture(t, f.store)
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
		for _, in := range []registration{first, other} {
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
		rows, err := a.scan(t.Context())
		if err != nil || len(rows) != 3 {
			t.Fatal("partial registration")
		}
		for _, row := range rows {
			if strings.HasPrefix(value(row, "pk"), "EMAIL#") && bcrypt.CompareHashAndPassword([]byte(value(row, "passwordHash")), []byte(first.Password)) != nil {
				t.Fatal("invalid stored hash")
			}
		}
	}
}

func TestRegisteredStudent(t *testing.T) {
	f := menuFixture(t)
	a := accountFixture(t, f.store)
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
	if json.Unmarshal(call(false, student, "session", nil, 200).Body.Bytes(), &me) != nil || !registeredID.MatchString(me.User) || me.Role != "student" || me.DisplayName != in.FullName || !me.Registration {
		t.Fatal("invalid student session")
	}
	call(false, student, "action", change{}, 403)
	call(false, student, "login", map[string]string{"user": me.User, "password": in.Password}, 401)
	r := request{RequestID: one, SlotID: windows[0]}
	var booked result
	if json.Unmarshal(call(false, student, "bookings", r, 201).Body.Bytes(), &booked) != nil || booked.Code == "" {
		t.Fatal("missing booking")
	}
	call(false, student, "bookings", request{RequestID: two, SlotID: windows[1]}, 409)
	if strings.Contains(api(t, f, "asha", "GET", "board", nil, 200), me.User) {
		t.Fatal("other student saw booking")
	}
	api(t, f, "canteen", "POST", "action", change{ID: actionID(), Action: "ready", Student: me.User, Target: one}, 200)
	// Both current tickets and earlier tickets without a name snapshot must resolve privately.
	for _, legacy := range []bool{false, true} {
		if legacy {
			row, err := f.read(t.Context(), "BOOKING#"+me.User+"#"+one)
			if err != nil {
				t.Fatal(err)
			}
			delete(row, "pickupName")
			if _, err := f.db.PutItem(t.Context(), &dynamodb.PutItemInput{TableName: &f.table, Item: row}); err != nil {
				t.Fatal(err)
			}
		}
		result := api(t, f, "canteen", "POST", "pickup", map[string]string{"code": booked.Code}, 200)
		var match struct{ Name, Item string }
		if json.Unmarshal([]byte(result), &match) != nil || match.Name != in.FullName || match.Item != "Masala Noodles" || strings.Contains(result, booked.Code) || strings.Contains(result, in.Email) {
			t.Fatal("pickup privacy or display name", legacy)
		}
	}
	api(t, f, "canteen", "POST", "action", change{ID: actionID(), Action: "collect", Student: me.User, Target: one, Revision: 1, Code: booked.Code}, 200)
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
	checkTotals(t, f.store, 1, 0, 2)
	// Reopen the same account store with fresh in-memory state.
	f = &fair{store: f.store, accounts: &a, push: &alerts{}, sessions: map[string]session{}}
	call(false, student, "board", nil, 401)
	student = login()
	if !strings.Contains(call(false, student, "bookings", r, 200).Body.String(), booked.Code) {
		t.Fatal("restart lost owner")
	}
	windows = []string{"20991228-1230", "20991228-1245"}
	f.store = fixture(t, "")
	student = login()
	if !strings.Contains(call(false, student, "session", nil, 200).Body.String(), me.User) || strings.Contains(call(false, student, "board", nil, 200).Body.String(), booked.Code) {
		t.Fatal("date isolation")
	}
	isolated := accountFixture(t, f.store)
	f.accounts = &isolated
	call(false, nil, "login", credentials, 401)
	call(false, nil, "register", in, 201)
	unavailable := store{a.db, "Missing_" + rand.Text()}
	f.accounts = &unavailable
	call(false, nil, "login", credentials, 503)
	call(false, nil, "register", in, 503)
}

// TestPersistence selects an isolated table and a local client in both phases.
func verifyAccountPersistence(t *testing.T, event store, firstPhase bool) {
	t.Helper()
	a := store{event.db, event.table + "_Accounts"}
	if err := a.ensureTable(t.Context()); err != nil {
		t.Fatal(err)
	}
	f := &fair{store: event, accounts: &a, sessions: map[string]session{}, push: &alerts{}}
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
	id := f.sessions[w.Result().Cookies()[0].Value].user
	if !registeredID.MatchString(id) {
		t.Fatal("persistence identity")
	}
	if firstPhase {
		row := key("CHECK#student")
		row["user"] = str(id)
		if _, err := event.db.PutItem(t.Context(), &dynamodb.PutItemInput{TableName: &event.table, Item: row}); err != nil {
			t.Fatal(err)
		}
		return
	}
	row, err := event.read(t.Context(), "CHECK#student")
	if err != nil || value(row, "user") != id {
		t.Fatal("changed student identity")
	}
	if studentRequest(f, false, nil, "register", in).Code != 409 {
		t.Fatal("lost uniqueness after restart")
	}
	if _, err := a.db.DeleteTable(t.Context(), &dynamodb.DeleteTableInput{TableName: &a.table}); err != nil {
		t.Fatal(err)
	}
}

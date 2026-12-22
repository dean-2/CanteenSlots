//go:build integration

package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"canteenslots/internal/auth"
	"canteenslots/internal/notifications"
	"canteenslots/internal/storage"
)

func TestMailboxFlow(t *testing.T) {
	f := menuFixture(t)
	a := accountFixture(t, f.Store)
	f.accounts = &a
	var code string
	f.codes.Send = func(_ context.Context, to, subject, body string) error { code = body; return nil }
	call := func(path string, body any, want int) *http.Cookie {
		t.Helper()
		w := studentRequest(f, false, nil, path, body)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
		if want == 200 && path == "login" {
			return w.Result().Cookies()[0]
		}
		return nil
	}
	in := sampleRegistration()
	req := map[string]string{"email": in.Email, "purpose": "register"}
	if studentRequest(f, true, nil, "email-code", req).Code != 403 {
		t.Fatal("staff email")
	}
	call("register", in, 400)
	call("email-code", req, 200)
	call("email-code", req, 429)
	if len(code) != 8 {
		t.Fatal("code length")
	}
	reset := map[string]string{"email": in.Email, "password": "new pass", "code": code}
	call("reset-password", reset, 400)
	signup := struct {
		auth.Registration
		Code string
	}{in, code}
	call("register", signup, 201)
	call("register", signup, 400)
	other := signup
	other.Email = "another@example.invalid"
	call("email-code", map[string]string{"email": other.Email, "purpose": "register"}, 200)
	other.Code = code
	call("register", other, 409)
	other.StudentID = "CORRECTED"
	call("register", other, 201)
	call("register", other, 400)
	login := map[string]string{"user": in.Email, "password": in.Password}
	one, two := call("login", login, 200), call("login", login, 200)
	f.push.Bind(one.Value, notifications.Device{})
	f.codes.Now = func() time.Time { return time.Now().Add(time.Minute) }
	req["purpose"] = "reset"
	call("email-code", req, 200)
	reset["code"] = code
	missing := storage.Table{DB: a.DB, Name: a.Name + "_missing"}
	f.accounts = &missing
	call("reset-password", reset, 503)
	f.accounts = &a
	call("reset-password", reset, 200)
	call("reset-password", reset, 400)
	if _, count := f.push.Binding(one.Value); f.sessions[one.Value].User != "" || f.sessions[two.Value].User != "" || count != 0 {
		t.Fatal("session survived reset")
	}
	call("login", login, 401)
	login["password"] = reset["password"]
	call("login", login, 200)
}

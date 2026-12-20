//go:build integration

package server

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestMailboxFlow(t *testing.T) {
	f := menuFixture(t)
	a := accountFixture(t, f.store)
	f.accounts = &a
	var code string
	f.codes.send = func(_ context.Context, to, subject, body string) error { code = body; return nil }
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
		registration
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
	f.push.devices[one.Value] = device{}
	c := f.codes.pending[in.Email]
	c.created = time.Now().Add(-time.Minute)
	f.codes.pending[in.Email] = c
	req["purpose"] = "reset"
	call("email-code", req, 200)
	reset["code"] = code
	missing := store{a.db, a.table + "_missing"}
	f.accounts = &missing
	call("reset-password", reset, 503)
	f.accounts = &a
	call("reset-password", reset, 200)
	call("reset-password", reset, 400)
	if f.sessions[one.Value].user != "" || f.sessions[two.Value].user != "" || len(f.push.devices) != 0 {
		t.Fatal("session survived reset")
	}
	call("login", login, 401)
	login["password"] = reset["password"]
	call("login", login, 200)
}

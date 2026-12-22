package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"canteenslots/internal/booking"
	"canteenslots/internal/deployment"
	"canteenslots/internal/storage"
)

func TestRenderPortals(t *testing.T) {
	t.Setenv("CANTEEN_STORE", "render")
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "local-operator-test")
	f := buildFair(booking.Store{Table: storage.Table{Name: "example"}}, &deployment.Config{})
	f.accounts = &storage.Table{}
	h := f.portals()
	redirect := httptest.NewRecorder()
	h.ServeHTTP(redirect, httptest.NewRequest("GET", "/staff", nil))
	if redirect.Code != http.StatusTemporaryRedirect || redirect.Header().Get("Location") != "/staff/" {
		t.Fatal("missing staff redirect", redirect.Code, redirect.Header().Get("Location"))
	}
	for _, path := range []string{"/", "/staff/"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path+"api/session", nil))
		var me struct{ Demo, Staff, Registration, EmailCodes, SharedOrigin bool }
		staff := path == "/staff/"
		if json.Unmarshal(w.Body.Bytes(), &me) != nil || !me.SharedOrigin || me.Staff != staff || me.Registration == staff || me.Demo || me.EmailCodes {
			t.Fatal(path, w.Body.String())
		}
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path+"api/logout", nil))
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Path != path || cookies[0].SameSite != http.SameSiteStrictMode {
			t.Fatal("incorrect cookie scope", path)
		}
	}
}

func TestRenderColdStart(t *testing.T) {
	var handler startupHandler
	check := func(method, path string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != status {
			t.Fatalf("%s %s returned %d", method, path, w.Code)
		}
		if status == 503 && (w.Header().Get("Retry-After") != "2" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "") {
			t.Fatal("invalid startup response")
		}
	}
	for _, path := range []string{"/", "/staff/", "/app.js", "/sw.js"} {
		check("GET", path, 200)
	}
	check("GET", "/staff", 307)
	for _, path := range []string{"/healthz", "/api/session", "/staff/api/session", "/api/board"} {
		check("GET", path, 503)
	}
	for _, path := range []string{"/api/bookings", "/staff/api/action", "/api/login"} {
		check("POST", path, 503)
	}
	live := http.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	handler.ready.Store(&live)
	check("GET", "/api/session", 204)
}

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRenderPortals(t *testing.T) {
	t.Setenv("CANTEEN_STORE", "render")
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "local-operator-test")
	f := buildFair(store{table: "example"}, &deployment{})
	f.accounts = &store{}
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

func TestRenderRequiresConfiguration(t *testing.T) {
	t.Setenv("CANTEEN_STORE", "render")
	for _, k := range []string{"CANTEEN_REHEARSAL", "RESEND_API_KEY", "CANTEEN_MAIL_FROM", "CANTEEN_TLS_KEY", "CANTEEN_TLS_CERT", "CANTEEN_DB_ID", "CANTEEN_DB_SECRET", "CANTEEN_DB_CERT"} {
		t.Setenv(k, "")
	}
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "local-operator-test")
	t.Setenv("CANTEEN_DATE", "20991231")
	t.Setenv("CANTEEN_NO_EMAIL", "1")
	t.Setenv("CANTEEN_PRODUCTION", "1")
	for _, port := range []string{"", "80", "25438", "123456", "0.0.0.0:8080"} {
		t.Setenv("PORT", port)
		if _, err := productionConfig(); err == nil {
			t.Fatal("invalid port", port)
		}
	}
	t.Setenv("PORT", "10000")
	if p, err := productionConfig(); err != nil || p == nil || p.send != nil {
		t.Fatal("invalid no-email mode")
	}
	if _, err := configuredStore(t.Context()); err == nil {
		t.Fatal("missing adapter credentials accepted")
	}
	t.Setenv("CANTEEN_PRODUCTION", "")
	if _, err := productionConfig(); err == nil {
		t.Fatal("fell back to demo")
	}
}

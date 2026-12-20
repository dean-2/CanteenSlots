package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCodeLifetime(t *testing.T) {
	const email = "student@example.invalid"
	const code = "12345678"
	c := challenge{sha256.Sum256([]byte(code)), time.Now(), 5, "reset"}
	m := mailboxCodes{pending: map[string]challenge{email: c}}
	for range 5 {
		if m.consume(email, "reset", "00000000") {
			t.Fatal("wrong code")
		}
	}
	if m.consume(email, "reset", code) {
		t.Fatal("attempts exceeded")
	}
	c.created = time.Now().Add(-10 * time.Minute)
	m.pending[email] = c
	if m.consume(email, "reset", code) {
		t.Fatal("expired code")
	}
}

type mailTransport func(*http.Request) (*http.Response, error)

func (fn mailTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func TestResendTransport(t *testing.T) {
	status := 200
	client := &http.Client{Transport: mailTransport(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.String() != "https://api.resend.com/emails" || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test" || !strings.Contains(string(body), "12345678") {
			return nil, errors.New("bad request")
		}
		return &http.Response{StatusCode: status, Body: http.NoBody}, nil
	})}
	send := resend(client, "test", "sender@example.invalid")
	if send(t.Context(), "test@example.invalid", "Test", "12345678") != nil {
		t.Fatal("mail transport")
	}
	status = 429
	if send(t.Context(), "test@example.invalid", "Test", "12345678") == nil {
		t.Fatal("accepted rejected email")
	}
}
func TestNoProductionDemo(t *testing.T) {
	t.Setenv("CANTEEN_PRODUCTION", "1")
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "canteen-snow26")
	if _, err := productionConfig(); err == nil {
		t.Fatal("accepted demo configuration")
	}
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "operator-test-only")
	f := buildFair(store{}, &deployment{send: resend(nil, "", "")})
	if len(f.passwords) != 1 || f.passwords["canteen"] == nil {
		t.Fatal("unexpected demo accounts")
	}
}

func TestMailBudget(t *testing.T) {
	var m mailboxCodes
	sends := 0
	var last string
	m.send = func(_ context.Context, email, subject, code string) error {
		sends++
		last = code
		if m.consume(email, "register", code) {
			t.Fatal("code active before acceptance")
		}
		return errors.New("provider unavailable")
	}
	for i := range 21 {
		email := fmt.Sprintf("test%d@example.invalid", i)
		body := fmt.Sprintf(`{"email":%q,"purpose":"register"}`, email)
		r := httptest.NewRequest("POST", "/api/email-code", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		m.issue(w, r)
		if i < 20 && (w.Code != 503 || m.consume(email, "register", last)) {
			t.Fatal("failed mail activated")
		}
		if i == 20 && (w.Code != 429 || sends != 20 || w.Header().Get("Retry-After") == "") {
			t.Fatal("daily quota")
		}
	}
}

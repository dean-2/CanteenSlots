package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"sync"
	"time"

	"canteenslots/internal/httpapi"
)

type SendMail func(context.Context, string, string, string) error

func Resend(client *http.Client, token, from string) SendMail {
	return func(ctx context.Context, to, subject, code string) error {
		body, _ := json.Marshal(map[string]any{"from": from, "to": []string{to}, "subject": subject, "text": "Your Canteen Slots code is " + code + ". It expires in 10 minutes. Never share this code. If you did not request it, ignore this message."})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.resend.com/emails", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return errors.New("mail unavailable")
		}
		return nil
	}
}

type challenge struct {
	digest   [32]byte
	created  time.Time
	attempts int
	purpose  string
}

type Codes struct {
	sync.Mutex
	Send    SendMail
	Now     func() time.Time
	pending map[string]challenge
	sent    []time.Time
}

func (m *Codes) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Codes) Issue(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Purpose string }
	if !httpapi.Parse(w, r, &in) {
		return
	}
	email := NormalizedEmail(in.Email)
	subject := map[string]string{"reset": "Reset your Canteen Slots password", "register": "Verify your Canteen Slots email"}[in.Purpose]
	if email == "" || subject == "" {
		httpapi.Fail(w, 400, "INVALID_REQUEST")
		return
	}
	number, err := rand.Int(rand.Reader, big.NewInt(100000000))
	if err != nil {
		httpapi.Fail(w, 503, "UNAVAILABLE")
		return
	}
	code := fmt.Sprintf("%08d", number)
	m.Lock()
	now := m.now()
	for len(m.sent) > 0 && now.Sub(m.sent[0]) >= 24*time.Hour {
		m.sent = m.sent[1:]
	}
	if m.pending == nil {
		m.pending = make(map[string]challenge)
	}
	for k, c := range m.pending {
		if now.Sub(c.created) >= 10*time.Minute {
			delete(m.pending, k)
		}
	}
	wait := time.Minute - now.Sub(m.pending[email].created)
	if len(m.sent) >= 20 {
		wait = max(wait, 24*time.Hour-now.Sub(m.sent[0]))
	}
	if wait > 0 {
		m.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
		httpapi.Fail(w, 429, "RATE_LIMITED")
		return
	}
	m.sent = append(m.sent, now)
	m.pending[email] = challenge{sha256.Sum256([]byte(code)), now, 0, in.Purpose}
	m.Unlock()
	// Send the same instructions independent of whether the account exists.
	err = m.Send(r.Context(), email, subject, code)
	// Codes are unusable until the provider accepts the request.
	if err == nil {
		m.Lock()
		if c := m.pending[email]; c.created == now {
			c.attempts = 5
			m.pending[email] = c
		}
		m.Unlock()
	} else {
		httpapi.Fail(w, 503, "MAIL_UNAVAILABLE")
		return
	}
	httpapi.Respond(w, 200, true)
}

func (m *Codes) consume(email, purpose, code string) bool {
	_, ok := m.Claim(email, purpose, code)
	return ok
}

func (m *Codes) Claim(email, purpose, code string) (challenge, bool) {
	m.Lock()
	defer m.Unlock()
	c := m.pending[email]
	original := c
	if c.attempts == 0 || c.purpose != purpose || m.now().Sub(c.created) >= 10*time.Minute {
		return challenge{}, false
	}
	sum := sha256.Sum256([]byte(code))
	ok := subtle.ConstantTimeCompare(c.digest[:], sum[:]) == 1
	c.attempts--
	if ok {
		c.attempts = 0
	}
	m.pending[email] = c
	return original, ok
}

// Only release a claim when no write committed, and never replace a newer challenge.
func (m *Codes) Release(email string, c challenge) {
	m.Lock()
	defer m.Unlock()
	if current, ok := m.pending[email]; ok && current.created == c.created && current.attempts == 0 && m.now().Sub(c.created) < 10*time.Minute {
		m.pending[email] = c
	}
}

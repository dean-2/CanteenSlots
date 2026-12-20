package server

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

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"golang.org/x/crypto/bcrypt"
)

type sendMail func(context.Context, string, string, string) error

func resend(client *http.Client, token, from string) sendMail {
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
type mailboxCodes struct {
	sync.Mutex
	send    sendMail
	pending map[string]challenge
	sent    []time.Time
}

func (m *mailboxCodes) issue(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Purpose string }
	if !parse(w, r, &in) {
		return
	}
	email := normalizedEmail(in.Email)
	subject := map[string]string{"reset": "Reset your Canteen Slots password", "register": "Verify your Canteen Slots email"}[in.Purpose]
	if email == "" || subject == "" {
		fail(w, 400, "INVALID_REQUEST")
		return
	}
	number, err := rand.Int(rand.Reader, big.NewInt(100000000))
	if err != nil {
		fail(w, 503, "UNAVAILABLE")
		return
	}
	code := fmt.Sprintf("%08d", number)
	m.Lock()
	now := time.Now()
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
		fail(w, 429, "RATE_LIMITED")
		return
	}
	m.sent = append(m.sent, now)
	m.pending[email] = challenge{sha256.Sum256([]byte(code)), now, 0, in.Purpose}
	m.Unlock()
	// Send the same instructions independent of whether the account exists.
	err = m.send(r.Context(), email, subject, code)
	// Codes are unusable until the provider accepts the request.
	if err == nil {
		m.Lock()
		if c := m.pending[email]; c.created == now {
			c.attempts = 5
			m.pending[email] = c
		}
		m.Unlock()
	} else {
		fail(w, 503, "MAIL_UNAVAILABLE")
		return
	}
	respond(w, 200, true)
}

func (m *mailboxCodes) consume(email, purpose, code string) bool {
	_, ok := m.claim(email, purpose, code)
	return ok
}

func (m *mailboxCodes) claim(email, purpose, code string) (challenge, bool) {
	m.Lock()
	defer m.Unlock()
	c := m.pending[email]
	original := c
	if c.attempts == 0 || c.purpose != purpose || time.Since(c.created) >= 10*time.Minute {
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
func (m *mailboxCodes) release(email string, c challenge) {
	m.Lock()
	defer m.Unlock()
	if current, ok := m.pending[email]; ok && current.created == c.created && current.attempts == 0 && time.Since(c.created) < 10*time.Minute {
		m.pending[email] = c
	}
}

func (f *fair) resetPassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Code, Password string }
	if !parse(w, r, &in) {
		return
	}
	if !validPassword(in.Password) {
		fail(w, 400, "INVALID_PASSWORD")
		return
	}
	email := normalizedEmail(in.Email)
	claimed, ok := f.codes.claim(email, "reset", in.Code)
	if !ok {
		fail(w, 400, "INVALID_CODE")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		f.codes.release(email, claimed)
		fail(w, 503, "RETRY_CODE")
		return
	}
	// Serialize credential replacement and session creation in this single process.
	f.credentials.Lock()
	defer f.credentials.Unlock()
	pk := indexKey("EMAIL", email)
	row, err := f.accounts.read(r.Context(), pk)
	if err != nil {
		f.codes.release(email, claimed)
		fail(w, 503, "RETRY_CODE")
		return
	}
	id := value(row, "user")
	if !registeredID.MatchString(id) {
		fail(w, 400, "INVALID_CODE")
		return
	}
	_, err = f.accounts.db.UpdateItem(r.Context(), &dynamodb.UpdateItemInput{
		TableName: &f.accounts.table, Key: key(pk), UpdateExpression: aws.String("SET passwordHash = :new"),
		ConditionExpression: aws.String("passwordHash = :old"), ExpressionAttributeValues: item{":old": row["passwordHash"], ":new": str(string(hash))},
	})
	// A lost database response may still have committed the change.
	f.mu.Lock()
	for token, s := range f.sessions {
		if s.user == id {
			delete(f.sessions, token)
			f.push.remove(token)
		}
	}
	f.mu.Unlock()
	if err != nil {
		fail(w, 503, "UNAVAILABLE")
		return
	}
	respond(w, 200, true)
}

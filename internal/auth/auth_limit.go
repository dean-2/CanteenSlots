package auth

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"canteenslots/internal/httpapi"
)

// Each loopback portal has one bounded login budget. Signup has its own.
// Never key limits by caller-supplied identities or forwarding headers.
type Limit struct {
	mu       sync.Mutex
	attempts [10]time.Time
	next     int
}

func (l *Limit) Allow(w http.ResponseWriter) bool {
	l.mu.Lock()
	wait := l.reserve(time.Now())
	l.mu.Unlock()
	if wait <= 0 {
		return true
	}
	seconds := (wait + time.Second - 1) / time.Second
	w.Header().Set("Retry-After", strconv.Itoa(int(seconds)))
	httpapi.Fail(w, http.StatusTooManyRequests, "RATE_LIMITED")
	return false
}

// Caller holds mu. Rejections do not extend the wait.
func (l *Limit) reserve(now time.Time) time.Duration {
	if wait := l.attempts[l.next].Add(time.Minute).Sub(now); wait > 0 {
		return wait
	}
	l.attempts[l.next] = now
	l.next = (l.next + 1) % len(l.attempts)
	return 0
}

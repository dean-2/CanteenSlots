package server

import (
	"net/http"
	"net/url"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"canteenslots/internal/auth"
	"canteenslots/internal/httpapi"
	"canteenslots/internal/notifications"
)

func (f *fair) subscribe(w http.ResponseWriter, r *http.Request, id string, ss auth.Session) {
	a := f.push
	var sub webpush.Subscription
	if !httpapi.Parse(w, r, &sub) {
		return
	}
	if sub.Endpoint == "" {
		a.Remove(id)
		httpapi.Respond(w, 200, true)
		return
	}
	u, e := url.Parse(sub.Endpoint)
	if a.Public == "" || e != nil || u.Scheme != "https" || u.Host != "fcm.googleapis.com" || u.User != nil || sub.Keys.Auth == "" || sub.Keys.P256dh == "" {
		httpapi.Fail(w, 400, "Use Chrome for push notifications")
		return
	}
	// Parsing may have yielded to logout or another login. Serialize the
	// final session check and device update without locking during body reads.
	f.mu.Lock()
	if f.sessions[id] != ss || !ss.Until.After(time.Now()) {
		f.mu.Unlock()
		httpapi.Fail(w, http.StatusUnauthorized, "Please sign in")
		return
	}
	a.Bind(id, notifications.Device{User: ss.User, Sub: sub, Until: ss.Until})
	f.mu.Unlock()
	httpapi.Respond(w, 200, true)
}

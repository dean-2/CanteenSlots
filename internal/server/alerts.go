package server

import (
	"context"
	"encoding/json"
	webpush "github.com/SherClockHolmes/webpush-go"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type device struct {
	user  string
	sub   webpush.Subscription
	until time.Time
}
type alerts struct {
	sync.Mutex
	public, private string
	devices         map[string]device
	send            func(context.Context, device, string) (int, error)
}

func newAlerts() *alerts {
	a := &alerts{devices: map[string]device{}}
	a.send = a.sendPush
	dir, e := os.UserConfigDir()
	if e != nil {
		return a
	}
	path := filepath.Join(dir, "CanteenSlots", "push.json")
	var pair [2]string
	if b, e := os.ReadFile(path); e == nil {
		if json.Unmarshal(b, &pair) != nil {
			return a
		}
	} else if os.IsNotExist(e) {
		pair[0], pair[1], e = webpush.GenerateVAPIDKeys()
		if e != nil {
			return a
		}
		if os.MkdirAll(filepath.Dir(path), 0700) != nil {
			return a
		}
		b, _ := json.Marshal(pair)
		if os.WriteFile(path, b, 0600) != nil {
			return a
		}
	} else {
		return a
	}
	a.private, a.public = pair[0], pair[1]
	return a
}
func (a *alerts) remove(id string) { a.Lock(); delete(a.devices, id); a.Unlock() }
func (f *fair) subscribe(w http.ResponseWriter, r *http.Request, id string, ss session) {
	a := f.push
	var sub webpush.Subscription
	if !parse(w, r, &sub) {
		return
	}
	if sub.Endpoint == "" {
		a.remove(id)
		respond(w, 200, true)
		return
	}
	u, e := url.Parse(sub.Endpoint)
	if a.public == "" || e != nil || u.Scheme != "https" || u.Host != "fcm.googleapis.com" || u.User != nil || sub.Keys.Auth == "" || sub.Keys.P256dh == "" {
		fail(w, 400, "Use Chrome for push notifications")
		return
	}
	// Parsing may have yielded to logout or another login. Serialize the
	// final session check and device update without locking during body reads.
	f.mu.Lock()
	if f.sessions[id] != ss || !ss.until.After(time.Now()) {
		f.mu.Unlock()
		fail(w, http.StatusUnauthorized, "Please sign in")
		return
	}
	a.Lock()
	for k, d := range a.devices {
		if d.sub.Endpoint == sub.Endpoint || time.Now().After(d.until) {
			delete(a.devices, k)
		}
	}
	a.devices[id] = device{ss.user, sub, ss.until}
	a.Unlock()
	f.mu.Unlock()
	respond(w, 200, true)
}
func (f *fair) notify(c change) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	a := f.push
	a.Lock()
	targets := map[string]device{}
	for k, d := range a.devices {
		if time.Now().Before(d.until) {
			targets[k] = d
		}
	}
	a.Unlock()
	for k, d := range targets {
		if c.Action == "ready" && d.user != c.Student {
			continue
		}
		active, e := f.read(ctx, "ACTIVE#"+d.user+"#frostbite")
		if e != nil || active == nil {
			continue
		}
		id := value(active, "requestId")
		row, e := f.read(ctx, "BOOKING#"+d.user+"#"+id)
		if e != nil || row == nil {
			continue
		}
		name := bookedItem(row).ItemName
		msg := name + " is ready. Show your code at Frostbite Kitchen."
		if c.Action == "delay" {
			if value(row, "slotId") != c.Target || value(row, "state") != "Reserved" {
				continue
			}
			s, e := f.read(ctx, "SLOT#"+c.Target)
			if e != nil || rev(s) != c.Revision+1 {
				continue
			}
			msg = "Updated pickup time for " + name + ": " + time.Unix(integer(s, "startsAt")+60*c.Amount, 0).In(time.FixedZone("IST", 19800)).Format("3:04 PM") + " IST. Check your booking."
		} else if id != c.Target || value(row, "state") != "Ready" {
			continue
		}
		a.deliver(ctx, k, d, msg)
	}
}

// Avoid sending a stale snapshot after database reads, and never let a
// late provider rejection delete a replacement subscription.
func (a *alerts) deliver(ctx context.Context, k string, d device, msg string) {
	a.Lock()
	current := a.devices[k] == d && time.Now().Before(d.until)
	a.Unlock()
	if !current {
		return
	}
	status, err := a.send(ctx, d, msg)
	if err != nil {
		log.Print("Push unavailable. Tracking remains active.")
		return
	}
	log.Printf("Push service HTTP %d", status)
	if status == 404 || status == 410 {
		a.Lock()
		if a.devices[k] == d {
			delete(a.devices, k)
		}
		a.Unlock()
	}
}
func (a *alerts) sendPush(ctx context.Context, d device, msg string) (int, error) {
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := webpush.SendNotificationWithContext(ctx, []byte(msg), &d.sub, &webpush.Options{Subscriber: "demo@example.com", HTTPClient: client, VAPIDPublicKey: a.public, VAPIDPrivateKey: a.private, TTL: 300, Urgency: webpush.UrgencyHigh})
	if e != nil {
		return 0, e
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

package notifications

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

type Device struct {
	User  string
	Sub   webpush.Subscription
	Until time.Time
}

type Alerts struct {
	sync.Mutex
	Public, private string
	devices         map[string]Device
	Send            func(context.Context, Device, string) (int, error)
}

func New() *Alerts {
	a := &Alerts{devices: map[string]Device{}}
	a.Send = a.sendPush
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
	a.private, a.Public = pair[0], pair[1]
	return a
}

// Bind runs under the caller's session lock so a late subscription cannot undo logout.
func (a *Alerts) Bind(id string, device Device) {
	a.Lock()
	defer a.Unlock()
	if a.devices == nil {
		a.devices = make(map[string]Device)
	}
	for k, d := range a.devices {
		if d.Sub.Endpoint == device.Sub.Endpoint || time.Now().After(d.Until) {
			delete(a.devices, k)
		}
	}
	a.devices[id] = device
}

// Binding reports the user bound to a session and the total number of bindings.
func (a *Alerts) Binding(id string) (string, int) {
	a.Lock()
	defer a.Unlock()
	return a.devices[id].User, len(a.devices)
}

func (a *Alerts) Remove(id string) { a.Lock(); delete(a.devices, id); a.Unlock() }

// Avoid sending a stale snapshot after database reads, and never let a
// late provider rejection delete a replacement subscription.
func (a *Alerts) deliver(ctx context.Context, k string, d Device, msg string) {
	a.Lock()
	current := a.devices[k] == d && time.Now().Before(d.Until)
	a.Unlock()
	if !current {
		return
	}
	status, err := a.Send(ctx, d, msg)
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

func (a *Alerts) sendPush(ctx context.Context, d Device, msg string) (int, error) {
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := webpush.SendNotificationWithContext(ctx, []byte(msg), &d.Sub, &webpush.Options{Subscriber: "demo@example.com", HTTPClient: client, VAPIDPublicKey: a.Public, VAPIDPrivateKey: a.private, TTL: 300, Urgency: webpush.UrgencyHigh})
	if e != nil {
		return 0, e
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

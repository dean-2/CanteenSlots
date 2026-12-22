//go:build integration

package notifications

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestAlertDeliveryRechecksBinding(t *testing.T) {
	a := &Alerts{devices: map[string]Device{}}
	old := Device{User: "asha", Until: time.Now().Add(time.Hour)}
	old.Sub.Endpoint = "https://fcm.googleapis.com/old"
	fresh := old
	fresh.Sub.Endpoint = "https://fcm.googleapis.com/new"
	calls := 0
	a.Send = func(_ context.Context, _ Device, _ string) (int, error) {
		calls++
		a.Lock()
		a.devices["test"] = fresh
		a.Unlock()
		return http.StatusGone, nil
	}
	a.devices["test"] = old
	a.deliver(t.Context(), "test", old, "fixture")
	a.deliver(t.Context(), "test", old, "fixture")
	if calls != 1 || a.devices["test"] != fresh {
		t.Fatal("old dispatch replaced or sent to a stale subscription")
	}
	a.deliver(t.Context(), "test", fresh, "fixture")
	if calls != 2 || len(a.devices) != 0 {
		t.Fatal("gone subscription not removed")
	}
}

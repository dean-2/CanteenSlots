//go:build integration

package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/storage"
)

func TestPickupContention(t *testing.T) {
	f := menuFixture(t)
	a := booking.Service{Repo: f.Store, Now: time.Now}
	start := make(chan struct{})
	ready := make(chan struct{}, 2)
	done := make(chan booking.Result, 2)
	for i, user := range []string{"asha", "dev"} {
		ctx := context.WithValue(t.Context(), auth.IdentityKey{}, user)
		go func() {
			calls := 0
			_, res := a.ReserveWithCodes(ctx, booking.Request{RequestID: one, SlotID: schedule.Calendar.Windows[1]}, func() string {
				calls++
				if calls == 1 {
					ready <- struct{}{}
					<-start
					return "ABCDEFGH"
				}
				return []string{"BBBBBBBB", "CCCCCCCC"}[i]
			})
			done <- res
		}()
	}
	for range 2 {
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			close(start)
			t.Fatal("did not reach commit")
		}
	}
	close(start)
	x, y := <-done, <-done
	if x.Status != "BOOKED" || y.Status != "BOOKED" || x.Code == y.Code || x.Code != "ABCDEFGH" && y.Code != "ABCDEFGH" {
		t.Fatalf("collision handling: %s %s", x.Status, y.Status)
	}
	checkTotals(t, f.Store, 2, 2, 0)
	for _, user := range []string{"asha", "dev"} {
		ctx := context.WithValue(t.Context(), auth.IdentityKey{}, user)
		status, res := a.ReserveWithCodes(ctx, booking.Request{RequestID: one, SlotID: schedule.Calendar.Windows[1]}, func() string { t.Fatal("replay generated code"); return "" })
		claim, err := f.Read(ctx, "PICKUP#"+res.Code)
		if err != nil || status != 200 || storage.Value(claim, "bookingKey") != booking.BookingKey(ctx, one) {
			t.Fatal("invalid claim or replay")
		}
		if strings.Contains(api(t, f, "canteen", "GET", "board", nil, 200), res.Code) {
			t.Fatal("staff saw code")
		}
	}
}

func TestPickupRetention(t *testing.T) {
	f := menuFixture(t)
	a := booking.Service{Repo: f.Store, Now: time.Now}
	ctx := context.WithValue(t.Context(), auth.IdentityKey{}, "asha")
	fixed := func() string { return "ABCDEFGH" }
	status, res := a.ReserveWithCodes(ctx, booking.Request{RequestID: one, SlotID: schedule.Calendar.Windows[0]}, fixed)
	if status != 201 {
		t.Fatal(res.Status)
	}
	api(t, f, "canteen", "POST", "action", booking.Change{ID: actionID(), Action: "ready", Target: one, Student: "asha"}, 200)
	api(t, f, "canteen", "POST", "action", booking.Change{ID: actionID(), Action: "collect", Target: one, Student: "asha", Revision: 1, Code: res.Code}, 200)
	calls := 0
	r := booking.Request{RequestID: two, SlotID: schedule.Calendar.Windows[1]}
	status, res = a.ReserveWithCodes(ctx, r, func() string { calls++; return fixed() })
	if status != 503 || res.Status != "RETRY_SAME_REQUEST" || calls != booking.MaxCodeAttempts {
		t.Fatalf("unexpected exhaustion %d after %d", status, calls)
	}
	checkTotals(t, f.Store, 1, 0, 2)
	calls = 0
	lost := intercept{f.Store, func(c context.Context, r booking.Request, code string, n int64) error {
		if err := f.Commit(c, r, code, n); err != nil {
			return err
		}
		return context.DeadlineExceeded
	}}
	status, res = (booking.Service{Repo: lost, Now: time.Now}).ReserveWithCodes(ctx, r, func() string {
		calls++
		if calls == 1 {
			return fixed()
		}
		return "BBBBBBBB"
	})
	if status != 200 || res.Status != "REPLAYED" || res.Code != "BBBBBBBB" || calls != 2 {
		t.Fatal("lost response after collision")
	}
	checkTotals(t, f.Store, 2, 1, 2)
}

func TestPickupLegacy(t *testing.T) {
	s := fixture(t, "")
	ctx := t.Context()
	put := func(pk string) {
		row := storage.Item{"pk": storage.String(pk), "pickupCode": storage.String("ABCDEFGH"), "slotId": storage.String(schedule.First)}
		if _, err := s.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: &s.Name, Item: row}); err != nil {
			t.Fatal(err)
		}
	}
	put("BOOKING#" + one)
	for range 2 {
		if err := s.SeedMenu(ctx); err != nil {
			t.Fatal(err)
		}
	}
	put("BOOKING#dev#" + two)
	if !errors.Is(s.SeedMenu(ctx), booking.ErrPickupConflict) {
		t.Fatal("duplicate history accepted")
	}
	claim, err := s.Read(ctx, "PICKUP#ABCDEFGH")
	if err != nil || storage.Value(claim, "bookingKey") != "BOOKING#"+one {
		t.Fatal("legacy claim changed")
	}
}

func TestPickupCutoff(t *testing.T) {
	s := fixture(t, "")
	row, err := s.Read(t.Context(), "SLOT#"+schedule.Later)
	if err != nil {
		t.Fatal(err)
	}
	cutoff := time.Unix(storage.Integer(row, "startsAt"), 0)
	now := cutoff.Add(-time.Second)
	ctx := context.WithValue(t.Context(), auth.IdentityKey{}, "dev")
	a := booking.Service{Repo: s, Now: func() time.Time { return now }}
	_, res := a.ReserveWithCodes(ctx, booking.Request{RequestID: one, SlotID: schedule.Later}, func() string { now = cutoff; return "ABCDEFGH" })
	if res.Status != "SLOT_CLOSED" {
		t.Fatal(res.Status)
	}
	checkTotals(t, s, 0, 0, 0)
}

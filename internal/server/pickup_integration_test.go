//go:build integration

package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func TestPickupContention(t *testing.T) {
	f := menuFixture(t)
	a := app{f.store, time.Now}
	start := make(chan struct{})
	ready := make(chan struct{}, 2)
	done := make(chan result, 2)
	for i, user := range []string{"asha", "dev"} {
		ctx := context.WithValue(t.Context(), identityKey{}, user)
		go func() {
			calls := 0
			_, res := a.reserveWithCodes(ctx, request{RequestID: one, SlotID: windows[1]}, func() string {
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
	checkTotals(t, f.store, 2, 2, 0)
	for _, user := range []string{"asha", "dev"} {
		ctx := context.WithValue(t.Context(), identityKey{}, user)
		status, res := a.reserveWithCodes(ctx, request{RequestID: one, SlotID: windows[1]}, func() string { t.Fatal("replay generated code"); return "" })
		claim, err := f.read(ctx, "PICKUP#"+res.Code)
		if err != nil || status != 200 || value(claim, "bookingKey") != bookingKey(ctx, one) {
			t.Fatal("invalid claim or replay")
		}
		if strings.Contains(api(t, f, "canteen", "GET", "board", nil, 200), res.Code) {
			t.Fatal("staff saw code")
		}
	}
}

func TestPickupRetention(t *testing.T) {
	f := menuFixture(t)
	a := app{f.store, time.Now}
	ctx := context.WithValue(t.Context(), identityKey{}, "asha")
	fixed := func() string { return "ABCDEFGH" }
	status, res := a.reserveWithCodes(ctx, request{RequestID: one, SlotID: windows[0]}, fixed)
	if status != 201 {
		t.Fatal(res.Status)
	}
	api(t, f, "canteen", "POST", "action", change{ID: actionID(), Action: "ready", Target: one, Student: "asha"}, 200)
	api(t, f, "canteen", "POST", "action", change{ID: actionID(), Action: "collect", Target: one, Student: "asha", Revision: 1, Code: res.Code}, 200)
	calls := 0
	r := request{RequestID: two, SlotID: windows[1]}
	status, res = a.reserveWithCodes(ctx, r, func() string { calls++; return fixed() })
	if status != 503 || res.Status != "RETRY_SAME_REQUEST" || calls != maxCodeAttempts {
		t.Fatalf("unexpected exhaustion %d after %d", status, calls)
	}
	checkTotals(t, f.store, 1, 0, 2)
	calls = 0
	lost := intercept{f.store, func(c context.Context, r request, code string, n int64) error {
		if err := f.commit(c, r, code, n); err != nil {
			return err
		}
		return context.DeadlineExceeded
	}}
	status, res = (app{lost, time.Now}).reserveWithCodes(ctx, r, func() string {
		calls++
		if calls == 1 {
			return fixed()
		}
		return "BBBBBBBB"
	})
	if status != 200 || res.Status != "REPLAYED" || res.Code != "BBBBBBBB" || calls != 2 {
		t.Fatal("lost response after collision")
	}
	checkTotals(t, f.store, 2, 1, 2)
}

func TestPickupLegacy(t *testing.T) {
	s := fixture(t, "")
	ctx := t.Context()
	put := func(pk string) {
		row := item{"pk": str(pk), "pickupCode": str("ABCDEFGH"), "slotId": str(first)}
		if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: &s.table, Item: row}); err != nil {
			t.Fatal(err)
		}
	}
	put("BOOKING#" + one)
	for range 2 {
		if err := s.seedMenu(ctx); err != nil {
			t.Fatal(err)
		}
	}
	put("BOOKING#dev#" + two)
	if !errors.Is(s.seedMenu(ctx), errPickupConflict) {
		t.Fatal("duplicate history accepted")
	}
	claim, err := s.read(ctx, "PICKUP#ABCDEFGH")
	if err != nil || value(claim, "bookingKey") != "BOOKING#"+one {
		t.Fatal("legacy claim changed")
	}
}

func TestPickupCutoff(t *testing.T) {
	s := fixture(t, "")
	row, err := s.read(t.Context(), "SLOT#"+later)
	if err != nil {
		t.Fatal(err)
	}
	cutoff := time.Unix(integer(row, "startsAt"), 0)
	now := cutoff.Add(-time.Second)
	ctx := context.WithValue(t.Context(), identityKey{}, "dev")
	a := app{s, func() time.Time { return now }}
	_, res := a.reserveWithCodes(ctx, request{RequestID: one, SlotID: later}, func() string { now = cutoff; return "ABCDEFGH" })
	if res.Status != "SLOT_CLOSED" {
		t.Fatal(res.Status)
	}
	checkTotals(t, s, 0, 0, 0)
}

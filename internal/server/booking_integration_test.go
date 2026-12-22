//go:build integration

package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

const one = "00000000-0000-4000-a000-000000000001"
const two = "00000000-0000-4000-a000-000000000002"

func clock() time.Time { return time.Unix(1797500000, 0) }

func fixture(t *testing.T, name string) booking.Store {
	t.Helper()
	db, err := storage.NewLocalClient()
	if err != nil {
		t.Fatal(err)
	}
	// Only the named persistence probe can use a disposable loopback container.
	if port := os.Getenv("CANTEEN_TEST_PORT"); name != "" && port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n < 1024 {
			t.Fatal("invalid local persistence port")
		}
		cfg, err := storage.LocalConfig()
		if err != nil {
			t.Fatal(err)
		}
		cfg.BaseEndpoint = aws.String(fmt.Sprintf("http://127.0.0.1:%d", n))
		db = dynamodb.NewFromConfig(cfg)
	}
	s := booking.Store{Table: storage.Table{DB: db, Name: name}}
	if name == "" {
		s.Name = "CanteenTest_" + rand.Text()
		t.Cleanup(func() {
			if _, err := db.DeleteTable(context.Background(), &dynamodb.DeleteTableInput{TableName: &s.Name}); err != nil {
				t.Error(err)
			}
		})
	}
	if err = s.Initialize(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	return s
}

type intercept struct {
	booking.Store
	write func(context.Context, booking.Request, string, int64) error
}

func (i intercept) Commit(c context.Context, r booking.Request, code string, n int64) error {
	return i.write(c, r, code, n)
}

type response struct {
	booking.Result
	http int
}

func post(url string, r booking.Request) response {
	b, _ := json.Marshal(r)
	client := http.Client{Timeout: 12 * time.Second}
	resp, err := client.Post(url+"/api/bookings", "application/json", bytes.NewReader(b))
	if err != nil {
		return response{booking.Result{Status: err.Error()}, 0}
	}
	defer resp.Body.Close()
	var body booking.Result
	if err = json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return response{booking.Result{Status: err.Error()}, 0}
	}
	return response{body, resp.StatusCode}
}

func server(t *testing.T, s booking.Repository) string {
	srv := httptest.NewServer(booking.Service{Repo: s, Now: clock}.Routes())
	t.Cleanup(srv.Close)
	return srv.URL
}

func verify(t *testing.T, s booking.Store, id string, left, count int64, migratedCodes ...string) {
	t.Helper()
	row, err := s.Read(t.Context(), "SLOT#"+id)
	if err != nil || storage.Integer(row, "remaining") != left {
		t.Fatalf("remaining=%d expected %d err=%v", storage.Integer(row, "remaining"), left, err)
	}
	scan, err := s.DB.Scan(t.Context(), &dynamodb.ScanInput{TableName: &s.Name, ConsistentRead: aws.Bool(true)})
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range migratedCodes {
		claim, err := s.Read(t.Context(), "PICKUP#"+code)
		if err != nil || storage.Value(claim, "bookingKey") != "BOOKING#"+one {
			t.Fatal("missing migrated code claim")
		}
	}
	if int64(len(scan.Items)-len(migratedCodes)) != 5+count || len(scan.LastEvaluatedKey) > 0 {
		t.Fatalf("unexpected table size %d", len(scan.Items))
	}
	t.Logf("%s remaining=%d bookings=%d", id, left, count)
}

func race(t *testing.T, id, other string) {
	s := fixture(t, "")
	ready := make(chan struct{}, 2)
	gate := make(chan struct{})
	u := server(t, intercept{s, func(c context.Context, r booking.Request, code string, n int64) error {
		select {
		case ready <- struct{}{}:
		default:
		}
		select {
		case <-gate:
			return s.Commit(c, r, code, n)
		case <-c.Done():
			return c.Err()
		}
	}})
	results := make(chan response, 2)
	for _, key := range []string{one, other} {
		go func() { results <- post(u, booking.Request{RequestID: key, SlotID: id}) }()
	}
	for range 2 {
		select {
		case <-ready:
		case <-time.After(6 * time.Second):
			close(gate)
			t.Fatal("requests did not reach barrier")
		}
	}
	close(gate)
	a, b := <-results, <-results
	if a.http != 201 {
		a, b = b, a
	}
	if a.http != 201 || a.Code == "" {
		t.Fatalf("no winner %+v %+v", a, b)
	}
	if b.http == 503 {
		b = post(u, b.Request)
	}
	booking, err := s.Read(t.Context(), "BOOKING#"+a.RequestID)
	if err != nil || storage.Value(booking, "pickupCode") != a.Code || storage.Value(booking, "slotId") != id {
		t.Fatal("missing winner")
	}
	if other == one {
		if b.http != 200 || b.Status != "REPLAYED" || b.Code != a.Code {
			t.Fatalf("replay %+v", b)
		}
		verify(t, s, id, 1, 1)
	} else {
		if b.http != 409 || b.Status != "SLOT_FULL" {
			t.Fatalf("loser %+v", b)
		}
		verify(t, s, id, 0, 1)
	}
	t.Log(a.Status, b.Status)
}

func TestConcurrentLastSpot(t *testing.T) { race(t, schedule.First, two) }
func TestConcurrentSameKey(t *testing.T)  { race(t, schedule.Later, one) }
func TestChangedPayload(t *testing.T) {
	s := fixture(t, "")
	u := server(t, s)
	if post(u, booking.Request{RequestID: one, SlotID: " " + schedule.First + " "}).http != 201 || post(u, booking.Request{RequestID: one, SlotID: schedule.Later}).Status != "REQUEST_ID_CONFLICT" {
		t.Fatal("key conflict")
	}
	verify(t, s, schedule.Later, 2, 1)
}

func TestDuplicateRollback(t *testing.T) {
	s := fixture(t, "")
	r := booking.Request{RequestID: one, SlotID: schedule.Later}
	a := post(server(t, s), r)
	err := s.Commit(t.Context(), r, "OTHER", clock().Unix())
	var e *types.TransactionCanceledException
	if a.http != 201 || !errors.As(err, &e) || len(e.CancellationReasons) != 2 || aws.ToString(e.CancellationReasons[1].Code) != "ConditionalCheckFailed" {
		t.Fatalf("duplicate %v", err)
	}
	verify(t, s, schedule.Later, 1, 1)
	if got := post(server(t, s), r); got.Code != a.Code || got.Status != "REPLAYED" {
		t.Fatal(got)
	}
}

func TestLostResponse(t *testing.T) {
	s := fixture(t, "")
	u := server(t, intercept{s, func(c context.Context, r booking.Request, code string, n int64) error {
		if err := s.Commit(c, r, code, n); err != nil {
			return err
		}
		return context.DeadlineExceeded
	}})
	r := booking.Request{RequestID: one, SlotID: schedule.First}
	a := post(u, r)
	b := post(u, r)
	row, err := s.Read(t.Context(), "BOOKING#"+one)
	if err != nil || a.http != 200 || b.http != 200 || a.Code == "" || a.Code != b.Code || a.Code != storage.Value(row, "pickupCode") {
		t.Fatalf("recovery %+v %+v", a, b)
	}
	verify(t, s, schedule.First, 0, 1)
	t.Log("lost response recovered, same pickup code")
}

func TestUnknownOutcome(t *testing.T) {
	s := fixture(t, "")
	for _, failure := range []error{context.DeadlineExceeded, &types.TransactionCanceledException{}, &types.TransactionConflictException{}} {
		u := server(t, intercept{s, func(context.Context, booking.Request, string, int64) error { return failure }})
		got := post(u, booking.Request{RequestID: one, SlotID: schedule.First})
		if got.http != 503 || got.RequestID != one || got.Status != "RETRY_SAME_REQUEST" {
			t.Fatal(got)
		}
	}
	verify(t, s, schedule.First, 1, 0)
}

func TestStoreFailure(t *testing.T) {
	s := fixture(t, "")
	s.Name = "Missing_" + rand.Text()
	u := server(t, s)
	if got := post(u, booking.Request{RequestID: one, SlotID: schedule.First}); got.http != 503 || got.Status != "RETRY_SAME_REQUEST" {
		t.Fatal(got)
	}
	resp, err := http.Get(u + "/api/slots")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Fatal(resp.Status)
	}
}

func TestSlotStates(t *testing.T) {
	s := fixture(t, "")
	u := server(t, s)
	if post(u, booking.Request{RequestID: one, SlotID: "20261227-1330"}).Status != "SLOT_NOT_FOUND" {
		t.Fatal("missing")
	}
	if post(u, booking.Request{RequestID: one, SlotID: schedule.First}).http != 201 || post(u, booking.Request{RequestID: two, SlotID: schedule.First}).Status != "SLOT_FULL" {
		t.Fatal("full")
	}
	closed := httptest.NewServer(booking.Service{Repo: s, Now: func() time.Time { return time.Unix(2000000000, 0) }}.Routes())
	defer closed.Close()
	if post(closed.URL, booking.Request{RequestID: one, SlotID: schedule.First}).Status != "REPLAYED" || post(closed.URL, booking.Request{RequestID: two, SlotID: schedule.Later}).Status != "SLOT_CLOSED" {
		t.Fatal("closed")
	}
}

func TestSeedPreservesCapacity(t *testing.T) {
	s := fixture(t, "")
	a := post(server(t, s), booking.Request{RequestID: one, SlotID: schedule.First})
	if err := s.Initialize(t.Context(), 3); err != nil {
		t.Fatal(err)
	}
	verify(t, s, schedule.First, 0, 1, a.Code)
	verify(t, s, schedule.Later, 2, 1, a.Code)
	if a.Code == "" || a.Code != post(server(t, s), booking.Request{RequestID: one, SlotID: schedule.First}).Code {
		t.Fatal("changed code")
	}
}

func TestPersistence(t *testing.T) {
	name := os.Getenv("CANTEEN_TEST_TABLE")
	if name == "" {
		t.Skip("use scripts/restart-check.sh")
	}
	if !regexp.MustCompile("^CanteenTest_[a-f0-9]{32}$").MatchString(name) {
		t.Fatal("invalid persistence test table")
	}
	s := fixture(t, name)
	ctx := context.WithValue(t.Context(), auth.IdentityKey{}, "asha")
	status, got := (booking.Service{Repo: s, Now: clock}).Reserve(ctx, booking.Request{RequestID: one, SlotID: schedule.First})
	want := os.Getenv("CANTEEN_EXPECT_CODE")
	verifyAccountPersistence(t, s, want == "")
	if want == "" {
		if status != 201 || got.Code == "" {
			t.Fatal("failed to reserve before restart")
		}
		f := &fair{Store: s, sessions: map[string]auth.Session{"canteen": {User: "canteen", Until: time.Now().Add(time.Hour)}}}
		api(t, f, "canteen", "PATCH", "menu/"+inventory.Noodles, map[string]any{"actionId": two, "revision": 2, "archived": true, "limit": 9, "pricePaise": 9900}, 200)
		fmt.Println("StoredCode=" + got.Code)
	} else if status != 200 || got.Status != "REPLAYED" || got.Code != want {
		t.Fatal("failed to recover after restart")
	}
	if d := stock(t, s, inventory.Noodles); !d.Archived || d.Accepted != 1 || d.Remaining != 8 || d.Price != 9900 || d.Version != 2 || d.Revision != 3 {
		t.Fatal("menu did not survive")
	}
	checkTotals(t, s, 1, 1, 1)
	row, err := s.Read(ctx, booking.BookingKey(ctx, one))
	if err != nil || inventory.BookedItem(row).PricePaise != 6000 {
		t.Fatal("changed booking snapshot")
	}
	active, err := s.Read(ctx, booking.ActiveKey(ctx))
	if err != nil || storage.Value(active, "requestId") != one {
		t.Fatal("missing active claim")
	}
	slot, err := s.Read(ctx, "SLOT#"+schedule.First)
	if err != nil || storage.Integer(slot, "remaining") != 0 {
		t.Fatal("invalid remaining after reservation")
	}
	if want != "" {
		if _, err := s.DB.DeleteTable(t.Context(), &dynamodb.DeleteTableInput{TableName: &name}); err != nil {
			t.Fatal(err)
		}
	}
}

type failedRecovery struct {
	booking.Store
	attempted bool
}

func (f *failedRecovery) Commit(context.Context, booking.Request, string, int64) error {
	f.attempted = true
	return context.DeadlineExceeded
}

func (f *failedRecovery) Read(c context.Context, k string) (storage.Item, error) {
	if f.attempted {
		return nil, context.DeadlineExceeded
	}
	return f.Store.Read(c, k)
}

func TestRecoveryReadFailure(t *testing.T) {
	s := fixture(t, "")
	got := post(server(t, &failedRecovery{Store: s}), booking.Request{RequestID: one, SlotID: schedule.First})
	if got.http != 503 || got.Status != "RETRY_SAME_REQUEST" || got.RequestID != one {
		t.Fatal(got)
	}
	verify(t, s, schedule.First, 1, 0)
}

func TestTimeoutOnExhaustedWindow(t *testing.T) {
	s := fixture(t, "")
	if post(server(t, s), booking.Request{RequestID: one, SlotID: schedule.First}).http != 201 {
		t.Fatal("fixture")
	}
	for _, failure := range []error{
		context.DeadlineExceeded,
		&types.TransactionCanceledException{CancellationReasons: []types.CancellationReason{
			{Code: aws.String("ConditionalCheckFailed")}, {Code: aws.String("None")},
		}},
	} {
		u := server(t, intercept{s, func(context.Context, booking.Request, string, int64) error { return failure }})
		got := post(u, booking.Request{RequestID: two, SlotID: schedule.First})
		if got.http != 503 || got.Status != "RETRY_SAME_REQUEST" || got.RequestID != two {
			t.Fatal(got)
		}
	}
	verify(t, s, schedule.First, 0, 1)
}

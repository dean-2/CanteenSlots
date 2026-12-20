//go:build integration

package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"
)

const one = "00000000-0000-4000-a000-000000000001"
const two = "00000000-0000-4000-a000-000000000002"

func clock() time.Time { return time.Unix(1797500000, 0) }

func fixture(t *testing.T, name string) store {
	t.Helper()
	db, err := newStore()
	if err != nil {
		t.Fatal(err)
	}
	// Only the named persistence probe can use a disposable loopback container.
	if port := os.Getenv("CANTEEN_TEST_PORT"); name != "" && port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n < 1024 {
			t.Fatal("invalid local persistence port")
		}
		cfg, err := localConfig()
		if err != nil {
			t.Fatal(err)
		}
		cfg.BaseEndpoint = aws.String(fmt.Sprintf("http://127.0.0.1:%d", n))
		db = dynamodb.NewFromConfig(cfg)
	}
	s := store{db, name}
	if name == "" {
		s.table = "CanteenTest_" + rand.Text()
		t.Cleanup(func() {
			if _, err := db.DeleteTable(context.Background(), &dynamodb.DeleteTableInput{TableName: &s.table}); err != nil {
				t.Error(err)
			}
		})
	}
	if err = s.initialize(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	return s
}

type intercept struct {
	store
	write func(context.Context, request, string, int64) error
}

func (i intercept) commit(c context.Context, r request, code string, n int64) error {
	return i.write(c, r, code, n)
}

type response struct {
	result
	http int
}

func post(url string, r request) response {
	b, _ := json.Marshal(r)
	client := http.Client{Timeout: 12 * time.Second}
	resp, err := client.Post(url+"/api/bookings", "application/json", bytes.NewReader(b))
	if err != nil {
		return response{result{Status: err.Error()}, 0}
	}
	defer resp.Body.Close()
	var body result
	if err = json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return response{result{Status: err.Error()}, 0}
	}
	return response{body, resp.StatusCode}
}
func server(t *testing.T, s repository) string {
	srv := httptest.NewServer(app{s, clock}.routes())
	t.Cleanup(srv.Close)
	return srv.URL
}
func verify(t *testing.T, s store, id string, left, count int64, migratedCodes ...string) {
	t.Helper()
	row, err := s.read(t.Context(), "SLOT#"+id)
	if err != nil || integer(row, "remaining") != left {
		t.Fatalf("remaining=%d expected %d err=%v", integer(row, "remaining"), left, err)
	}
	scan, err := s.db.Scan(t.Context(), &dynamodb.ScanInput{TableName: &s.table, ConsistentRead: aws.Bool(true)})
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range migratedCodes {
		claim, err := s.read(t.Context(), "PICKUP#"+code)
		if err != nil || value(claim, "bookingKey") != "BOOKING#"+one {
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
	u := server(t, intercept{s, func(c context.Context, r request, code string, n int64) error {
		select {
		case ready <- struct{}{}:
		default:
		}
		select {
		case <-gate:
			return s.commit(c, r, code, n)
		case <-c.Done():
			return c.Err()
		}
	}})
	results := make(chan response, 2)
	for _, key := range []string{one, other} {
		go func() { results <- post(u, request{RequestID: key, SlotID: id}) }()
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
		b = post(u, b.request)
	}
	booking, err := s.read(t.Context(), "BOOKING#"+a.RequestID)
	if err != nil || value(booking, "pickupCode") != a.Code || value(booking, "slotId") != id {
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
func TestConcurrentLastSpot(t *testing.T) { race(t, first, two) }
func TestConcurrentSameKey(t *testing.T)  { race(t, later, one) }
func TestChangedPayload(t *testing.T) {
	s := fixture(t, "")
	u := server(t, s)
	if post(u, request{RequestID: one, SlotID: " " + first + " "}).http != 201 || post(u, request{RequestID: one, SlotID: later}).Status != "REQUEST_ID_CONFLICT" {
		t.Fatal("key conflict")
	}
	verify(t, s, later, 2, 1)
}
func TestDuplicateRollback(t *testing.T) {
	s := fixture(t, "")
	r := request{RequestID: one, SlotID: later}
	a := post(server(t, s), r)
	err := s.commit(t.Context(), r, "OTHER", clock().Unix())
	var e *types.TransactionCanceledException
	if a.http != 201 || !errors.As(err, &e) || len(e.CancellationReasons) != 2 || aws.ToString(e.CancellationReasons[1].Code) != "ConditionalCheckFailed" {
		t.Fatalf("duplicate %v", err)
	}
	verify(t, s, later, 1, 1)
	if got := post(server(t, s), r); got.Code != a.Code || got.Status != "REPLAYED" {
		t.Fatal(got)
	}
}
func TestLostResponse(t *testing.T) {
	s := fixture(t, "")
	u := server(t, intercept{s, func(c context.Context, r request, code string, n int64) error {
		if err := s.commit(c, r, code, n); err != nil {
			return err
		}
		return context.DeadlineExceeded
	}})
	r := request{RequestID: one, SlotID: first}
	a := post(u, r)
	b := post(u, r)
	row, err := s.read(t.Context(), "BOOKING#"+one)
	if err != nil || a.http != 200 || b.http != 200 || a.Code == "" || a.Code != b.Code || a.Code != value(row, "pickupCode") {
		t.Fatalf("recovery %+v %+v", a, b)
	}
	verify(t, s, first, 0, 1)
	t.Log("lost response recovered, same pickup code")
}
func TestUnknownOutcome(t *testing.T) {
	s := fixture(t, "")
	for _, failure := range []error{context.DeadlineExceeded, &types.TransactionCanceledException{}, &types.TransactionConflictException{}} {
		u := server(t, intercept{s, func(context.Context, request, string, int64) error { return failure }})
		got := post(u, request{RequestID: one, SlotID: first})
		if got.http != 503 || got.RequestID != one || got.Status != "RETRY_SAME_REQUEST" {
			t.Fatal(got)
		}
	}
	verify(t, s, first, 1, 0)
}
func TestStoreFailure(t *testing.T) {
	s := fixture(t, "")
	s.table = "Missing_" + rand.Text()
	u := server(t, s)
	if got := post(u, request{RequestID: one, SlotID: first}); got.http != 503 || got.Status != "RETRY_SAME_REQUEST" {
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
	if post(u, request{RequestID: one, SlotID: "20261227-1330"}).Status != "SLOT_NOT_FOUND" {
		t.Fatal("missing")
	}
	if post(u, request{RequestID: one, SlotID: first}).http != 201 || post(u, request{RequestID: two, SlotID: first}).Status != "SLOT_FULL" {
		t.Fatal("full")
	}
	closed := httptest.NewServer(app{s, func() time.Time { return time.Unix(2000000000, 0) }}.routes())
	defer closed.Close()
	if post(closed.URL, request{RequestID: one, SlotID: first}).Status != "REPLAYED" || post(closed.URL, request{RequestID: two, SlotID: later}).Status != "SLOT_CLOSED" {
		t.Fatal("closed")
	}
}
func TestSeedPreservesCapacity(t *testing.T) {
	s := fixture(t, "")
	a := post(server(t, s), request{RequestID: one, SlotID: first})
	if err := s.initialize(t.Context(), 3); err != nil {
		t.Fatal(err)
	}
	verify(t, s, first, 0, 1, a.Code)
	verify(t, s, later, 2, 1, a.Code)
	if a.Code == "" || a.Code != post(server(t, s), request{RequestID: one, SlotID: first}).Code {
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
	ctx := context.WithValue(t.Context(), identityKey{}, "asha")
	status, got := (app{s, clock}).reserve(ctx, request{RequestID: one, SlotID: first})
	want := os.Getenv("CANTEEN_EXPECT_CODE")
	verifyAccountPersistence(t, s, want == "")
	if want == "" {
		if status != 201 || got.Code == "" {
			t.Fatal("failed to reserve before restart")
		}
		f := &fair{store: s, sessions: map[string]session{"canteen": {user: "canteen", until: time.Now().Add(time.Hour)}}}
		api(t, f, "canteen", "PATCH", "menu/"+noodles, map[string]any{"actionId": two, "revision": 2, "archived": true, "limit": 9, "pricePaise": 9900}, 200)
		fmt.Println("StoredCode=" + got.Code)
	} else if status != 200 || got.Status != "REPLAYED" || got.Code != want {
		t.Fatal("failed to recover after restart")
	}
	if d := stock(t, s, noodles); !d.Archived || d.Accepted != 1 || d.Remaining != 8 || d.Price != 9900 || d.Version != 2 || d.Revision != 3 {
		t.Fatal("menu did not survive")
	}
	checkTotals(t, s, 1, 1, 1)
	row, err := s.read(ctx, bookingKey(ctx, one))
	if err != nil || bookedItem(row).PricePaise != 6000 {
		t.Fatal("changed booking snapshot")
	}
	active, err := s.read(ctx, activeKey(ctx))
	if err != nil || value(active, "requestId") != one {
		t.Fatal("missing active claim")
	}
	slot, err := s.read(ctx, "SLOT#"+first)
	if err != nil || integer(slot, "remaining") != 0 {
		t.Fatal("invalid remaining after reservation")
	}
	if want != "" {
		if _, err := s.db.DeleteTable(t.Context(), &dynamodb.DeleteTableInput{TableName: &name}); err != nil {
			t.Fatal(err)
		}
	}
}

type failedRecovery struct {
	store
	attempted bool
}

func (f *failedRecovery) commit(context.Context, request, string, int64) error {
	f.attempted = true
	return context.DeadlineExceeded
}
func (f *failedRecovery) read(c context.Context, k string) (item, error) {
	if f.attempted {
		return nil, context.DeadlineExceeded
	}
	return f.store.read(c, k)
}
func TestRecoveryReadFailure(t *testing.T) {
	s := fixture(t, "")
	got := post(server(t, &failedRecovery{store: s}), request{RequestID: one, SlotID: first})
	if got.http != 503 || got.Status != "RETRY_SAME_REQUEST" || got.RequestID != one {
		t.Fatal(got)
	}
	verify(t, s, first, 1, 0)
}
func TestTimeoutOnExhaustedWindow(t *testing.T) {
	s := fixture(t, "")
	if post(server(t, s), request{RequestID: one, SlotID: first}).http != 201 {
		t.Fatal("fixture")
	}
	for _, failure := range []error{
		context.DeadlineExceeded,
		&types.TransactionCanceledException{CancellationReasons: []types.CancellationReason{
			{Code: aws.String("ConditionalCheckFailed")}, {Code: aws.String("None")},
		}},
	} {
		u := server(t, intercept{s, func(context.Context, request, string, int64) error { return failure }})
		got := post(u, request{RequestID: two, SlotID: first})
		if got.http != 503 || got.Status != "RETRY_SAME_REQUEST" || got.RequestID != two {
			t.Fatal(got)
		}
	}
	verify(t, s, first, 0, 1)
}

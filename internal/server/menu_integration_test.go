//go:build integration

package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func menuFixture(t *testing.T) *fair {
	t.Helper()
	old := windows
	windows = []string{"20991227-1230", "20991227-1245"}
	t.Cleanup(func() { windows = old })
	s := fixture(t, "")
	f := &fair{store: s, sessions: map[string]session{}, push: &alerts{devices: map[string]device{}}}
	for user := range roles {
		f.sessions[user] = session{user: user, until: time.Now().Add(time.Hour)}
	}
	return f
}

func apiCall(f *fair, user, method, path string, body any) *httptest.ResponseRecorder {
	data, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/api/"+path, bytes.NewReader(data))
	r.Header.Set("Content-Type", "application/json")
	portal := "student_"
	if user == "canteen" {
		portal = "staff_"
	}
	if user != "" {
		r.AddCookie(&http.Cookie{Name: portal + f.table, Value: user})
	}
	w := httptest.NewRecorder()
	f.routes(user == "canteen").ServeHTTP(w, r)
	return w
}
func api(t *testing.T, f *fair, user, method, path string, body any, status int) string {
	t.Helper()
	w := apiCall(f, user, method, path, body)
	if w.Code != status {
		t.Fatalf("%s %s expected %d got %d", method, path, status, w.Code)
	}
	return w.Body.String()
}
func stock(t *testing.T, s store, id string) dish {
	t.Helper()
	row, err := s.read(t.Context(), menuKey(id))
	d, ok := readDish(row)
	if err != nil || !ok {
		t.Fatalf("missing stock for %s: %v", id, err)
	}
	return d
}
func checkTotals(t *testing.T, s store, orders, claims, audits int) {
	t.Helper()
	rows, err := s.scan(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]string{}
	for _, row := range rows {
		if pk := value(row, "pk"); strings.HasPrefix(pk, "PICKUP#") {
			codes[pk] = value(row, "bookingKey")
		}
	}
	if len(codes) != orders {
		t.Fatalf("got %d code claims for %d orders", len(codes), orders)
	}
	sold := map[string]int64{}
	used := map[string]int64{}
	for _, row := range rows {
		switch strings.Split(value(row, "pk"), "#")[0] {
		case "ACTIVE":
			claims--
		case "AUDIT":
			audits--
			if value(row, "actor") != "canteen" {
				t.Fatal("wrong actor")
			}
		case "BOOKING":
			if codes["PICKUP#"+value(row, "pickupCode")] != value(row, "pk") {
				t.Fatal("missing or mismatched pickup claim")
			}
			orders--
			sold[bookedItem(row).ItemID]++
			used[value(row, "slotId")]++
		}
	}
	if orders != 0 || claims != 0 || audits != 0 {
		t.Fatalf("unexpected record deltas %d/%d/%d", orders, claims, audits)
	}
	for _, row := range rows {
		if d, ok := readDish(row); ok {
			if d.Accepted != sold[d.ID] {
				t.Fatal("stock disagrees with orders")
			}
			delete(sold, d.ID)
		}
		if strings.HasPrefix(value(row, "pk"), "SLOT#") {
			if integer(row, "capacity")-integer(row, "remaining") != used[value(row, "slotId")] {
				t.Fatal("spot count disagrees with orders")
			}
		}
	}
	if len(sold) != 0 {
		t.Fatal("missing stock row")
	}
}
func TestMenuLifecycle(t *testing.T) {
	f := menuFixture(t)
	create := map[string]any{"actionId": one, "name": "Chicken Fried Rice", "pricePaise": 12000, "dietaryLabel": "Non-veg", "limit": 20}
	api(t, f, "", "GET", "menu", nil, 401)
	api(t, f, "asha", "POST", "menu", create, 403)
	api(t, f, "asha", "PATCH", "menu/"+noodles, create, 403)
	api(t, f, "asha", "POST", "images", nil, 403)
	original := api(t, f, "canteen", "POST", "menu", create, 200)
	create["limit"] = 25
	api(t, f, "canteen", "POST", "menu", create, 409)
	create["limit"] = 20
	edit := func(rev int, key string, val any, status int) string {
		return api(t, f, "canteen", "PATCH", "menu/"+one, map[string]any{"actionId": actionID(), "revision": rev, key: val}, status)
	}
	get := func() string { return api(t, f, "asha", "GET", "menu", nil, 200) }
	if body := get(); strings.Contains(body, "accepted") || strings.Contains(body, "revision") || !strings.Contains(body, "Chicken Fried Rice") {
		t.Fatal("wrong student menu")
	}
	edit(1, "image", "https://example.com/a.jpg", 400)
	edit(1, "pricePaise", 12500, 200)
	edit(1, "limit", 10, 409)
	r := request{RequestID: two, SlotID: windows[1], ItemID: one, ItemVersion: 1}
	book := func(status int) string { return api(t, f, "asha", "POST", "bookings", r, status) }
	if !strings.Contains(book(409), "ITEM_CHANGED") {
		t.Fatal("price not checked")
	}
	edit(2, "description", "Fresh rice", 200)
	r.ItemVersion = 2
	if !strings.Contains(book(409), "ITEM_CHANGED") {
		t.Fatal("description not checked")
	}
	r.ItemVersion = 3
	edit(3, "manualAvailable", false, 200)
	if !strings.Contains(book(409), "ITEM_UNAVAILABLE") || !strings.Contains(get(), one) {
		t.Fatal("manual sellout failed")
	}
	edit(4, "manualAvailable", true, 200)
	checkTotals(t, f.store, 0, 0, 5)
	var ticket result
	if json.Unmarshal([]byte(book(201)), &ticket) != nil || ticket.Code == "" {
		t.Fatal("missing code")
	}
	edit(6, "limit", 0, 409)
	edit(6, "limit", 1, 200)
	if !strings.Contains(api(t, f, "dev", "POST", "bookings", r, 409), "ITEM_SOLD_OUT") {
		t.Fatal("stock exhausted")
	}
	edit(7, "name", "Updated Rice", 200)
	edit(8, "archived", true, 200)
	if strings.Contains(get(), one) || !strings.Contains(api(t, f, "canteen", "GET", "menu", nil, 200), "Updated Rice") {
		t.Fatal("archive visibility")
	}
	if err := f.seedMenu(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(api(t, f, "dev", "POST", "bookings", r, 409), "ITEM_UNAVAILABLE") {
		t.Fatal("archived booking")
	}
	if !strings.Contains(book(200), ticket.Code) {
		t.Fatal("replay after archive failed")
	}
	r.ItemID = noodles
	if !strings.Contains(book(409), "REQUEST_ID_CONFLICT") {
		t.Fatal("changed item accepted")
	}
	board := api(t, f, "canteen", "GET", "board", nil, 200)
	if strings.Contains(board, ticket.Code) || !strings.Contains(board, `"ItemName":"Chicken Fried Rice"`) || !strings.Contains(board, `"PricePaise":12500`) {
		t.Fatal("incorrect staff snapshot")
	}
	edit(9, "archived", false, 200)
	edit(10, "limit", 25, 200)
	if d := stock(t, f.store, one); d.Version != 4 || d.Remaining != 24 || !d.Available {
		t.Fatal("bad restored stock")
	}
	if api(t, f, "canteen", "POST", "menu", create, 200) != original {
		t.Fatal("create retry changed")
	}
	checkTotals(t, f.store, 1, 1, 10)
}

func TestMenuRaces(t *testing.T) {
	for _, mode := range []string{"last serving", "last spot", "same owner", "reduce", "change price"} {
		t.Run(mode, func(t *testing.T) {
			f := menuFixture(t)
			patch := func(rev int, key string, n int) *httptest.ResponseRecorder {
				return apiCall(f, "canteen", "PATCH", "menu/"+noodles, map[string]any{"actionId": actionID(), "revision": rev, key: n})
			}
			if patch(1, "limit", 1).Code != 200 {
				t.Fatal("initial limit")
			}
			gate := make(chan struct{})
			waiting := make(chan struct{}, 2)
			a := app{intercept{f.store, func(ctx context.Context, r request, code string, n int64) error {
				waiting <- struct{}{}
				select {
				case <-gate:
					return f.commit(ctx, r, code, n)
				case <-time.After(8 * time.Second):
					return context.DeadlineExceeded
				}
			}}, time.Now}
			done := make(chan string, 2)
			book := func(user, id, slot, food string) {
				_, res := a.reserve(context.WithValue(t.Context(), identityKey{}, user), request{RequestID: id, SlotID: slot, ItemID: food, ItemVersion: 1})
				done <- res.Status
			}
			go book("asha", one, windows[0], noodles)
			wait := func() {
				select {
				case <-waiting:
				case <-time.After(5 * time.Second):
					t.Fatal("did not reach commit")
				}
			}
			wait()
			if mode == "reduce" || mode == "change price" {
				key, n, expected := "limit", 0, "ITEM_SOLD_OUT"
				if mode == "change price" {
					key, n, expected = "pricePaise", 7000, "ITEM_CHANGED"
				}
				if patch(2, key, n).Code != 200 {
					t.Fatal("edit failed")
				}
				close(gate)
				if got := <-done; got != expected {
					t.Fatalf("after edit got %s", got)
				}
				checkTotals(t, f.store, 0, 0, 2)
				return
			}
			switch mode {
			case "last serving":
				go book("dev", two, windows[1], noodles)
			case "last spot":
				go book("dev", two, windows[0], "hot-chocolate")
			case "same owner":
				go book("asha", two, windows[1], "steamed-momos")
			}
			wait()
			close(gate)
			x, y := <-done, <-done
			if y == "BOOKED" {
				x, y = y, x
			}
			expected := map[string]string{"last serving": "ITEM_SOLD_OUT", "last spot": "SLOT_FULL", "same owner": "ACTIVE_ORDER"}
			if x != "BOOKED" || y != expected[mode] {
				t.Fatalf("results %s %s", x, y)
			}
			if mode == "last serving" && patch(2, "limit", 0).Code != 409 {
				t.Fatal("stale reduction")
			}
			checkTotals(t, f.store, 1, 1, 1)
		})
	}
}

func TestMenuImages(t *testing.T) {
	f := menuFixture(t)
	upload := func(body []byte, format, id string, status int) string {
		r := httptest.NewRequest("POST", "/api/images", bytes.NewReader(body))
		r.Header.Set("Content-Type", format)
		r.Header.Set("X-Action-ID", id)
		r.AddCookie(&http.Cookie{Name: "staff_" + f.table, Value: "canteen"})
		w := httptest.NewRecorder()
		f.routes(true).ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("upload %d wanted %d", w.Code, status)
		}
		return w.Body.String()
	}
	var data bytes.Buffer
	png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 32, 32)))
	upload([]byte("not an image"), "image/png", one, 415)
	upload(data.Bytes(), "image/jpeg", one, 415)
	upload(make([]byte, 4<<20+1), "image/png", one, 413)
	result := upload(data.Bytes(), "image/png", one, 200)
	if upload(data.Bytes(), "image/png", one, 200) != result {
		t.Fatal("upload replay")
	}
	var photo struct{ Image string }
	if json.Unmarshal([]byte(result), &photo) != nil || !imagePath.MatchString(photo.Image) {
		t.Fatal("image URL")
	}
	api(t, f, "canteen", "PATCH", "menu/"+noodles, map[string]any{"actionId": two, "revision": 1, "image": photo.Image}, 200)
	api(t, f, "", "GET", strings.TrimPrefix(photo.Image, "/api/"), nil, 401)
	body := api(t, f, "asha", "GET", strings.TrimPrefix(photo.Image, "/api/"), nil, 200)
	if _, err := jpeg.Decode(strings.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	upload([]byte(body), "image/jpeg", one, 409)
	upload([]byte(body), "image/jpeg", actionID(), 200)
	// Two white pixels per side, encoded as lossless WebP.
	webp, err := base64.StdEncoding.DecodeString("UklGRh4AAABXRUJQVlA4TBEAAAAvAUAAAAfQ//73v/+BiOh/AAA=")
	if err != nil {
		t.Fatal(err)
	}
	upload(webp, "image/webp", actionID(), 200)
	checkTotals(t, f.store, 0, 0, 4)
	if !strings.Contains(api(t, f, "asha", "GET", "images/"+strings.Repeat("A", 26)+".jpg", nil, 200), "No photo") {
		t.Fatal("missing image fallback")
	}
}

func TestLegacyMenu(t *testing.T) {
	f := menuFixture(t)
	ctx := t.Context()
	if _, err := f.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: &f.table, Key: key(menuKey(noodles))}); err != nil {
		t.Fatal(err)
	}
	row := item{"pk": str("BOOKING#asha#" + one), "owner": str("asha"), "requestId": str(one), "slotId": str(windows[0]), "pickupCode": str("TESTONLY"), "state": str("Collected")}
	if _, err := f.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: &f.table, Item: row}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.seedMenu(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if d := stock(t, f.store, noodles); d.Accepted != 1 || d.Remaining != 19 {
		t.Fatal("legacy count")
	}
	if !strings.Contains(api(t, f, "asha", "GET", "board", nil, 200), "Masala Noodles") {
		t.Fatal("legacy snapshot")
	}
	if !strings.Contains(api(t, f, "asha", "POST", "bookings", request{RequestID: one, SlotID: windows[0]}, 200), "TESTONLY") {
		t.Fatal("legacy replay")
	}
}

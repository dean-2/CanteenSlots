//go:build integration

package dashboard

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/storage"
)

func TestDashboardPagination(t *testing.T) {
	d := &Cache{}

	d.day = schedule.ServiceDate()
	d.until = time.Now().Add(time.Minute)
	d.rows = map[string]storage.Item{}
	d.dirty = map[string]bool{}
	for _, id := range schedule.Calendar.Windows {
		d.rows["SLOT#"+id] = storage.Key("SLOT#" + id)
	}
	for i := 0; i < PageSize+2; i++ {
		pk := "AUDIT#canteen#" + rand.Text()
		row := storage.Key(pk)
		row["at"] = storage.Number(int64(i))
		d.rows[pk] = row
		pk = "BOOKING#asha#" + rand.Text()
		row = storage.Key(pk)
		row["createdAt"] = storage.Number(int64(i))
		row["owner"] = storage.String("asha")
		row["state"] = storage.String("Collected")
		d.rows[pk] = row
	}
	d.index()
	for _, user := range []string{"asha", "canteen"} {
		ctx := context.WithValue(t.Context(), auth.IdentityKey{}, user)
		first, _, err := d.List(context.WithValue(ctx, PageKey{}, 0), storage.Table{}, false)
		if err != nil {
			t.Fatal(err)
		}
		anchor := HistoryID(first[PageSize-1])
		for page, size := range []int{PageSize, 2, 0} {
			rows, more, err := d.List(context.WithValue(ctx, PageKey{}, page), storage.Table{}, false)
			if err != nil || len(rows) != size+len(schedule.Calendar.Windows) || more != (page == 0) {
				t.Fatalf("page %d size %d", page, len(rows))
			}
			for i, row := range rows[:size] {
				field := "createdAt"
				if user == "canteen" {
					field = "at"
				}
				if storage.Integer(row, field) != int64(PageSize+1-page*PageSize-i) {
					t.Fatal("incorrect page order or visibility")
				}
			}
		}

		pk := "AUDIT#canteen#" + rand.Text()
		if user != "canteen" {
			pk = "BOOKING#asha#" + rand.Text()
		}
		row := storage.Key(pk)
		row["at"], row["createdAt"] = storage.Number(100), storage.Number(100)
		row["owner"], row["state"] = storage.String(user), storage.String("Collected")
		d.rows[pk] = row
		d.index()
		next, more, err := d.List(context.WithValue(context.WithValue(ctx, PageKey{}, 1), AfterKey{}, anchor), storage.Table{}, false)
		if err != nil || more || len(next) != 2+len(schedule.Calendar.Windows) || HistoryID(next[0]) == anchor {
			t.Fatal("new insertion shifted older page")
		}
	}
}

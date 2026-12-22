package server

import (
	"net/http/httptest"
	"testing"

	"canteenslots/internal/storage"
)

func TestAuthBudgets(t *testing.T) {
	f := &fair{accounts: &storage.Table{}}
	student, staff := f.routes(false), f.routes(true)
	for _, tc := range []struct {
		staff bool
		path  string
	}{{false, "login"}, {true, "login"}, {false, "register"}} {
		h := student
		if tc.staff {
			h = staff
		}
		results := make(chan int, 20)
		for range 20 {
			go func() {
				w := httptest.NewRecorder()
				r := httptest.NewRequest("POST", "/api/"+tc.path, nil)
				h.ServeHTTP(w, r)
				if w.Code == 429 && (w.Header().Get("Retry-After") == "" || w.Body.String() != "{\"error\":\"RATE_LIMITED\"}\n") {
					t.Errorf("invalid retry response %v", w)
				}
				results <- w.Code
			}()
		}
		counts := map[int]int{}
		for range 20 {
			counts[<-results]++
		}
		if counts[400] != 10 || counts[429] != 10 {
			t.Fatalf("%v: %v", tc, counts)
		}
	}
}

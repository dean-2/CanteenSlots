package server

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuthWindow(t *testing.T) {
	var l authLimit
	now := time.Now()
	for i := 0; i < 10; i++ {
		if l.reserve(now.Add(time.Duration(i)*time.Second)) != 0 {
			t.Fatal("early rejection")
		}
	}
	if l.reserve(now.Add(59*time.Second)) != time.Second || l.reserve(now.Add(time.Minute)) != 0 || l.reserve(now.Add(time.Minute)) != time.Second {
		t.Fatal("rolling expiry")
	}
}

func TestAuthBudgets(t *testing.T) {
	f := &fair{accounts: &store{}}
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

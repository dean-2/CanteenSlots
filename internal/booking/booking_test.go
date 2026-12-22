package booking

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInvalidBooking(t *testing.T) {
	for _, body := range []string{"{}", "null", `{"requestId":"bad","slotId":"20261227-1230"}`, `{"requestId":"00000000-0000-4000-a000-000000000001","slotId":"20261227-1230","quantity":2}`, `{}{}`} {
		r := httptest.NewRequest("POST", "/api/bookings", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		Service{}.Routes().ServeHTTP(w, r)
		if w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
}

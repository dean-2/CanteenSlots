package server

import (
	"bytes"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
)

func TestSocialCard(t *testing.T) {
	png, err := os.ReadFile("../../web/winter-fair.png")
	if err != nil {
		t.Fatal(err)
	}
	for _, staff := range []bool{false, true} {
		h := (&fair{}).routes(staff)
		for _, method := range []string{"GET", "HEAD"} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(method, "/winter-fair.png", nil))
			if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Content-Length") != strconv.Itoa(len(png)) || w.Header().Get("Set-Cookie") != "" {
				t.Fatalf("staff=%t %s: %d %v", staff, method, w.Code, w.Header())
			}
			if method == "GET" && !bytes.Equal(w.Body.Bytes(), png) || method == "HEAD" && w.Body.Len() != 0 {
				t.Fatalf("staff=%t %s unexpected body", staff, method)
			}
		}
		for _, tc := range []struct{ method, path string }{
			{"POST", "/winter-fair.png"}, {"PUT", "/winter-fair.png"}, {"GET", "/winter-fair.png/"}, {"GET", "/winter-fair%2epng"}, {"GET", "/winter-fair.png.bak"}, {"GET", "/fair.go"}, {"HEAD", "/README.md"}, {"GET", "/api/board"}, {"GET", "/api/images/ABCDEFGHIJKLMNOPQRSTUVWXYZ.jpg"},
		} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
			if w.Code != 401 || w.Header().Get("Content-Type") == "image/png" {
				t.Errorf("staff=%t %s %s: %d", staff, tc.method, tc.path, w.Code)
			}
		}
	}
}

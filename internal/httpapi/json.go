package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
)

func Fail(w http.ResponseWriter, n int, msg string) { Respond(w, n, map[string]string{"error": msg}) }
func Parse(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if r.Header.Get("Content-Type") != "application/json" || d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		Fail(w, 400, "Invalid request")
		return false
	}
	return true
}

func Respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if status == 503 {
		w.Header().Set("Retry-After", "2")
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

var UUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

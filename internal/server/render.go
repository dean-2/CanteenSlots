package server

import (
	"net/http"
	"sync/atomic"

	"canteenslots/internal/httpapi"
)

// Publish the fully initialized portals in one step. Until then, serve
// only embedded assets. Never queue or replay writes during a cold start.
type startupHandler struct{ ready atomic.Pointer[http.Handler] }

func (s *startupHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h := s.ready.Load(); h != nil {
		(*h).ServeHTTP(w, r)
		return
	}
	if r.URL.Path == "/staff" && r.Method == "GET" {
		http.Redirect(w, r, "/staff/", http.StatusTemporaryRedirect)
		return
	}
	if r.URL.Path == "/staff/" && r.Method == "GET" {
		http.StripPrefix("/staff", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveAsset(w, r) })).ServeHTTP(w, r)
		return
	}
	if serveAsset(w, r) {
		return
	}
	w.Header().Set("Retry-After", "2")
	httpapi.Fail(w, http.StatusServiceUnavailable, "STARTING")
}

func (f *fair) portals() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("/staff/", http.StripPrefix("/staff", f.routes(true)))
	mux.Handle("/", f.routes(false))
	return mux
}

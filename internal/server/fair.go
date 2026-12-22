package server

import (
	"context"
	"crypto/rand"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/dashboard"
	"canteenslots/internal/deployment"
	"canteenslots/internal/httpapi"
	"canteenslots/internal/menu"
	"canteenslots/internal/notifications"
	"canteenslots/internal/storage"
	"canteenslots/web"
)

type fair struct {
	cache                            dashboard.Cache
	production                       bool
	credentials                      sync.RWMutex
	codes                            auth.Codes
	recovery                         auth.Limit
	studentLogin, staffLogin, signup auth.Limit
	accounts                         *storage.Table
	booking.Store
	mu        sync.Mutex
	sessions  map[string]auth.Session
	passwords map[string][]byte
	push      *notifications.Alerts
}

func newFair(s booking.Store) *fair { return buildFair(s, nil) }
func buildFair(s booking.Store, prod *deployment.Config) *fair {
	f := &fair{Store: s, sessions: map[string]auth.Session{}, passwords: map[string][]byte{}, push: notifications.New()}
	if prod != nil {
		f.production = true
		f.codes.Send = prod.Send
	}
	for name := range auth.BuiltinUsers() {
		if prod != nil && name != "canteen" {
			continue
		}
		pass := os.Getenv("CANTEEN_" + strings.ToUpper(name) + "_PASSWORD")
		if pass == "" && prod == nil {
			pass = name + "-snow26"
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
		if err != nil {
			panic(err)
		}
		f.passwords[name] = hash
	}
	return f
}

func serveAsset(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.EscapedPath() == "/winter-fair.png" {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Length", strconv.Itoa(len(web.WinterFairPNG)))
		if r.Method == http.MethodGet {
			w.Write(web.WinterFairPNG)
		}
		return true
	}
	path := r.Method + " " + r.URL.Path
	switch path {
	case "GET /":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(web.Page)
		return true
	case "GET /app.js", "GET /sw.js":
		w.Header().Set("Content-Type", "text/javascript")
		if r.URL.Path == "/app.js" {
			w.Write(web.Script)
		} else {
			w.Write(web.Worker)
		}
		return true
	}
	return false
}

func (f *fair) routes(staff bool) http.Handler {
	shared := deployment.RenderMode()
	scope := "/"
	cookie := "student_" + f.Name
	if staff {
		if shared {
			scope = "/staff/"
		}
		cookie = "staff_" + f.Name
	}
	a := booking.Service{Repo: f.Store, Now: time.Now}
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveAsset(w, r) {
			return
		}
		path := r.Method + " " + r.URL.Path
		ck, _ := r.Cookie(cookie)
		var token string
		if ck != nil {
			token = ck.Value
		}
		f.mu.Lock()
		ss := f.sessions[token]
		if !ss.Until.After(time.Now()) {
			delete(f.sessions, token)
			ss = auth.Session{}
		}
		f.mu.Unlock()
		// Both portals share a session store. A cookie name alone cannot authorize a portal.
		if role := auth.RoleFor(ss.User); ss.User != "" && (role == "" || staff != (role == "canteen")) {
			token, ss = "", auth.Session{}
		}
		user := ss.User
		switch path {
		case "GET /api/session":
			info := map[string]any{"user": user, "role": auth.RoleFor(user), "staff": staff, "sharedOrigin": shared, "publicKey": f.push.Public, "event": f.Name, "demo": !f.production && !deployment.Managed()}
			if !staff && f.accounts != nil {
				info["registration"] = true
				info["emailCodes"] = f.codes.Send != nil
			}
			if ss.DisplayName != "" {
				info["displayName"] = ss.DisplayName
			}
			httpapi.Respond(w, 200, info)
			return
		case "POST /api/email-code", "POST /api/reset-password":
			if staff || f.accounts == nil || f.codes.Send == nil {
				httpapi.Fail(w, 403, "Access denied")
				return
			}
			if !f.recovery.Allow(w) {
				return
			}
			if path == "POST /api/email-code" {
				f.codes.Issue(w, r)
			} else {
				f.resetPassword(w, r)
			}
			return
		case "POST /api/register":
			if staff || f.accounts == nil {
				httpapi.Fail(w, 403, "Access denied")
				return
			}
			if !f.signup.Allow(w) {
				return
			}
			auth.Register(f.accounts, &f.codes, w, r)
			return
		case "POST /api/login":
			limit := &f.studentLogin
			if staff {
				limit = &f.staffLogin
			}
			if !limit.Allow(w) {
				return
			}
			var in struct{ User, Password string }
			if !httpapi.Parse(w, r, &in) {
				return
			}
			f.credentials.RLock()
			defer f.credentials.RUnlock()
			signed, err := auth.Authenticate(r.Context(), f.accounts, f.passwords, staff, in.User, in.Password)
			if err != nil {
				httpapi.Fail(w, 503, "UNAVAILABLE")
				return
			}
			if signed.User == "" {
				httpapi.Fail(w, 401, "Check your account and password")
				return
			}
			lifetime := 8 * time.Hour
			if staff {
				lifetime = time.Hour
			}
			fresh := rand.Text()
			f.mu.Lock()
			delete(f.sessions, token)
			now := time.Now()
			for id, old := range f.sessions {
				if !old.Until.After(now) {
					delete(f.sessions, id)
					f.push.Remove(id)
				}
			}
			signed.Until = now.Add(lifetime)
			f.sessions[fresh] = signed
			f.mu.Unlock()
			f.push.Remove(token)
			http.SetCookie(w, &http.Cookie{Name: cookie, Value: fresh, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: scope, MaxAge: int(lifetime.Seconds()), Secure: shared || r.TLS != nil})
			httpapi.Respond(w, 200, true)
			return
		}
		// The rendered account is a precondition only. The portal session owns the request.
		if user != "" && (r.Method == http.MethodPost || r.Method == http.MethodPatch) {
			accounts := r.Header.Values("X-Canteen-Account")
			if len(accounts) > 0 && (len(accounts) != 1 || accounts[0] != user) {
				httpapi.Fail(w, http.StatusConflict, "SESSION_CHANGED")
				return
			}
		}
		if path == "POST /api/logout" {
			f.mu.Lock()
			delete(f.sessions, token)
			f.mu.Unlock()
			f.push.Remove(token)
			http.SetCookie(w, &http.Cookie{Name: cookie, Path: scope, MaxAge: -1, HttpOnly: true, Secure: shared || r.TLS != nil, SameSite: http.SameSiteStrictMode})
			httpapi.Respond(w, 200, true)
			return
		}
		if user == "" {
			httpapi.Fail(w, 401, "Please sign in")
			return
		}
		ctx := context.WithValue(r.Context(), auth.IdentityKey{}, user)
		ctx = context.WithValue(ctx, auth.DisplayKey{}, ss.DisplayName)
		ctx = context.WithValue(ctx, dashboard.CacheKey{}, &f.cache)
		if raw := r.Header.Get("X-Canteen-Page"); raw != "" {
			page, err := strconv.Atoi(raw)
			if err != nil || page < 0 || page > 1000000 {
				httpapi.Fail(w, 400, "Invalid history page")
				return
			}
			ctx = context.WithValue(ctx, dashboard.PageKey{}, page)
			if after := r.Header.Get("X-Canteen-After"); after != "" {
				if page == 0 || !httpapi.UUID.MatchString(after) {
					httpapi.Fail(w, 400, "Invalid history cursor")
					return
				}
				ctx = context.WithValue(ctx, dashboard.AfterKey{}, after)
			}
		}
		if schedule.Calendar.Rolling {
			if err := f.LockSchedule(ctx, time.Now); err != nil {
				httpapi.Fail(w, 503, "Could not refresh pickup windows")
				return
			}
			defer schedule.Calendar.RUnlock()
		}
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/images/") {
			menu.Photo(ctx, f.Table, w, r.URL.Path)
			return
		}
		if staff && r.Method == "PATCH" && strings.HasPrefix(r.URL.Path, "/api/menu/") {
			menu.Edit(ctx, f.Table, w, r, strings.TrimPrefix(r.URL.Path, "/api/menu/"))
			return
		}
		switch path {
		case "GET /api/menu":
			menu.List(ctx, &f.cache, f.Table, w)
			return
		case "POST /api/menu":
			if staff {
				menu.Edit(ctx, f.Table, w, r, "")
				return
			}
		case "POST /api/images":
			if staff {
				menu.Upload(ctx, f.Table, w, r)
				return
			}
		case "GET /api/board":
			f.board(ctx, w)
			return
		case "GET /api/slots":
			a.List(w, r)
			return
		case "POST /api/bookings":
			if !staff {
				a.Book(w, r.WithContext(ctx))
				return
			}
		case "POST /api/pickup":
			if staff {
				f.LookupPickup(ctx, f.accounts, w, r)
				return
			}
		case "POST /api/action":
			if staff {
				f.Action(ctx, f.push.Notify, w, r)
				return
			}
		case "POST /api/alerts":
			if !staff {
				f.subscribe(w, r, token, ss)
				return
			}
		}
		httpapi.Fail(w, 403, "Access denied")
	}))
}

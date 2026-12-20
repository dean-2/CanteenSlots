package server

import (
	"canteenslots/web"
	"context"
	"crypto/rand"
	"encoding/json"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"golang.org/x/crypto/bcrypt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type identityKey struct{}
type displayKey struct{}

func owner(c context.Context) string { u, _ := c.Value(identityKey{}).(string); return u }
func bookingKey(c context.Context, id string) string {
	if u := owner(c); u != "" {
		return "BOOKING#" + u + "#" + id
	}
	return "BOOKING#" + id
}
func activeKey(c context.Context) string { return "ACTIVE#" + owner(c) + "#frostbite" }

type session struct {
	displayName string
	user        string
	until       time.Time
}
type fair struct {
	dashboard                        dashboard
	production                       bool
	credentials                      sync.RWMutex
	codes                            mailboxCodes
	recovery                         authLimit
	studentLogin, staffLogin, signup authLimit
	accounts                         *store
	store
	mu        sync.Mutex
	sessions  map[string]session
	passwords map[string][]byte
	push      *alerts
}

var roles = map[string]string{"asha": "student", "dev": "student", "canteen": "canteen"}

func newFair(s store) *fair { return buildFair(s, nil) }
func buildFair(s store, prod *deployment) *fair {
	f := &fair{store: s, sessions: map[string]session{}, passwords: map[string][]byte{}, push: newAlerts()}
	if prod != nil {
		f.production = true
		f.codes.send = prod.send
	}
	for name := range roles {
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
func fail(w http.ResponseWriter, n int, msg string) { respond(w, n, map[string]string{"error": msg}) }
func parse(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if r.Header.Get("Content-Type") != "application/json" || d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid request")
		return false
	}
	return true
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
	shared := renderMode()
	scope := "/"
	cookie := "student_" + f.table
	if staff {
		if shared {
			scope = "/staff/"
		}
		cookie = "staff_" + f.table
	}
	a := app{f.store, time.Now}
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
		if !ss.until.After(time.Now()) {
			delete(f.sessions, token)
			ss = session{}
		}
		f.mu.Unlock()
		// Both portals share a session store. A cookie name alone cannot authorize a portal.
		if role := roleFor(ss.user); ss.user != "" && (role == "" || staff != (role == "canteen")) {
			token, ss = "", session{}
		}
		user := ss.user
		switch path {
		case "GET /api/session":
			info := map[string]any{"user": user, "role": roleFor(user), "staff": staff, "sharedOrigin": shared, "publicKey": f.push.public, "event": f.table, "demo": !f.production && !managed()}
			if !staff && f.accounts != nil {
				info["registration"] = true
				info["emailCodes"] = f.codes.send != nil
			}
			if ss.displayName != "" {
				info["displayName"] = ss.displayName
			}
			respond(w, 200, info)
			return
		case "POST /api/email-code", "POST /api/reset-password":
			if staff || f.accounts == nil || f.codes.send == nil {
				fail(w, 403, "Access denied")
				return
			}
			if !f.recovery.allow(w) {
				return
			}
			if path == "POST /api/email-code" {
				f.codes.issue(w, r)
			} else {
				f.resetPassword(w, r)
			}
			return
		case "POST /api/register":
			if staff || f.accounts == nil {
				fail(w, 403, "Access denied")
				return
			}
			if !f.signup.allow(w) {
				return
			}
			f.register(w, r)
			return
		case "POST /api/login":
			limit := &f.studentLogin
			if staff {
				limit = &f.staffLogin
			}
			if !limit.allow(w) {
				return
			}
			var in struct{ User, Password string }
			if !parse(w, r, &in) {
				return
			}
			f.credentials.RLock()
			defer f.credentials.RUnlock()
			signed, err := f.authenticate(r.Context(), staff, in.User, in.Password)
			if err != nil {
				fail(w, 503, "UNAVAILABLE")
				return
			}
			if signed.user == "" {
				fail(w, 401, "Check your account and password")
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
				if !old.until.After(now) {
					delete(f.sessions, id)
					f.push.remove(id)
				}
			}
			signed.until = now.Add(lifetime)
			f.sessions[fresh] = signed
			f.mu.Unlock()
			f.push.remove(token)
			http.SetCookie(w, &http.Cookie{Name: cookie, Value: fresh, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: scope, MaxAge: int(lifetime.Seconds()), Secure: shared || r.TLS != nil})
			respond(w, 200, true)
			return
		}
		// The rendered account is a precondition only. The portal session owns the request.
		if user != "" && (r.Method == http.MethodPost || r.Method == http.MethodPatch) {
			accounts := r.Header.Values("X-Canteen-Account")
			if len(accounts) > 0 && (len(accounts) != 1 || accounts[0] != user) {
				fail(w, http.StatusConflict, "SESSION_CHANGED")
				return
			}
		}
		if path == "POST /api/logout" {
			f.mu.Lock()
			delete(f.sessions, token)
			f.mu.Unlock()
			f.push.remove(token)
			http.SetCookie(w, &http.Cookie{Name: cookie, Path: scope, MaxAge: -1, HttpOnly: true, Secure: shared || r.TLS != nil, SameSite: http.SameSiteStrictMode})
			respond(w, 200, true)
			return
		}
		if user == "" {
			fail(w, 401, "Please sign in")
			return
		}
		ctx := context.WithValue(r.Context(), identityKey{}, user)
		ctx = context.WithValue(ctx, displayKey{}, ss.displayName)
		ctx = context.WithValue(ctx, dashboardKey{}, &f.dashboard)
		if raw := r.Header.Get("X-Canteen-Page"); raw != "" {
			page, err := strconv.Atoi(raw)
			if err != nil || page < 0 || page > 1000000 {
				fail(w, 400, "Invalid history page")
				return
			}
			ctx = context.WithValue(ctx, pageKey{}, page)
			if after := r.Header.Get("X-Canteen-After"); after != "" {
				if page == 0 || !uuid.MatchString(after) {
					fail(w, 400, "Invalid history cursor")
					return
				}
				ctx = context.WithValue(ctx, afterKey{}, after)
			}
		}
		if calendar.rolling {
			if err := f.lockSchedule(ctx, time.Now); err != nil {
				fail(w, 503, "Could not refresh pickup windows")
				return
			}
			defer calendar.RUnlock()
		}
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/images/") {
			f.photo(ctx, w, r.URL.Path)
			return
		}
		if staff && r.Method == "PATCH" && strings.HasPrefix(r.URL.Path, "/api/menu/") {
			f.editMenu(ctx, w, r, strings.TrimPrefix(r.URL.Path, "/api/menu/"))
			return
		}
		switch path {
		case "GET /api/menu":
			f.menu(ctx, w)
			return
		case "POST /api/menu":
			if staff {
				f.editMenu(ctx, w, r, "")
				return
			}
		case "POST /api/images":
			if staff {
				f.upload(ctx, w, r)
				return
			}
		case "GET /api/board":
			f.board(ctx, w)
			return
		case "GET /api/slots":
			a.list(w, r)
			return
		case "POST /api/bookings":
			if !staff {
				a.book(w, r.WithContext(ctx))
				return
			}
		case "POST /api/pickup":
			if staff {
				f.lookupPickup(ctx, w, r)
				return
			}
		case "POST /api/action":
			if staff {
				f.action(ctx, w, r)
				return
			}
		case "POST /api/alerts":
			if !staff {
				f.subscribe(w, r, token, ss)
				return
			}
		}
		fail(w, 403, "Access denied")
	}))
}

type windowView struct {
	slot
	Capacity, Revision, Delay int64
	Paused                    bool
}
type orderView struct {
	snapshot
	ID, Student, Slot, State, Code string
	Created, Revision              int64
}
type entry struct {
	Actor, Action, Target, Change string
	At                            int64
}

func rev(row item) int64 { return max(0, integer(row, "revision")) }
func (f store) scan(ctx context.Context) ([]item, error) {
	var rows []item
	pages := dynamodb.NewScanPaginator(f.db, &dynamodb.ScanInput{TableName: &f.table, ConsistentRead: aws.Bool(true), FilterExpression: aws.String("NOT begins_with(pk, :image)"), ExpressionAttributeValues: item{":image": str("IMAGE#")}})
	for pages.HasMorePages() {
		p, e := pages.NextPage(ctx)
		if e != nil {
			return nil, e
		}
		rows = append(rows, p.Items...)
	}
	return rows, nil
}
func (f *fair) board(ctx context.Context, w http.ResponseWriter) {
	rows, more, e := f.dashboardRows(ctx, false)
	if e != nil {
		fail(w, 503, "Could not refresh. Try again.")
		return
	}
	user := owner(ctx)
	role := roleFor(user)
	slots := []windowView{}
	orders := []orderView{}
	events := []entry{}
	for _, row := range rows {
		pk := value(row, "pk")
		switch {
		case strings.HasPrefix(pk, "SLOT#"):
			s, ok := decodeSlot(row, value(row, "slotId"), time.Now().Unix())
			if !ok {
				fail(w, 503, "Invalid window")
				return
			}
			slots = append(slots, windowView{s, integer(row, "capacity"), rev(row), max(0, integer(row, "delay")), !row["open"].(*types.AttributeValueMemberBOOL).Value})
		case strings.HasPrefix(pk, "BOOKING#"):
			u := value(row, "owner")
			if u == "" || role != "canteen" && u != user {
				continue
			}
			code := ""
			if role == "student" && u == user {
				code = value(row, "pickupCode")
			}
			orders = append(orders, orderView{bookedItem(row), value(row, "requestId"), u, value(row, "slotId"), value(row, "state"), code, integer(row, "createdAt"), rev(row)})
		case role == "canteen" && strings.HasPrefix(pk, "AUDIT#"):
			events = append(events, entry{value(row, "actor"), value(row, "action"), value(row, "target"), value(row, "change"), integer(row, "at")})
		}
	}
	visible := map[string]bool{}
	for _, id := range windows {
		visible[id] = true
	}
	for _, o := range orders {
		if role != "canteen" || !finished(o.State) {
			visible[o.Slot] = true
		}
	}
	filtered := slots[:0]
	for _, s := range slots {
		if visible[s.ID] {
			filtered = append(filtered, s)
		}
	}
	// dashboardRows puts the history slice before active orders and slots.
	next := ""
	if more {
		next = historyID(rows[pageSize-1])
	}
	respond(w, 200, map[string]any{"next": next, "more": more, "now": time.Now().Unix(), "upcoming": windows, "serviceDate": serviceDate(), "rolling": calendar.rolling, "slots": filtered, "orders": orders, "events": events, "user": user})
}

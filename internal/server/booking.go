package server

import (
	"canteenslots/web"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type repository interface {
	read(context.Context, string) (item, error)
	commit(context.Context, request, string, int64) error
}
type app struct {
	repo repository
	now  func() time.Time
}
type snapshot struct {
	ItemID, ItemName, DietaryLabel string
	PricePaise, ItemVersion        int64
}

func bookedItem(row item) snapshot {
	if value(row, "itemId") == "" {
		return snapshot{noodles, "Masala Noodles", "Veg", 0, 1}
	}
	return snapshot{value(row, "itemId"), value(row, "itemName"), value(row, "dietaryLabel"), integer(row, "pricePaise"), integer(row, "itemVersion")}
}
func itemConflict(d dish, r request) string {
	if d.Archived || !d.Manual {
		return "ITEM_UNAVAILABLE"
	}
	if d.Version != r.ItemVersion {
		return "ITEM_CHANGED"
	}
	if d.Remaining == 0 {
		return "ITEM_SOLD_OUT"
	}
	return ""
}

type request struct {
	ItemID      string `json:"itemId,omitempty"`
	ItemVersion int64  `json:"itemVersion,omitempty"`
	selected    details
	RequestID   string `json:"requestId"`
	SlotID      string `json:"slotId"`
}
type result struct {
	request
	Status string `json:"status"`
	Code   string `json:"pickupCode,omitempty"`
}
type slot struct {
	ID        string `json:"slotId"`
	Start     int64  `json:"startsAt"`
	End       int64  `json:"endsAt"`
	Remaining int64  `json:"remaining"`
	Open      bool   `json:"open"`
}

func decodeSlot(row item, id string, now int64) (slot, bool) {
	active, ok := row["open"].(*types.AttributeValueMemberBOOL)
	start, end, left := integer(row, "startsAt"), integer(row, "endsAt"), integer(row, "remaining")
	if !ok || value(row, "pk") != "SLOT#"+id || value(row, "slotId") != id || start <= 0 || end <= start || left < 0 || left > integer(row, "capacity") {
		return slot{}, false
	}
	return slot{id, start, end, left, active.Value && start > now}, true
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if status == 503 {
		w.Header().Set("Retry-After", "2")
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (a app) list(w http.ResponseWriter, r *http.Request) {
	slots := []slot{}
	for _, id := range windows {
		row, err := a.repo.read(r.Context(), "SLOT#"+id)
		window, ok := decodeSlot(row, id, a.now().Unix())
		if err != nil || !ok {
			respond(w, 503, map[string]string{"status": "UNAVAILABLE"})
			return
		}
		slots = append(slots, window)
	}
	respond(w, 200, map[string]any{"stall": "Frostbite Kitchen", "item": "Hot masala noodles", "quantity": 1, "slots": slots})
}

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
var slotID = regexp.MustCompile("^[0-9]{8}-[0-9]{4}$")

func (a app) book(w http.ResponseWriter, h *http.Request) {
	var r request
	d := json.NewDecoder(http.MaxBytesReader(w, h.Body, 2048))
	d.DisallowUnknownFields()
	media, _, _ := mime.ParseMediaType(h.Header.Get("Content-Type"))
	if media != "application/json" || d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF {
		respond(w, 400, result{Status: "INVALID_REQUEST"})
		return
	}
	r.RequestID = strings.ToLower(r.RequestID)
	r.SlotID = strings.TrimSpace(r.SlotID)
	if !uuid.MatchString(r.RequestID) || !slotID.MatchString(r.SlotID) {
		respond(w, 400, result{Status: "INVALID_REQUEST"})
		return
	}
	status, body := a.reserve(h.Context(), r)
	respond(w, status, body)
}

func (a app) reserve(ctx context.Context, r request) (int, result) {
	return a.reserveWithCodes(ctx, r, func() string { return rand.Text()[:8] })
}

func (a app) reserveWithCodes(ctx context.Context, r request, nextCode func() string) (int, result) {
	if owner(ctx) != "" {
		if r.ItemID == "" && r.ItemVersion == 0 {
			r.ItemID, r.ItemVersion = noodles, 1
		}
		if !menuID.MatchString(r.ItemID) || r.ItemVersion < 1 {
			return 400, result{Status: "INVALID_REQUEST"}
		}
	}
	retry := result{r, "RETRY_SAME_REQUEST", ""}
	resolve := func(ctx context.Context) (int, result) {
		row, err := a.repo.read(ctx, bookingKey(ctx, r.RequestID))
		if err != nil {
			return 503, retry
		}
		if row == nil {
			return 0, result{}
		}
		if value(row, "requestId") != r.RequestID || value(row, "pickupCode") == "" || value(row, "slotId") == "" {
			return 503, retry
		}
		snap := bookedItem(row)
		if value(row, "slotId") != r.SlotID || owner(ctx) != "" && snap.ItemID != r.ItemID {
			return 409, result{r, "REQUEST_ID_CONFLICT", ""}
		}
		if owner(ctx) != "" {
			r.ItemVersion = snap.ItemVersion
		}
		return 200, result{r, "REPLAYED", value(row, "pickupCode")}
	}
	if status, res := resolve(ctx); status != 0 {
		return status, res
	}
	if calendar.rolling && !slices.Contains(windows, r.SlotID) {
		return 409, result{r, "SLOT_CLOSED", ""}
	}
	row, err := a.repo.read(ctx, "SLOT#"+r.SlotID)
	if err != nil {
		return 503, retry
	}
	if row == nil {
		return 404, result{r, "SLOT_NOT_FOUND", ""}
	}
	now := a.now().Unix()
	window, ok := decodeSlot(row, r.SlotID, now)
	if !ok {
		return 503, retry
	}
	if !window.Open {
		if status, res := resolve(ctx); status != 0 {
			return status, res
		}
		return 409, result{r, "SLOT_CLOSED", ""}
	}
	if owner(ctx) != "" {
		row, err := a.repo.read(ctx, menuKey(r.ItemID))
		if err != nil {
			return 503, retry
		}
		d, ok := readDish(row)
		if !ok && row != nil {
			return 503, retry
		}
		reason := "ITEM_UNAVAILABLE"
		if ok && strings.HasPrefix(r.SlotID, serviceDate()+"-") {
			reason = itemConflict(d, r)
		}
		if reason != "" {
			if status, res := resolve(ctx); status != 0 {
				return status, res
			}
			return 409, result{r, reason, ""}
		}
		r.selected = d.details
	}

	// Re-sample after all reads and on every collision. Bound the SDK call
	// by the remaining window, then resolve ambiguous outcomes independently.
	for attempt := 1; ; attempt++ {
		code := nextCode()
		sampled := a.now()
		now = sampled.Unix()
		remaining := time.Unix(window.Start, 0).Sub(sampled)
		if remaining <= 0 {
			if status, res := resolve(ctx); status != 0 {
				return status, res
			}
			return 409, result{r, "SLOT_CLOSED", ""}
		}
		commitCtx, stop := context.WithTimeout(ctx, remaining)
		err = a.repo.commit(commitCtx, r, code, now)
		stop()
		if err == nil {
			return 201, result{r, "BOOKED", code}
		}
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		status, res := resolve(recovery)
		if status != 0 {
			cancel()
			return status, res
		}
		if owner(ctx) != "" && codeCollision(err) {
			cancel()
			if attempt >= maxCodeAttempts || ctx.Err() != nil {
				return 503, retry
			}
			continue
		}
		defer cancel()
		var canceled *types.TransactionCanceledException
		count := 2
		if owner(ctx) != "" {
			count = 5
			active, e := a.repo.read(recovery, activeKey(ctx))
			if e != nil {
				return 503, retry
			}
			if active != nil {
				if value(active, "requestId") == r.RequestID {
					return 503, retry
				}
				return 409, result{r, "ACTIVE_ORDER", ""}
			}
		}
		if errors.As(err, &canceled) && len(canceled.CancellationReasons) == count {
			reasons := canceled.CancellationReasons
			if aws.ToString(reasons[1].Code) != "None" || count == 5 && aws.ToString(reasons[2].Code) != "None" {
				return 503, retry
			}
			if aws.ToString(reasons[0].Code) == "ConditionalCheckFailed" {
				failed, valid := decodeSlot(reasons[0].Item, r.SlotID, now)
				if valid && !failed.Open {
					return 409, result{r, "SLOT_CLOSED", ""}
				}
				if valid && failed.Remaining == 0 {
					return 409, result{r, "SLOT_FULL", ""}
				}
			}
			if count == 5 && aws.ToString(reasons[3].Code) == "ConditionalCheckFailed" {
				if d, ok := readDish(reasons[3].Item); ok {
					if reason := itemConflict(d, r); reason != "" {
						return 409, result{r, reason, ""}
					}
				}
			}
		}
		return 503, retry
	}
}

func (a app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(web.Page)
	})
	mux.HandleFunc("GET /api/slots", a.list)
	mux.HandleFunc("POST /api/bookings", a.book)
	return http.NewCrossOriginProtection().Handler(mux)
}

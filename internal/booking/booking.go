package booking

import (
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

	"canteenslots/internal/auth"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/httpapi"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
	"canteenslots/web"
)

type Repository interface {
	Read(context.Context, string) (storage.Item, error)
	Commit(context.Context, Request, string, int64) error
}

type Service struct {
	Repo Repository
	Now  func() time.Time
}

func itemConflict(d inventory.Dish, r Request) string {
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

type Request struct {
	ItemID      string `json:"itemId,omitempty"`
	ItemVersion int64  `json:"itemVersion,omitempty"`
	selected    inventory.Details
	RequestID   string `json:"requestId"`
	SlotID      string `json:"slotId"`
}

type Result struct {
	Request
	Status string `json:"status"`
	Code   string `json:"pickupCode,omitempty"`
}

type Slot struct {
	ID        string `json:"slotId"`
	Start     int64  `json:"startsAt"`
	End       int64  `json:"endsAt"`
	Remaining int64  `json:"remaining"`
	Open      bool   `json:"open"`
}

func DecodeSlot(row storage.Item, id string, now int64) (Slot, bool) {
	active, ok := row["open"].(*types.AttributeValueMemberBOOL)
	start, end, left := storage.Integer(row, "startsAt"), storage.Integer(row, "endsAt"), storage.Integer(row, "remaining")
	if !ok || storage.Value(row, "pk") != "SLOT#"+id || storage.Value(row, "slotId") != id || start <= 0 || end <= start || left < 0 || left > storage.Integer(row, "capacity") {
		return Slot{}, false
	}
	return Slot{id, start, end, left, active.Value && start > now}, true
}

func (a Service) List(w http.ResponseWriter, r *http.Request) {
	slots := []Slot{}
	for _, id := range schedule.Calendar.Windows {
		row, err := a.Repo.Read(r.Context(), "SLOT#"+id)
		window, ok := DecodeSlot(row, id, a.Now().Unix())
		if err != nil || !ok {
			httpapi.Respond(w, 503, map[string]string{"status": "UNAVAILABLE"})
			return
		}
		slots = append(slots, window)
	}
	httpapi.Respond(w, 200, map[string]any{"stall": "Frostbite Kitchen", "item": "Hot masala noodles", "quantity": 1, "slots": slots})
}

var slotID = regexp.MustCompile("^[0-9]{8}-[0-9]{4}$")

func (a Service) Book(w http.ResponseWriter, h *http.Request) {
	var r Request
	d := json.NewDecoder(http.MaxBytesReader(w, h.Body, 2048))
	d.DisallowUnknownFields()
	media, _, _ := mime.ParseMediaType(h.Header.Get("Content-Type"))
	if media != "application/json" || d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF {
		httpapi.Respond(w, 400, Result{Status: "INVALID_REQUEST"})
		return
	}
	r.RequestID = strings.ToLower(r.RequestID)
	r.SlotID = strings.TrimSpace(r.SlotID)
	if !httpapi.UUID.MatchString(r.RequestID) || !slotID.MatchString(r.SlotID) {
		httpapi.Respond(w, 400, Result{Status: "INVALID_REQUEST"})
		return
	}
	status, body := a.Reserve(h.Context(), r)
	httpapi.Respond(w, status, body)
}

func (a Service) Reserve(ctx context.Context, r Request) (int, Result) {
	return a.ReserveWithCodes(ctx, r, func() string { return rand.Text()[:8] })
}

func (a Service) ReserveWithCodes(ctx context.Context, r Request, nextCode func() string) (int, Result) {
	if auth.Owner(ctx) != "" {
		if r.ItemID == "" && r.ItemVersion == 0 {
			r.ItemID, r.ItemVersion = inventory.Noodles, 1
		}
		if !inventory.ID.MatchString(r.ItemID) || r.ItemVersion < 1 {
			return 400, Result{Status: "INVALID_REQUEST"}
		}
	}
	retry := Result{r, "RETRY_SAME_REQUEST", ""}
	resolve := func(ctx context.Context) (int, Result) {
		row, err := a.Repo.Read(ctx, BookingKey(ctx, r.RequestID))
		if err != nil {
			return 503, retry
		}
		if row == nil {
			return 0, Result{}
		}
		if storage.Value(row, "requestId") != r.RequestID || storage.Value(row, "pickupCode") == "" || storage.Value(row, "slotId") == "" {
			return 503, retry
		}
		snap := inventory.BookedItem(row)
		if storage.Value(row, "slotId") != r.SlotID || auth.Owner(ctx) != "" && snap.ItemID != r.ItemID {
			return 409, Result{r, "REQUEST_ID_CONFLICT", ""}
		}
		if auth.Owner(ctx) != "" {
			r.ItemVersion = snap.ItemVersion
		}
		return 200, Result{r, "REPLAYED", storage.Value(row, "pickupCode")}
	}
	if status, res := resolve(ctx); status != 0 {
		return status, res
	}
	if schedule.Calendar.Rolling && !slices.Contains(schedule.Calendar.Windows, r.SlotID) {
		return 409, Result{r, "SLOT_CLOSED", ""}
	}
	row, err := a.Repo.Read(ctx, "SLOT#"+r.SlotID)
	if err != nil {
		return 503, retry
	}
	if row == nil {
		return 404, Result{r, "SLOT_NOT_FOUND", ""}
	}
	now := a.Now().Unix()
	window, ok := DecodeSlot(row, r.SlotID, now)
	if !ok {
		return 503, retry
	}
	if !window.Open {
		if status, res := resolve(ctx); status != 0 {
			return status, res
		}
		return 409, Result{r, "SLOT_CLOSED", ""}
	}
	if auth.Owner(ctx) != "" {
		row, err := a.Repo.Read(ctx, inventory.Key(r.ItemID))
		if err != nil {
			return 503, retry
		}
		d, ok := inventory.Decode(row)
		if !ok && row != nil {
			return 503, retry
		}
		reason := "ITEM_UNAVAILABLE"
		if ok && strings.HasPrefix(r.SlotID, schedule.ServiceDate()+"-") {
			reason = itemConflict(d, r)
		}
		if reason != "" {
			if status, res := resolve(ctx); status != 0 {
				return status, res
			}
			return 409, Result{r, reason, ""}
		}
		r.selected = d.Details
	}

	// Re-sample after all reads and on every collision. Bound the SDK call
	// by the remaining window, then resolve ambiguous outcomes independently.
	for attempt := 1; ; attempt++ {
		code := nextCode()
		sampled := a.Now()
		now = sampled.Unix()
		remaining := time.Unix(window.Start, 0).Sub(sampled)
		if remaining <= 0 {
			if status, res := resolve(ctx); status != 0 {
				return status, res
			}
			return 409, Result{r, "SLOT_CLOSED", ""}
		}
		commitCtx, stop := context.WithTimeout(ctx, remaining)
		err = a.Repo.Commit(commitCtx, r, code, now)
		stop()
		if err == nil {
			return 201, Result{r, "BOOKED", code}
		}
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		status, res := resolve(recovery)
		if status != 0 {
			cancel()
			return status, res
		}
		if auth.Owner(ctx) != "" && codeCollision(err) {
			cancel()
			if attempt >= MaxCodeAttempts || ctx.Err() != nil {
				return 503, retry
			}
			continue
		}
		defer cancel()
		var canceled *types.TransactionCanceledException
		count := 2
		if auth.Owner(ctx) != "" {
			count = 5
			active, e := a.Repo.Read(recovery, ActiveKey(ctx))
			if e != nil {
				return 503, retry
			}
			if active != nil {
				if storage.Value(active, "requestId") == r.RequestID {
					return 503, retry
				}
				return 409, Result{r, "ACTIVE_ORDER", ""}
			}
		}
		if errors.As(err, &canceled) && len(canceled.CancellationReasons) == count {
			reasons := canceled.CancellationReasons
			if aws.ToString(reasons[1].Code) != "None" || count == 5 && aws.ToString(reasons[2].Code) != "None" {
				return 503, retry
			}
			if aws.ToString(reasons[0].Code) == "ConditionalCheckFailed" {
				failed, valid := DecodeSlot(reasons[0].Item, r.SlotID, now)
				if valid && !failed.Open {
					return 409, Result{r, "SLOT_CLOSED", ""}
				}
				if valid && failed.Remaining == 0 {
					return 409, Result{r, "SLOT_FULL", ""}
				}
			}
			if count == 5 && aws.ToString(reasons[3].Code) == "ConditionalCheckFailed" {
				if d, ok := inventory.Decode(reasons[3].Item); ok {
					if reason := itemConflict(d, r); reason != "" {
						return 409, Result{r, reason, ""}
					}
				}
			}
		}
		return 503, retry
	}
}

func (a Service) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(web.Page)
	})
	mux.HandleFunc("GET /api/slots", a.List)
	mux.HandleFunc("POST /api/bookings", a.Book)
	return http.NewCrossOriginProtection().Handler(mux)
}

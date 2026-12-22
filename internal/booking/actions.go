package booking

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/dashboard"
	"canteenslots/internal/httpapi"
	"canteenslots/internal/storage"
)

type Change struct {
	ID, Action, Target, Student, Code string
	Revision, Amount, Remaining       int64
}

var operatorActions = map[string]bool{"pause": true, "resume": true, "capacity": true, "delay": true, "ready": true, "collect": true, "missed": true}

func OperatorActions() iter.Seq[string] { return maps.Keys(operatorActions) }

func matchesCode(row storage.Item, submitted string) bool {
	expected := storage.Value(row, "pickupCode")
	return expected != "" && strings.ToUpper(strings.TrimSpace(submitted)) == expected
}

func (f Store) Action(ctx context.Context, notify func(storage.Table, Change), w http.ResponseWriter, r *http.Request) {
	var c Change
	if !httpapi.Parse(w, r, &c) {
		return
	}
	user := auth.Owner(ctx)
	if auth.RoleFor(user) != "canteen" || !operatorActions[c.Action] {
		httpapi.Fail(w, 403, "Role cannot perform this action")
		return
	}
	isOrder := c.Action == "ready" || c.Action == "collect" || c.Action == "missed"
	if !httpapi.UUID.MatchString(c.ID) || c.Revision < 0 || isOrder && (!httpapi.UUID.MatchString(c.Target) || auth.RoleFor(c.Student) != "student") || !isOrder && !slotID.MatchString(c.Target) {
		httpapi.Fail(w, 400, "Invalid action")
		return
	}
	pk := "SLOT#" + c.Target
	if isOrder {
		pk = "BOOKING#" + c.Student + "#" + c.Target
	}
	audit := storage.Key("AUDIT#" + user + "#" + c.ID)
	fingerprint := fmt.Sprintf("%s/%s/%d/%d/%d", c.Action, pk, c.Revision, c.Amount, c.Remaining)
	replay := func() bool {
		row, e := f.Read(ctx, storage.Value(audit, "pk"))
		if e != nil {
			httpapi.Fail(w, 503, "Retry this action")
			return true
		}
		if row == nil {
			return false
		}
		if storage.Value(row, "fingerprint") != fingerprint {
			httpapi.Fail(w, 409, "Action ID already used")
			return true
		}
		// Verify retries against the retained booking without putting codes in audits.
		if c.Action == "collect" {
			booking, err := f.Read(ctx, pk)
			if err != nil || booking == nil {
				httpapi.Fail(w, 503, "Retry this action")
				return true
			}
			if !matchesCode(booking, c.Code) {
				httpapi.Fail(w, 409, "Action ID already used")
				return true
			}
		}
		httpapi.Respond(w, 200, true)
		return true
	}
	if replay() {
		return
	}
	row, e := f.Read(ctx, pk)
	if e != nil {
		httpapi.Fail(w, 503, "Try again")
		return
	}
	if row == nil {
		httpapi.Fail(w, 404, "Record not found")
		return
	}
	if storage.Revision(row) != c.Revision {
		if !replay() {
			httpapi.Fail(w, 409, "Already changed. Review the latest status.")
		}
		return
	}
	condition := "revision = :rev"
	params := storage.Item{":rev": storage.Number(c.Revision)}
	if row["revision"] == nil {
		condition = "attribute_not_exists(revision)"
		delete(params, ":rev")
	}
	writes := []types.TransactWriteItem{}
	var detail string
	if !isOrder {
		if schedule.Calendar.Rolling && c.Action == "delay" && time.Now().Unix() >= storage.Integer(row, "endsAt")+60*max(0, storage.Integer(row, "delay")) {
			httpapi.Fail(w, 409, "The pickup window has ended.")
			return
		}
		if schedule.Calendar.Rolling && c.Action != "delay" && storage.Integer(row, "startsAt") <= time.Now().Unix() {
			httpapi.Fail(w, 409, "Bookings have closed for this window.")
			return
		}
		left, cap := storage.Integer(row, "remaining"), storage.Integer(row, "capacity")
		if c.Remaining != left {
			httpapi.Fail(w, 409, "Booking count changed. Refresh and retry.")
			return
		}
		condition += " AND #left = :left"
		params[":left"] = storage.Number(left)
		switch c.Action {
		case "pause", "resume":
			open := c.Action == "resume"
			if row["open"].(*types.AttributeValueMemberBOOL).Value == open {
				httpapi.Fail(w, 409, "Already set")
				return
			}
			row["open"] = &types.AttributeValueMemberBOOL{Value: open}
			detail = fmt.Sprintf("Open %t → %t", !open, open)
		case "capacity":
			if c.Amount < cap-left || c.Amount > 999 {
				httpapi.Fail(w, 400, "Capacity must cover all accepted orders and be at most 999")
				return
			}
			row["capacity"] = storage.Number(c.Amount)
			row["remaining"] = storage.Number(c.Amount - cap + left)
			detail = fmt.Sprintf("%d → %d servings", cap, c.Amount)
		case "delay":
			start := time.Unix(storage.Integer(row, "startsAt"), 0).In(schedule.IST)
			limit := min(180, 20*60-start.Hour()*60-start.Minute())
			if schedule.Calendar.Rolling && c.Amount > int64(limit) {
				httpapi.Fail(w, 400, "Pickup cannot be delayed past 8 PM IST.")
				return
			}
			if c.Amount < 0 || c.Amount > 180 {
				httpapi.Fail(w, 400, "Use 0–180 minutes")
				return
			}
			detail = fmt.Sprintf("%d → %d min", max(0, storage.Integer(row, "delay")), c.Amount)
			row["delay"] = storage.Number(c.Amount)
		}
	} else {
		prev, next := "Reserved", "Ready"
		if c.Action == "missed" {
			prev, next = storage.Value(row, "state"), "Missed"
			if prev != "Reserved" && prev != "Ready" {
				httpapi.Fail(w, 409, "Order is already closed.")
				return
			}
			slotKey := storage.Key("SLOT#" + storage.Value(row, "slotId"))
			slot, err := f.Read(ctx, storage.Value(slotKey, "pk"))
			if err != nil || slot == nil {
				httpapi.Fail(w, 503, "Could not check pickup time.")
				return
			}
			if time.Now().Unix() < storage.Integer(slot, "endsAt")+60*max(0, storage.Integer(slot, "delay")) {
				httpapi.Fail(w, 409, "The pickup window has not ended.")
				return
			}
			// A delay racing this decision must not close a still-valid ticket.
			check := &types.ConditionCheck{TableName: &f.Name, Key: slotKey, ConditionExpression: aws.String("attribute_not_exists(revision)")}
			if slot["revision"] != nil {
				check.ConditionExpression = aws.String("revision = :v")
				check.ExpressionAttributeValues = storage.Item{":v": storage.Number(storage.Revision(slot))}
			}
			writes = append(writes, types.TransactWriteItem{ConditionCheck: check})
		}
		if c.Action == "collect" {
			prev, next = "Ready", "Collected"
			if !matchesCode(row, c.Code) {
				httpapi.Fail(w, 400, "Pickup code does not match")
				return
			}
		}
		if c.Action == "collect" || c.Action == "missed" {
			writes = append(writes, types.TransactWriteItem{Delete: &types.Delete{TableName: &f.Name, Key: storage.Key("ACTIVE#" + c.Student + "#frostbite"), ConditionExpression: aws.String("requestId = :id"), ExpressionAttributeValues: storage.Item{":id": storage.String(c.Target)}}})
		}
		if storage.Value(row, "state") != prev {
			httpapi.Fail(w, 409, "Order must be "+prev)
			return
		}
		row["state"] = storage.String(next)
		detail = prev + " → " + next
	}
	row["revision"] = storage.Number(c.Revision + 1)
	update := &types.Put{TableName: &f.Name, Item: row, ConditionExpression: &condition, ExpressionAttributeValues: params}
	if !isOrder {
		update.ExpressionAttributeNames = map[string]string{"#left": "remaining"}
	}
	audit["actor"] = storage.String(user)
	audit["action"] = storage.String(c.Action)
	audit["target"] = storage.String(pk)
	audit["change"] = storage.String(detail)
	audit["fingerprint"] = storage.String(fingerprint)
	audit["at"] = storage.Number(time.Now().UnixMilli())
	writes = append(writes, types.TransactWriteItem{Put: update}, types.TransactWriteItem{Put: &types.Put{TableName: &f.Name, Item: audit, ConditionExpression: aws.String("attribute_not_exists(pk)")}})
	_, e = f.DB.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	dashboard.Changed(ctx, pk, storage.Value(audit, "pk"))
	if e != nil {
		if replay() {
			return
		}
		current, err := f.Read(ctx, pk)
		if err == nil && (storage.Revision(current) != c.Revision || !isOrder && storage.Integer(current, "remaining") != c.Remaining) {
			httpapi.Fail(w, 409, "Record changed. Refresh and retry.")
			return
		}
		httpapi.Fail(w, 503, "Could not confirm. Retry this action.")
		return
	}
	if c.Action == "ready" || c.Action == "delay" {
		go notify(f.Table, c)
	}
	httpapi.Respond(w, 200, true)
}

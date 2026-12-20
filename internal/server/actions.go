package server

import (
	"context"
	"fmt"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"net/http"
	"strings"
	"time"
)

type change struct {
	ID, Action, Target, Student, Code string
	Revision, Amount, Remaining       int64
}

var operatorActions = map[string]bool{"pause": true, "resume": true, "capacity": true, "delay": true, "ready": true, "collect": true, "missed": true}

func matchesCode(row item, submitted string) bool {
	expected := value(row, "pickupCode")
	return expected != "" && strings.ToUpper(strings.TrimSpace(submitted)) == expected
}

func (f *fair) action(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	var c change
	if !parse(w, r, &c) {
		return
	}
	user := owner(ctx)
	if roles[user] != "canteen" || !operatorActions[c.Action] {
		fail(w, 403, "Role cannot perform this action")
		return
	}
	isOrder := c.Action == "ready" || c.Action == "collect" || c.Action == "missed"
	if !uuid.MatchString(c.ID) || c.Revision < 0 || isOrder && (!uuid.MatchString(c.Target) || roleFor(c.Student) != "student") || !isOrder && !slotID.MatchString(c.Target) {
		fail(w, 400, "Invalid action")
		return
	}
	pk := "SLOT#" + c.Target
	if isOrder {
		pk = "BOOKING#" + c.Student + "#" + c.Target
	}
	audit := key("AUDIT#" + user + "#" + c.ID)
	fingerprint := fmt.Sprintf("%s/%s/%d/%d/%d", c.Action, pk, c.Revision, c.Amount, c.Remaining)
	replay := func() bool {
		row, e := f.read(ctx, value(audit, "pk"))
		if e != nil {
			fail(w, 503, "Retry this action")
			return true
		}
		if row == nil {
			return false
		}
		if value(row, "fingerprint") != fingerprint {
			fail(w, 409, "Action ID already used")
			return true
		}
		// Verify retries against the retained booking without putting codes in audits.
		if c.Action == "collect" {
			booking, err := f.read(ctx, pk)
			if err != nil || booking == nil {
				fail(w, 503, "Retry this action")
				return true
			}
			if !matchesCode(booking, c.Code) {
				fail(w, 409, "Action ID already used")
				return true
			}
		}
		respond(w, 200, true)
		return true
	}
	if replay() {
		return
	}
	row, e := f.read(ctx, pk)
	if e != nil {
		fail(w, 503, "Try again")
		return
	}
	if row == nil {
		fail(w, 404, "Record not found")
		return
	}
	if rev(row) != c.Revision {
		if !replay() {
			fail(w, 409, "Already changed. Review the latest status.")
		}
		return
	}
	condition := "revision = :rev"
	params := item{":rev": number(c.Revision)}
	if row["revision"] == nil {
		condition = "attribute_not_exists(revision)"
		delete(params, ":rev")
	}
	writes := []types.TransactWriteItem{}
	var detail string
	if !isOrder {
		if calendar.rolling && c.Action == "delay" && time.Now().Unix() >= integer(row, "endsAt")+60*max(0, integer(row, "delay")) {
			fail(w, 409, "The pickup window has ended.")
			return
		}
		if calendar.rolling && c.Action != "delay" && integer(row, "startsAt") <= time.Now().Unix() {
			fail(w, 409, "Bookings have closed for this window.")
			return
		}
		left, cap := integer(row, "remaining"), integer(row, "capacity")
		if c.Remaining != left {
			fail(w, 409, "Booking count changed. Refresh and retry.")
			return
		}
		condition += " AND #left = :left"
		params[":left"] = number(left)
		switch c.Action {
		case "pause", "resume":
			open := c.Action == "resume"
			if row["open"].(*types.AttributeValueMemberBOOL).Value == open {
				fail(w, 409, "Already set")
				return
			}
			row["open"] = &types.AttributeValueMemberBOOL{Value: open}
			detail = fmt.Sprintf("Open %t → %t", !open, open)
		case "capacity":
			if c.Amount < cap-left || c.Amount > 999 {
				fail(w, 400, "Capacity must cover all accepted orders and be at most 999")
				return
			}
			row["capacity"] = number(c.Amount)
			row["remaining"] = number(c.Amount - cap + left)
			detail = fmt.Sprintf("%d → %d servings", cap, c.Amount)
		case "delay":
			start := time.Unix(integer(row, "startsAt"), 0).In(ist)
			limit := min(180, 20*60-start.Hour()*60-start.Minute())
			if calendar.rolling && c.Amount > int64(limit) {
				fail(w, 400, "Pickup cannot be delayed past 8 PM IST.")
				return
			}
			if c.Amount < 0 || c.Amount > 180 {
				fail(w, 400, "Use 0–180 minutes")
				return
			}
			detail = fmt.Sprintf("%d → %d min", max(0, integer(row, "delay")), c.Amount)
			row["delay"] = number(c.Amount)
		}
	} else {
		prev, next := "Reserved", "Ready"
		if c.Action == "missed" {
			prev, next = value(row, "state"), "Missed"
			if prev != "Reserved" && prev != "Ready" {
				fail(w, 409, "Order is already closed.")
				return
			}
			slotKey := key("SLOT#" + value(row, "slotId"))
			slot, err := f.read(ctx, value(slotKey, "pk"))
			if err != nil || slot == nil {
				fail(w, 503, "Could not check pickup time.")
				return
			}
			if time.Now().Unix() < integer(slot, "endsAt")+60*max(0, integer(slot, "delay")) {
				fail(w, 409, "The pickup window has not ended.")
				return
			}
			// A delay racing this decision must not close a still-valid ticket.
			check := &types.ConditionCheck{TableName: &f.table, Key: slotKey, ConditionExpression: aws.String("attribute_not_exists(revision)")}
			if slot["revision"] != nil {
				check.ConditionExpression = aws.String("revision = :v")
				check.ExpressionAttributeValues = item{":v": number(rev(slot))}
			}
			writes = append(writes, types.TransactWriteItem{ConditionCheck: check})
		}
		if c.Action == "collect" {
			prev, next = "Ready", "Collected"
			if !matchesCode(row, c.Code) {
				fail(w, 400, "Pickup code does not match")
				return
			}
		}
		if c.Action == "collect" || c.Action == "missed" {
			writes = append(writes, types.TransactWriteItem{Delete: &types.Delete{TableName: &f.table, Key: key("ACTIVE#" + c.Student + "#frostbite"), ConditionExpression: aws.String("requestId = :id"), ExpressionAttributeValues: item{":id": str(c.Target)}}})
		}
		if value(row, "state") != prev {
			fail(w, 409, "Order must be "+prev)
			return
		}
		row["state"] = str(next)
		detail = prev + " → " + next
	}
	row["revision"] = number(c.Revision + 1)
	update := &types.Put{TableName: &f.table, Item: row, ConditionExpression: &condition, ExpressionAttributeValues: params}
	if !isOrder {
		update.ExpressionAttributeNames = map[string]string{"#left": "remaining"}
	}
	audit["actor"] = str(user)
	audit["action"] = str(c.Action)
	audit["target"] = str(pk)
	audit["change"] = str(detail)
	audit["fingerprint"] = str(fingerprint)
	audit["at"] = number(time.Now().UnixMilli())
	writes = append(writes, types.TransactWriteItem{Put: update}, types.TransactWriteItem{Put: &types.Put{TableName: &f.table, Item: audit, ConditionExpression: aws.String("attribute_not_exists(pk)")}})
	_, e = f.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	changed(ctx, pk, value(audit, "pk"))
	if e != nil {
		if replay() {
			return
		}
		current, err := f.read(ctx, pk)
		if err == nil && (rev(current) != c.Revision || !isOrder && integer(current, "remaining") != c.Remaining) {
			fail(w, 409, "Record changed. Refresh and retry.")
			return
		}
		fail(w, 503, "Could not confirm. Retry this action.")
		return
	}
	if c.Action == "ready" || c.Action == "delay" {
		go f.notify(c)
	}
	respond(w, 200, true)
}

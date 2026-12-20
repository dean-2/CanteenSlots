package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const maxCodeAttempts = 4

var pickupFormat = regexp.MustCompile("^[A-Z2-7]{8}$")
var errPickupConflict = errors.New("invalid or conflicting pickup code records: review event data before startup")

func (s store) pickupClaim(code, booking string) *types.Put {
	return &types.Put{TableName: &s.table, Item: item{"pk": str("PICKUP#" + code), "bookingKey": str(booking)}, ConditionExpression: aws.String("attribute_not_exists(pk)")}
}

// Validate the whole event before backfilling. Older writers must be offline.
// Retain claims for collected orders and never change an issued code.
func (s store) ensurePickupClaims(ctx context.Context, rows []item) error {
	bookings, claims := map[string]string{}, map[string]string{}
	for _, row := range rows {
		pk := value(row, "pk")
		switch {
		case strings.HasPrefix(pk, "BOOKING#"):
			code := value(row, "pickupCode")
			if !pickupFormat.MatchString(code) || bookings[code] != "" && bookings[code] != pk {
				return errPickupConflict
			}
			bookings[code] = pk
		case strings.HasPrefix(pk, "PICKUP#"):
			claims[strings.TrimPrefix(pk, "PICKUP#")] = value(row, "bookingKey")
		}
	}
	for code, pk := range claims {
		if pk == "" || bookings[code] != pk {
			return errPickupConflict
		}
	}
	for code, pk := range bookings {
		if claims[code] == pk {
			continue
		}
		p := s.pickupClaim(code, pk)
		_, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: p.TableName, Item: p.Item, ConditionExpression: p.ConditionExpression})
		var exists *types.ConditionalCheckFailedException
		if errors.As(err, &exists) {
			row, e := s.read(ctx, value(p.Item, "pk"))
			if e != nil {
				return e
			}
			if value(row, "bookingKey") != pk {
				return errPickupConflict
			}
		} else if err != nil {
			return err
		}
	}
	return nil
}

// Only a definitive failure of the fifth write alone permits a fresh code.
func codeCollision(err error) bool {
	var canceled *types.TransactionCanceledException
	if !errors.As(err, &canceled) || len(canceled.CancellationReasons) != 5 {
		return false
	}
	for _, reason := range canceled.CancellationReasons[:4] {
		if aws.ToString(reason.Code) != "None" {
			return false
		}
	}
	return aws.ToString(canceled.CancellationReasons[4].Code) == "ConditionalCheckFailed"
}

// Lookup never changes the order. Collection still rechecks code, revision
// and state in the existing action handler.
func (f *fair) lookupPickup(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if !parse(w, r, &in) {
		return
	}
	code := strings.ToUpper(strings.TrimSpace(in.Code))
	if !pickupFormat.MatchString(code) {
		fail(w, 400, "Enter the 8-character pickup code.")
		return
	}
	claim, err := f.read(ctx, "PICKUP#"+code)
	if err != nil {
		fail(w, 503, "Could not check pickup code.")
		return
	}
	if claim == nil {
		fail(w, 404, "No order matches that code.")
		return
	}
	pk := value(claim, "bookingKey")
	row, err := f.read(ctx, pk)
	student, id := value(row, "owner"), value(row, "requestId")
	if err != nil || !matchesCode(row, code) || roleFor(student) != "student" || pk != "BOOKING#"+student+"#"+id {
		fail(w, 503, "Could not verify this order.")
		return
	}
	switch value(row, "state") {
	case "Missed":
		fail(w, 409, "This pickup was marked missed.")
		return
	case "Collected":
		fail(w, 409, "This order was already collected.")
		return
	case "Ready":
	default:
		fail(w, 409, "Still preparing. Mark the order ready first.")
		return
	}
	name := value(row, "pickupName")
	if name == "" && registeredID.MatchString(student) && f.accounts != nil {
		// Tickets issued before name snapshots have only an opaque student ID.
		pages := dynamodb.NewScanPaginator(f.accounts.db, &dynamodb.ScanInput{
			TableName: &f.accounts.table, ConsistentRead: aws.Bool(true),
			ProjectionExpression: aws.String("displayName"), FilterExpression: aws.String("#user = :student"),
			ExpressionAttributeNames: map[string]string{"#user": "user"}, ExpressionAttributeValues: item{":student": str(student)},
		})
		for pages.HasMorePages() && name == "" {
			page, err := pages.NextPage(ctx)
			if err != nil {
				fail(w, 503, "Could not check student name.")
				return
			}
			if len(page.Items) > 0 {
				name = value(page.Items[0], "displayName")
			}
		}
	}
	if name == "" {
		name = student
	}
	respond(w, 200, map[string]any{"name": name, "item": bookedItem(row).ItemName, "student": student, "id": id, "revision": rev(row)})
}

package booking

import (
	"context"
	"net/http"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"canteenslots/internal/auth"
	"canteenslots/internal/httpapi"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

// Lookup never changes the order. Collection still rechecks code, revision
// and state in the existing action handler.
func (f Store) LookupPickup(ctx context.Context, accounts *storage.Table, w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if !httpapi.Parse(w, r, &in) {
		return
	}
	code := strings.ToUpper(strings.TrimSpace(in.Code))
	if !pickupFormat.MatchString(code) {
		httpapi.Fail(w, 400, "Enter the 8-character pickup code.")
		return
	}
	claim, err := f.Read(ctx, "PICKUP#"+code)
	if err != nil {
		httpapi.Fail(w, 503, "Could not check pickup code.")
		return
	}
	if claim == nil {
		httpapi.Fail(w, 404, "No order matches that code.")
		return
	}
	pk := storage.Value(claim, "bookingKey")
	row, err := f.Read(ctx, pk)
	student, id := storage.Value(row, "owner"), storage.Value(row, "requestId")
	if err != nil || !matchesCode(row, code) || auth.RoleFor(student) != "student" || pk != "BOOKING#"+student+"#"+id {
		httpapi.Fail(w, 503, "Could not verify this order.")
		return
	}
	switch storage.Value(row, "state") {
	case "Missed":
		httpapi.Fail(w, 409, "This pickup was marked missed.")
		return
	case "Collected":
		httpapi.Fail(w, 409, "This order was already collected.")
		return
	case "Ready":
	default:
		httpapi.Fail(w, 409, "Still preparing. Mark the order ready first.")
		return
	}
	name := storage.Value(row, "pickupName")
	if name == "" && auth.RegisteredID.MatchString(student) && accounts != nil {
		// Tickets issued before name snapshots have only an opaque student ID.
		pages := dynamodb.NewScanPaginator(accounts.DB, &dynamodb.ScanInput{
			TableName: &accounts.Name, ConsistentRead: aws.Bool(true),
			ProjectionExpression: aws.String("displayName"), FilterExpression: aws.String("#user = :student"),
			ExpressionAttributeNames: map[string]string{"#user": "user"}, ExpressionAttributeValues: storage.Item{":student": storage.String(student)},
		})
		for pages.HasMorePages() && name == "" {
			page, err := pages.NextPage(ctx)
			if err != nil {
				httpapi.Fail(w, 503, "Could not check student name.")
				return
			}
			if len(page.Items) > 0 {
				name = storage.Value(page.Items[0], "displayName")
			}
		}
	}
	if name == "" {
		name = student
	}
	httpapi.Respond(w, 200, map[string]any{"name": name, "item": inventory.BookedItem(row).ItemName, "student": student, "id": id, "revision": storage.Revision(row)})
}

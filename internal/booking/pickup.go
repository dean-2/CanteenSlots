package booking

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/storage"
)

const MaxCodeAttempts = 4

var pickupFormat = regexp.MustCompile("^[A-Z2-7]{8}$")
var ErrPickupConflict = errors.New("invalid or conflicting pickup code records: review event data before startup")

func (s Store) pickupClaim(code, booking string) *types.Put {
	return &types.Put{TableName: &s.Name, Item: storage.Item{"pk": storage.String("PICKUP#" + code), "bookingKey": storage.String(booking)}, ConditionExpression: aws.String("attribute_not_exists(pk)")}
}

// Validate the whole event before backfilling. Older writers must be offline.
// Retain claims for collected orders and never change an issued code.
func (s Store) ensurePickupClaims(ctx context.Context, rows []storage.Item) error {
	bookings, claims := map[string]string{}, map[string]string{}
	for _, row := range rows {
		pk := storage.Value(row, "pk")
		switch {
		case strings.HasPrefix(pk, "BOOKING#"):
			code := storage.Value(row, "pickupCode")
			if !pickupFormat.MatchString(code) || bookings[code] != "" && bookings[code] != pk {
				return ErrPickupConflict
			}
			bookings[code] = pk
		case strings.HasPrefix(pk, "PICKUP#"):
			claims[strings.TrimPrefix(pk, "PICKUP#")] = storage.Value(row, "bookingKey")
		}
	}
	for code, pk := range claims {
		if pk == "" || bookings[code] != pk {
			return ErrPickupConflict
		}
	}
	for code, pk := range bookings {
		if claims[code] == pk {
			continue
		}
		p := s.pickupClaim(code, pk)
		_, err := s.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: p.TableName, Item: p.Item, ConditionExpression: p.ConditionExpression})
		var exists *types.ConditionalCheckFailedException
		if errors.As(err, &exists) {
			row, e := s.Read(ctx, storage.Value(p.Item, "pk"))
			if e != nil {
				return e
			}
			if storage.Value(row, "bookingKey") != pk {
				return ErrPickupConflict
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

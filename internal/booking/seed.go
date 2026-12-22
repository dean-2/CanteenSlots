package booking

import (
	"context"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

func (s Store) Initialize(ctx context.Context, secondCapacity int64) error {
	if err := s.EnsureTable(ctx); err != nil {
		return err
	}
	return s.Seed(ctx, secondCapacity)
}

func (s Store) Seed(ctx context.Context, secondCapacity int64) error {
	if err := s.seedWindows(ctx, schedule.Calendar.Windows, secondCapacity); err != nil {
		return err
	}
	return s.SeedMenu(ctx)
}

func (s Store) seedWindows(ctx context.Context, ids []string, secondCapacity int64) error {
	name := aws.String(s.Name)
	for i, id := range ids {
		start, err := time.ParseInLocation("20060102-1504", id, time.FixedZone("IST", 19800))
		if err != nil {
			return err
		}
		capacity := secondCapacity
		if !schedule.Calendar.Rolling && i == 0 {
			capacity = 1
		}
		row := storage.Item{"pk": storage.String("SLOT#" + id), "slotId": storage.String(id), "open": &types.AttributeValueMemberBOOL{Value: true}, "startsAt": storage.Number(start.Unix()), "endsAt": storage.Number(start.Add(15 * time.Minute).Unix()), "capacity": storage.Number(capacity), "remaining": storage.Number(capacity)}
		_, err = s.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: name, Item: row, ConditionExpression: aws.String("attribute_not_exists(pk)")})
		var spent *types.ConditionalCheckFailedException
		if err != nil && !errors.As(err, &spent) {
			return err
		}
	}
	return nil
}

func (s Store) SeedMenu(ctx context.Context) error {
	rows, err := s.Scan(ctx)
	if err != nil {
		return err
	}
	if err := s.ensurePickupClaims(ctx, rows); err != nil {
		return err
	}

	return inventory.Seed(ctx, s.Table, rows)
}

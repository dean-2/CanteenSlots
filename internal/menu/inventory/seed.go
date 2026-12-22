package inventory

import (
	"context"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/storage"
)

func Seed(ctx context.Context, s storage.Table, rows []storage.Item) error {
	counts := map[string]int64{}
	for _, row := range rows {
		if strings.HasPrefix(storage.Value(row, "pk"), "BOOKING#") && strings.HasPrefix(storage.Value(row, "slotId"), schedule.ServiceDate()+"-") {
			counts[BookedItem(row).ItemID]++
		}
	}
	// Carry forward the last configured menu, including archived items,
	// with fresh daily stock. Conditional writes preserve existing edits.
	latest := ""
	for _, row := range rows {
		date := storage.Value(row, "serviceDate")
		if strings.HasPrefix(storage.Value(row, "pk"), "MENU#") && date < schedule.ServiceDate() && date > latest {
			latest = date
		}
	}
	if latest != "" {
		for _, row := range rows {
			if !strings.HasPrefix(storage.Value(row, "pk"), "MENU#"+latest+"#") {
				continue
			}
			id := storage.Value(row, "itemId")
			row["pk"] = storage.String(Key(id))
			row["serviceDate"] = storage.String(schedule.ServiceDate())
			row["accepted"] = storage.Number(counts[id])
			if err := insertDish(ctx, s, row); err != nil {
				return err
			}
		}
		return nil
	}
	for id, info := range map[string]Details{
		Noodles:         {"Masala Noodles", "Hot noodles with masala and vegetables", "", 6000, "Veg"},
		"steamed-momos": {"Steamed Momos", "Steamed vegetable dumplings", "", 8000, "Veg"},
		"hot-chocolate": {"Hot Chocolate", "Warm milk and cocoa", "", 5000, "Veg"},
	} {
		d := Dish{ID: id, Version: 1, Details: info, Inventory: &Inventory{Limit: max(20, counts[id]), Accepted: counts[id], Manual: true, Revision: 1}}
		if err := insertDish(ctx, s, d.Row()); err != nil {
			return err
		}
	}
	return nil
}

func insertDish(ctx context.Context, s storage.Table, row storage.Item) error {
	_, err := s.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: &s.Name, Item: row, ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var exists *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &exists) {
		return err
	}
	return nil
}

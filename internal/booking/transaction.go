package booking

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/auth"
	"canteenslots/internal/dashboard"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

// Store applies booking and pickup transactions to one event table.
type Store struct{ storage.Table }

func (s Store) Commit(ctx context.Context, r Request, code string, now int64) error {
	old := types.ReturnValuesOnConditionCheckFailureAllOld
	decrement := &types.Update{
		TableName: &s.Name, Key: storage.Key("SLOT#" + r.SlotID),
		UpdateExpression:         aws.String("SET #left = #left - :one"),
		ConditionExpression:      aws.String("attribute_exists(pk) AND #active = :yes AND startsAt > :now AND #left > :zero"),
		ExpressionAttributeNames: map[string]string{"#left": "remaining", "#active": "open"},
		ExpressionAttributeValues: storage.Item{
			":one": storage.Num("1"), ":zero": storage.Num("0"),
			":yes": &types.AttributeValueMemberBOOL{Value: true}, ":now": storage.Number(now),
		},
		ReturnValuesOnConditionCheckFailure: old,
	}
	insert := &types.Put{
		TableName: &s.Name,
		Item: storage.Item{
			"pk":         storage.String(BookingKey(ctx, r.RequestID)),
			"requestId":  storage.String(r.RequestID),
			"slotId":     storage.String(r.SlotID),
			"pickupCode": storage.String(code),
			"createdAt":  storage.Number(now),
		},
		ConditionExpression:                 aws.String("attribute_not_exists(pk)"),
		ReturnValuesOnConditionCheckFailure: old,
	}
	// Reserve uses this order when classifying typed cancellation reasons.
	writes := []types.TransactWriteItem{{Update: decrement}, {Put: insert}}
	if user := auth.Owner(ctx); user != "" {
		insert.Item["owner"] = storage.String(user)
		if name, _ := ctx.Value(auth.DisplayKey{}).(string); name != "" {
			insert.Item["pickupName"] = storage.String(name)
		}
		insert.Item["state"] = storage.String("Reserved")
		insert.Item["revision"] = storage.Number(0)
		active := storage.Key(ActiveKey(ctx))
		active["requestId"] = storage.String(r.RequestID)
		insert.Item["itemId"] = storage.String(r.ItemID)
		insert.Item["itemVersion"] = storage.Number(r.ItemVersion)
		insert.Item["itemName"] = storage.String(r.selected.Name)
		insert.Item["dietaryLabel"] = storage.String(r.selected.Diet)
		insert.Item["pricePaise"] = storage.Number(r.selected.Price)
		stock := &types.Update{
			TableName: &s.Name, Key: storage.Key(inventory.Key(r.ItemID)),
			UpdateExpression:                    aws.String("SET #used = #used + :one, revision = revision + :one"),
			ConditionExpression:                 aws.String("serviceDate = :date AND manualAvailable = :yes AND archived = :no AND itemVersion = :version AND #used < dailyLimit"),
			ExpressionAttributeNames:            map[string]string{"#used": "accepted"},
			ExpressionAttributeValues:           storage.Item{":one": storage.Number(1), ":date": storage.String(r.SlotID[:8]), ":yes": &types.AttributeValueMemberBOOL{Value: true}, ":no": &types.AttributeValueMemberBOOL{Value: false}, ":version": storage.Number(r.ItemVersion)},
			ReturnValuesOnConditionCheckFailure: old,
		}
		writes = append(writes,
			types.TransactWriteItem{Put: &types.Put{TableName: &s.Name, Item: active, ConditionExpression: aws.String("attribute_not_exists(pk)")}},
			types.TransactWriteItem{Update: stock},
			types.TransactWriteItem{Put: s.pickupClaim(code, BookingKey(ctx, r.RequestID))},
		)
	}
	_, err := s.DB.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{
		TransactItems: writes,
	})
	dashboard.Changed(ctx, BookingKey(ctx, r.RequestID), "SLOT#"+r.SlotID, inventory.Key(r.ItemID))
	return err
}

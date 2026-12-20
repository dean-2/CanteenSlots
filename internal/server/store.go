package server

import (
	"context"
	"errors"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

const (
	localEndpoint = "http://127.0.0.1:18080"
	// Public ExtendDB dev examples. Never read the host's AWS profile.
	devKey    = "AKIAIOSFODNN7EXAMPLE"
	devSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
)

func localConfig() (aws.Config, error) {
	endpoint := os.Getenv("EXTENDDB_ENDPOINT")
	if endpoint != localEndpoint {
		return aws.Config{}, errors.New("EXTENDDB_ENDPOINT must be " + localEndpoint)
	}
	return aws.Config{
		Region:       "us-east-1",
		Credentials:  credentials.NewStaticCredentialsProvider(devKey, devSecret, ""),
		BaseEndpoint: aws.String(endpoint),
		HTTPClient: &http.Client{
			Timeout:       5 * time.Second,
			Transport:     &http.Transport{Proxy: nil},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		RetryMaxAttempts: 1,
	}, nil
}

func newStore() (*dynamodb.Client, error) {
	cfg, err := localConfig()
	if err != nil {
		return nil, err
	}
	return dynamodb.NewFromConfig(cfg), nil
}

type item = map[string]types.AttributeValue

func str(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }
func num(v string) types.AttributeValue { return &types.AttributeValueMemberN{Value: v} }
func key(pk string) item                { return item{"pk": str(pk)} }

const first = "20261227-1230"
const later = "20261227-1245"

var windows = []string{first, later}

type store struct {
	db    *dynamodb.Client
	table string
}

func number(n int64) types.AttributeValue { return num(strconv.FormatInt(n, 10)) }
func value(row item, k string) string {
	if v, ok := row[k].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}
func integer(row item, k string) int64 {
	if v, ok := row[k].(*types.AttributeValueMemberN); ok {
		if n, e := strconv.ParseInt(v.Value, 10, 64); e == nil {
			return n
		}
	}
	return -1
}

func (s store) initialize(ctx context.Context, secondCapacity int64) error {
	if err := s.ensureTable(ctx); err != nil {
		return err
	}
	return s.seed(ctx, secondCapacity)
}

func (s store) ensureTable(ctx context.Context) error {
	name := aws.String(s.table)
	desc := &dynamodb.DescribeTableInput{TableName: name}
	_, err := s.db.DescribeTable(ctx, desc)
	var missing *types.ResourceNotFoundException
	if errors.As(err, &missing) {
		_, err = s.db.CreateTable(ctx, &dynamodb.CreateTableInput{
			TableName: name, BillingMode: types.BillingModePayPerRequest,
			AttributeDefinitions: []types.AttributeDefinition{{AttributeName: aws.String("pk"), AttributeType: types.ScalarAttributeTypeS}},
			KeySchema:            []types.KeySchemaElement{{AttributeName: aws.String("pk"), KeyType: types.KeyTypeHash}},
		})
		var exists *types.ResourceInUseException
		if errors.As(err, &exists) {
			err = nil
		}
	}
	if err != nil {
		return err
	}
	waiter := dynamodb.NewTableExistsWaiter(s.db, func(o *dynamodb.TableExistsWaiterOptions) {
		o.MinDelay = 100 * time.Millisecond
		o.MaxDelay = time.Second
	})
	if err = waiter.Wait(ctx, desc, 15*time.Second); err != nil {
		return err
	}
	return nil
}
func (s store) seed(ctx context.Context, secondCapacity int64) error {
	if err := s.seedWindows(ctx, windows, secondCapacity); err != nil {
		return err
	}
	return s.seedMenu(ctx)
}
func (s store) seedWindows(ctx context.Context, ids []string, secondCapacity int64) error {
	name := aws.String(s.table)
	for i, id := range ids {
		start, err := time.ParseInLocation("20060102-1504", id, time.FixedZone("IST", 19800))
		if err != nil {
			return err
		}
		capacity := secondCapacity
		if !calendar.rolling && i == 0 {
			capacity = 1
		}
		row := item{"pk": str("SLOT#" + id), "slotId": str(id), "open": &types.AttributeValueMemberBOOL{Value: true}, "startsAt": number(start.Unix()), "endsAt": number(start.Add(15 * time.Minute).Unix()), "capacity": number(capacity), "remaining": number(capacity)}
		_, err = s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: name, Item: row, ConditionExpression: aws.String("attribute_not_exists(pk)")})
		var spent *types.ConditionalCheckFailedException
		if err != nil && !errors.As(err, &spent) {
			return err
		}
	}
	return nil
}

func (s store) read(ctx context.Context, pk string) (item, error) {
	out, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{TableName: &s.table, Key: key(pk), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return nil, err
	}
	return out.Item, nil
}

func (s store) commit(ctx context.Context, r request, code string, now int64) error {
	old := types.ReturnValuesOnConditionCheckFailureAllOld
	decrement := &types.Update{
		TableName: &s.table, Key: key("SLOT#" + r.SlotID),
		UpdateExpression:         aws.String("SET #left = #left - :one"),
		ConditionExpression:      aws.String("attribute_exists(pk) AND #active = :yes AND startsAt > :now AND #left > :zero"),
		ExpressionAttributeNames: map[string]string{"#left": "remaining", "#active": "open"},
		ExpressionAttributeValues: item{
			":one": num("1"), ":zero": num("0"),
			":yes": &types.AttributeValueMemberBOOL{Value: true}, ":now": number(now),
		},
		ReturnValuesOnConditionCheckFailure: old,
	}
	insert := &types.Put{
		TableName: &s.table,
		Item: item{
			"pk":         str(bookingKey(ctx, r.RequestID)),
			"requestId":  str(r.RequestID),
			"slotId":     str(r.SlotID),
			"pickupCode": str(code),
			"createdAt":  number(now),
		},
		ConditionExpression:                 aws.String("attribute_not_exists(pk)"),
		ReturnValuesOnConditionCheckFailure: old,
	}
	// reserve uses this order when classifying typed cancellation reasons.
	writes := []types.TransactWriteItem{{Update: decrement}, {Put: insert}}
	if user := owner(ctx); user != "" {
		insert.Item["owner"] = str(user)
		if name, _ := ctx.Value(displayKey{}).(string); name != "" {
			insert.Item["pickupName"] = str(name)
		}
		insert.Item["state"] = str("Reserved")
		insert.Item["revision"] = number(0)
		active := key(activeKey(ctx))
		active["requestId"] = str(r.RequestID)
		insert.Item["itemId"] = str(r.ItemID)
		insert.Item["itemVersion"] = number(r.ItemVersion)
		insert.Item["itemName"] = str(r.selected.Name)
		insert.Item["dietaryLabel"] = str(r.selected.Diet)
		insert.Item["pricePaise"] = number(r.selected.Price)
		stock := &types.Update{
			TableName: &s.table, Key: key(menuKey(r.ItemID)),
			UpdateExpression:                    aws.String("SET #used = #used + :one, revision = revision + :one"),
			ConditionExpression:                 aws.String("serviceDate = :date AND manualAvailable = :yes AND archived = :no AND itemVersion = :version AND #used < dailyLimit"),
			ExpressionAttributeNames:            map[string]string{"#used": "accepted"},
			ExpressionAttributeValues:           item{":one": number(1), ":date": str(r.SlotID[:8]), ":yes": &types.AttributeValueMemberBOOL{Value: true}, ":no": &types.AttributeValueMemberBOOL{Value: false}, ":version": number(r.ItemVersion)},
			ReturnValuesOnConditionCheckFailure: old,
		}
		writes = append(writes,
			types.TransactWriteItem{Put: &types.Put{TableName: &s.table, Item: active, ConditionExpression: aws.String("attribute_not_exists(pk)")}},
			types.TransactWriteItem{Update: stock},
			types.TransactWriteItem{Put: s.pickupClaim(code, bookingKey(ctx, r.RequestID))},
		)
	}
	_, err := s.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{
		TransactItems: writes,
	})
	changed(ctx, bookingKey(ctx, r.RequestID), "SLOT#"+r.SlotID, menuKey(r.ItemID))
	return err
}

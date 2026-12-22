//go:build integration

package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type signedOnly struct{ http.RoundTripper }

func (s signedOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	auth := r.Header.Get("Authorization")
	if r.URL.Scheme+"://"+r.URL.Host != LocalEndpoint || !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential="+devKey+"/") || !strings.Contains(auth, "/us-east-1/dynamodb/aws4_request") || !strings.Contains(auth, "Signature=") {
		return nil, errors.New("expected local SigV4 DynamoDB request")
	}
	return s.RoundTripper.RoundTrip(r)
}

func TestStoreProbe(t *testing.T) {
	cfg, err := LocalConfig()
	if err != nil {
		t.Fatal(err)
	}
	httpClient := cfg.HTTPClient.(*http.Client)
	httpClient.Transport = signedOnly{httpClient.Transport}
	db := dynamodb.NewFromConfig(cfg)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	table := aws.String("CanteenProbe_" + rand.Text())
	_, err = db.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName: table, BillingMode: types.BillingModePayPerRequest,
		AttributeDefinitions: []types.AttributeDefinition{{AttributeName: aws.String("pk"), AttributeType: types.ScalarAttributeTypeS}},
		KeySchema:            []types.KeySchemaElement{{AttributeName: aws.String("pk"), KeyType: types.KeyTypeHash}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if _, err := db.DeleteTable(cleanup, &dynamodb.DeleteTableInput{TableName: table}); err != nil {
			t.Errorf("cleanup %s: %v", *table, err)
		}
	})
	if err := dynamodb.NewTableExistsWaiter(db, func(o *dynamodb.TableExistsWaiterOptions) {
		o.MinDelay = 100 * time.Millisecond
		o.MaxDelay = time.Second
	}).Wait(ctx, &dynamodb.DescribeTableInput{TableName: table}, 15*time.Second); err != nil {
		t.Fatal(err)
	}

	check := func(t *testing.T, pk string, want Item) {
		t.Helper()
		got, err := db.GetItem(ctx, &dynamodb.GetItemInput{TableName: table, Key: Key(pk), ConsistentRead: aws.Bool(true)})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Item, want) {
			t.Fatalf("unexpected strong read for %s: got %#v, want %#v", pk, got.Item, want)
		}
	}
	slot := func(id, remaining string) Item {
		return Item{"pk": String(id), "open": &types.AttributeValueMemberBOOL{Value: true}, "startsAt": Num("2000000000"), "remaining": Num(remaining)}
	}
	for _, row := range []Item{slot("SLOT#full", "0"), slot("SLOT#room", "2")} {
		_, err = db.PutItem(ctx, &dynamodb.PutItemInput{TableName: table, Item: row, ConditionExpression: aws.String("attribute_not_exists(pk)")})
		if err != nil {
			t.Fatal(err)
		}
		check(t, row["pk"].(*types.AttributeValueMemberS).Value, row)
	}
	t.Log("SigV4 PutItem and consistent GetItem matched")
	book := func(id, request, code string) Item {
		return Item{"pk": String(request), "slotId": String(id), "pickupCode": String(code)}
	}
	transact := func(id, request, code string) error {
		_, err := db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
			{Update: &types.Update{TableName: table, Key: Key(id),
				UpdateExpression:                    aws.String("SET #left = #left - :one"),
				ConditionExpression:                 aws.String("attribute_exists(pk) AND #active = :yes AND startsAt > :now AND #left > :zero"),
				ExpressionAttributeNames:            map[string]string{"#left": "remaining", "#active": "open"},
				ExpressionAttributeValues:           Item{":one": Num("1"), ":zero": Num("0"), ":yes": &types.AttributeValueMemberBOOL{Value: true}, ":now": Num("1800000000")},
				ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld}},
			{Put: &types.Put{TableName: table, Item: book(id, request, code), ConditionExpression: aws.String("attribute_not_exists(pk)"), ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld}},
		}})
		return err
	}
	verifyFailure := func(t *testing.T, err error, pos int, old Item) {
		t.Helper()
		var canceled *types.TransactionCanceledException
		if !errors.As(err, &canceled) {
			t.Errorf("expected typed transaction cancellation, got %v", err)
			return
		}
		reasons := canceled.CancellationReasons
		if len(reasons) != 2 {
			t.Errorf("got %d cancellation reasons, need 2; unresolved outcomes require same-key retry", len(reasons))
			return
		}
		codes := [2]string{aws.ToString(reasons[0].Code), aws.ToString(reasons[1].Code)}
		matched := reflect.DeepEqual(reasons[pos].Item, old)
		t.Logf("reasons=%v failed position=%d ALL_OLD matches=%t", codes, pos, matched)
		if codes[pos] != "ConditionalCheckFailed" || codes[1-pos] != "None" {
			t.Error("unverified cancellation positions")
		}
		if !matched {
			t.Error("failed-item image unavailable or inconsistent")
		}
	}
	t.Run("FullSlot", func(t *testing.T) {
		err := transact("SLOT#full", "BOOKING#new", "NEW")
		check(t, "SLOT#full", slot("SLOT#full", "0"))
		check(t, "BOOKING#new", nil)
		t.Log("rollback verified: remaining=0, no booking")
		verifyFailure(t, err, 0, slot("SLOT#full", "0"))
	})
	original := book("SLOT#room", "BOOKING#existing", "FIRST")
	if err := transact("SLOT#room", "BOOKING#existing", "FIRST"); err != nil {
		t.Fatal(err)
	}
	check(t, "SLOT#room", slot("SLOT#room", "1"))
	check(t, "BOOKING#existing", original)
	t.Log("commit verified: remaining 2 -> 1, booking stored")
	t.Run("DuplicateKey", func(t *testing.T) {
		err := transact("SLOT#room", "BOOKING#existing", "SECOND")
		check(t, "SLOT#room", slot("SLOT#room", "1"))
		check(t, "BOOKING#existing", original)
		t.Log("rollback verified: remaining=1, original booking unchanged")
		verifyFailure(t, err, 1, original)
	})
}

package storage

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	LocalEndpoint = "http://127.0.0.1:18080"
	// Public ExtendDB dev examples. Never read the host's AWS profile.
	devKey    = "AKIAIOSFODNN7EXAMPLE"
	devSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
)

func LocalConfig() (aws.Config, error) {
	endpoint := os.Getenv("EXTENDDB_ENDPOINT")
	if endpoint != LocalEndpoint {
		return aws.Config{}, errors.New("EXTENDDB_ENDPOINT must be " + LocalEndpoint)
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

func NewLocalClient() (*dynamodb.Client, error) {
	cfg, err := LocalConfig()
	if err != nil {
		return nil, err
	}
	return dynamodb.NewFromConfig(cfg), nil
}

type Item = map[string]types.AttributeValue

func String(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }
func Num(v string) types.AttributeValue    { return &types.AttributeValueMemberN{Value: v} }
func Key(pk string) Item                   { return Item{"pk": String(pk)} }

type Table struct {
	DB   *dynamodb.Client
	Name string
}

func Number(n int64) types.AttributeValue { return Num(strconv.FormatInt(n, 10)) }
func Value(row Item, k string) string {
	if v, ok := row[k].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func Integer(row Item, k string) int64 {
	if v, ok := row[k].(*types.AttributeValueMemberN); ok {
		if n, e := strconv.ParseInt(v.Value, 10, 64); e == nil {
			return n
		}
	}
	return -1
}

func (s Table) EnsureTable(ctx context.Context) error {
	name := aws.String(s.Name)
	desc := &dynamodb.DescribeTableInput{TableName: name}
	_, err := s.DB.DescribeTable(ctx, desc)
	var missing *types.ResourceNotFoundException
	if errors.As(err, &missing) {
		_, err = s.DB.CreateTable(ctx, &dynamodb.CreateTableInput{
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
	waiter := dynamodb.NewTableExistsWaiter(s.DB, func(o *dynamodb.TableExistsWaiterOptions) {
		o.MinDelay = 100 * time.Millisecond
		o.MaxDelay = time.Second
	})
	if err = waiter.Wait(ctx, desc, 15*time.Second); err != nil {
		return err
	}
	return nil
}

func (s Table) Read(ctx context.Context, pk string) (Item, error) {
	out, err := s.DB.GetItem(ctx, &dynamodb.GetItemInput{TableName: &s.Name, Key: Key(pk), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return nil, err
	}
	return out.Item, nil
}

func Revision(row Item) int64 { return max(0, Integer(row, "revision")) }
func (f Table) Scan(ctx context.Context) ([]Item, error) {
	var rows []Item
	pages := dynamodb.NewScanPaginator(f.DB, &dynamodb.ScanInput{TableName: &f.Name, ConsistentRead: aws.Bool(true), FilterExpression: aws.String("NOT begins_with(pk, :image)"), ExpressionAttributeValues: Item{":image": String("IMAGE#")}})
	for pages.HasMorePages() {
		p, e := pages.NextPage(ctx)
		if e != nil {
			return nil, e
		}
		rows = append(rows, p.Items...)
	}
	return rows, nil
}

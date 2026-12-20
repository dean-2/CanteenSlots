package server

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func managed() bool { return os.Getenv("CANTEEN_STORE") == "aws" }

// Only the executable selects managed DynamoDB. Integration tests always use newStore.
func configuredStore(ctx context.Context) (*dynamodb.Client, error) {
	switch os.Getenv("CANTEEN_STORE") {
	case "", "local":
		return newStore()
	case "aws":
	default:
		return nil, errors.New("CANTEEN_STORE must be local or aws")
	}
	for _, k := range []string{"EXTENDDB_ENDPOINT", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_DYNAMODB", "CANTEEN_REHEARSAL"} {
		if os.Getenv(k) != "" {
			return nil, errors.New("unset " + k + " for managed DynamoDB")
		}
	}
	seen := map[string]bool{}
	for name := range roles {
		k := "CANTEEN_" + strings.ToUpper(name) + "_PASSWORD"
		p := os.Getenv(k)
		if len(p) < 14 || len(p) > 72 || seen[p] {
			return nil, errors.New("set unique 14–72 byte passwords for all three accounts, including " + k)
		}
		seen[p] = true
	}
	region := os.Getenv("AWS_REGION")
	if region == "" {
		return nil, errors.New("set AWS_REGION explicitly")
	}
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(region))
	if err != nil {
		return nil, err
	}
	db := dynamodb.NewFromConfig(cfg)
	if db.Options().BaseEndpoint != nil {
		return nil, errors.New("custom endpoints are disabled for managed DynamoDB")
	}
	return db, nil
}

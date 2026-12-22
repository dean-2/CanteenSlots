package deployment

import (
	"context"
	"errors"
	"os"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"canteenslots/internal/storage"
)

func Managed() bool { return os.Getenv("CANTEEN_STORE") == "aws" }

// Only the executable selects managed DynamoDB. Integration tests always use storage.NewLocalClient.
func ConfiguredStore(ctx context.Context) (*dynamodb.Client, error) {
	switch os.Getenv("CANTEEN_STORE") {
	case "", "local":
		return storage.NewLocalClient()
	case "render":
		return renderStore()
	case "aws":
	default:
		return nil, errors.New("CANTEEN_STORE must be local, render or aws")
	}
	for _, k := range []string{"EXTENDDB_ENDPOINT", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_DYNAMODB", "CANTEEN_REHEARSAL"} {
		if os.Getenv(k) != "" {
			return nil, errors.New("unset " + k + " for managed DynamoDB")
		}
	}
	if !operatorConfigured() {
		return nil, errors.New("set a private operator password")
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

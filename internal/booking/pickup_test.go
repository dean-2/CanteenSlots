package booking

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/storage"
)

func TestPickupCancellation(t *testing.T) {
	e := &types.TransactionCanceledException{}
	for range 4 {
		e.CancellationReasons = append(e.CancellationReasons, types.CancellationReason{Code: aws.String("None")})
	}
	if codeCollision(e) {
		t.Fatal("short cancellation retried")
	}
	e.CancellationReasons = append(e.CancellationReasons, types.CancellationReason{Code: aws.String("ConditionalCheckFailed")})
	if !codeCollision(e) {
		t.Fatal("missed code conflict")
	}
	for i := range 4 {
		e.CancellationReasons[i].Code = aws.String("ConditionalCheckFailed")
		if codeCollision(e) {
			t.Fatal("mixed failure retried")
		}
		e.CancellationReasons[i].Code = aws.String("None")
	}
	e.CancellationReasons[4].Code = nil
	if codeCollision(e) {
		t.Fatal("unknown failure retried")
	}
}

func TestInvalidPickupHistory(t *testing.T) {
	booking := storage.Item{"pk": storage.String("BOOKING#old"), "pickupCode": storage.String("ABCDEFGH")}
	for _, rows := range [][]storage.Item{
		{storage.Key("BOOKING#missing")},
		{booking, {"pk": storage.String("PICKUP#ABCDEFGH"), "bookingKey": storage.String("BOOKING#other")}},
		{{"pk": storage.String("PICKUP#ABCDEFGH"), "bookingKey": storage.String("BOOKING#old")}},
	} {
		if (Store{}).ensurePickupClaims(t.Context(), rows) != ErrPickupConflict {
			t.Fatal("invalid migration accepted")
		}
	}
}

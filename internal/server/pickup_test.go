package server

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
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
	booking := item{"pk": str("BOOKING#old"), "pickupCode": str("ABCDEFGH")}
	for _, rows := range [][]item{
		{key("BOOKING#missing")},
		{booking, {"pk": str("PICKUP#ABCDEFGH"), "bookingKey": str("BOOKING#other")}},
		{{"pk": str("PICKUP#ABCDEFGH"), "bookingKey": str("BOOKING#old")}},
	} {
		if (store{}).ensurePickupClaims(t.Context(), rows) != errPickupConflict {
			t.Fatal("invalid migration accepted")
		}
	}
}

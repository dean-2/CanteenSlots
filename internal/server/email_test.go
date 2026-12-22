package server

import (
	"testing"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking"
	"canteenslots/internal/deployment"
)

func TestNoProductionDemo(t *testing.T) {
	t.Setenv("CANTEEN_PRODUCTION", "1")
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "canteen-snow26")
	if _, err := deployment.ProductionConfig(); err == nil {
		t.Fatal("accepted demo configuration")
	}
	t.Setenv("CANTEEN_CANTEEN_PASSWORD", "operator-test-only")
	f := buildFair(booking.Store{}, &deployment.Config{Send: auth.Resend(nil, "", "")})
	if len(f.passwords) != 1 || f.passwords["canteen"] == nil {
		t.Fatal("unexpected demo accounts")
	}
}

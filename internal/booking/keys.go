package booking

import (
	"context"

	"canteenslots/internal/auth"
)

func BookingKey(c context.Context, id string) string {
	if u := auth.Owner(c); u != "" {
		return "BOOKING#" + u + "#" + id
	}
	return "BOOKING#" + id
}

func ActiveKey(c context.Context) string { return "ACTIVE#" + auth.Owner(c) + "#frostbite" }

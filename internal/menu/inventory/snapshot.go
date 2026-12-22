package inventory

import (
	"canteenslots/internal/storage"
)

type Snapshot struct {
	ItemID, ItemName, DietaryLabel string
	PricePaise, ItemVersion        int64
}

func BookedItem(row storage.Item) Snapshot {
	if storage.Value(row, "itemId") == "" {
		return Snapshot{Noodles, "Masala Noodles", "Veg", 0, 1}
	}
	return Snapshot{storage.Value(row, "itemId"), storage.Value(row, "itemName"), storage.Value(row, "dietaryLabel"), storage.Integer(row, "pricePaise"), storage.Integer(row, "itemVersion")}
}

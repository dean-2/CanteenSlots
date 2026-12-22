package inventory

import (
	"regexp"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/storage"
)

const Noodles = "masala-noodles"

var ID = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,63}$")

func Key(id string) string { return "MENU#" + schedule.ServiceDate() + "#" + id }

type Details struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Image       string `json:"image"`
	Price       int64  `json:"pricePaise"`
	Diet        string `json:"dietaryLabel"`
}

type Inventory struct {
	Limit    int64 `json:"limit"`
	Accepted int64 `json:"accepted"`
	Manual   bool  `json:"manualAvailable"`
	Archived bool  `json:"archived"`
	Revision int64 `json:"revision"`
}

type Dish struct {
	ID      string `json:"itemId"`
	Version int64  `json:"itemVersion"`
	Details
	*Inventory
	Remaining int64 `json:"remaining"`
	Available bool  `json:"available"`
}

func (d Dish) Row() storage.Item {
	return storage.Item{"pk": storage.String(Key(d.ID)), "itemId": storage.String(d.ID), "serviceDate": storage.String(schedule.ServiceDate()), "itemVersion": storage.Number(d.Version),
		"name": storage.String(d.Name), "description": storage.String(d.Description), "image": storage.String(d.Image), "pricePaise": storage.Number(d.Price), "dietaryLabel": storage.String(d.Diet),
		"dailyLimit": storage.Number(d.Limit), "accepted": storage.Number(d.Accepted), "revision": storage.Number(d.Revision),
		"manualAvailable": &types.AttributeValueMemberBOOL{Value: d.Manual}, "archived": &types.AttributeValueMemberBOOL{Value: d.Archived}}
}

func Decode(row storage.Item) (Dish, bool) {
	manual, m := row["manualAvailable"].(*types.AttributeValueMemberBOOL)
	archived, a := row["archived"].(*types.AttributeValueMemberBOOL)
	if !m || !a || storage.Value(row, "serviceDate") != schedule.ServiceDate() {
		return Dish{}, false
	}
	d := Dish{ID: storage.Value(row, "itemId"), Version: storage.Integer(row, "itemVersion"),
		Details:   Details{storage.Value(row, "name"), storage.Value(row, "description"), storage.Value(row, "image"), storage.Integer(row, "pricePaise"), storage.Value(row, "dietaryLabel")},
		Inventory: &Inventory{storage.Integer(row, "dailyLimit"), storage.Integer(row, "accepted"), manual.Value, archived.Value, storage.Integer(row, "revision")}}
	d.Remaining = d.Limit - d.Accepted
	d.Available = d.Manual && !d.Archived && d.Remaining > 0
	return d, ID.MatchString(d.ID) && storage.Value(row, "pk") == Key(d.ID) && d.Version > 0 && d.Accepted >= 0 && d.Remaining >= 0 && d.Revision >= 0 && d.Price >= 0 && d.Name != ""
}

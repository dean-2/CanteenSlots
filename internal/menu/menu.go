package menu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"canteenslots/internal/auth"
	"canteenslots/internal/booking/schedule"
	"canteenslots/internal/dashboard"
	"canteenslots/internal/httpapi"
	"canteenslots/internal/menu/inventory"
	"canteenslots/internal/storage"
)

func List(ctx context.Context, cache *dashboard.Cache, f storage.Table, w http.ResponseWriter) {
	rows, _, err := cache.List(ctx, f, true)
	if err != nil {
		httpapi.Fail(w, 503, "Could not refresh menu")
		return
	}
	items := []inventory.Dish{}
	for _, row := range rows {
		if !strings.HasPrefix(storage.Value(row, "pk"), inventory.Key("")) {
			continue
		}
		d, ok := inventory.Decode(row)
		if !ok {
			httpapi.Fail(w, 503, "Invalid menu data")
			return
		}
		if auth.RoleFor(auth.Owner(ctx)) != "canteen" {
			if d.Archived {
				continue
			}
			d.Inventory = nil
		}
		items = append(items, d)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	httpapi.Respond(w, 200, map[string]any{"serviceDate": schedule.ServiceDate(), "stallId": "frostbite", "items": items})
}

type MenuEdit struct {
	ServiceDate string  `json:"serviceDate,omitempty"`
	ActionID    string  `json:"actionId"`
	Revision    *int64  `json:"revision"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Image       *string `json:"image"`
	Price       *int64  `json:"pricePaise"`
	Diet        *string `json:"dietaryLabel"`
	Limit       *int64  `json:"limit"`
	Manual      *bool   `json:"manualAvailable"`
	Archived    *bool   `json:"archived"`
}

func menuError(w http.ResponseWriter, status int, code string) {
	httpapi.Respond(w, status, map[string]string{"status": code, "error": code})
}

// A single audit namespace prevents UUID reuse across images, menu and queue actions.
type mutation struct {
	id, action, target, fingerprint string
}

func (m mutation) replay(ctx context.Context, f storage.Table, w http.ResponseWriter) bool {
	row, err := f.Read(ctx, "AUDIT#"+auth.Owner(ctx)+"#"+m.id)
	if err != nil {
		menuError(w, 503, "RETRY_SAME_ACTION")
		return true
	}
	if row == nil {
		return false
	}
	if storage.Value(row, "fingerprint") != m.fingerprint {
		menuError(w, 409, "ACTION_ID_CONFLICT")
		return true
	}
	httpapi.Respond(w, 200, json.RawMessage(storage.Value(row, "response")))
	return true
}

func (m mutation) save(ctx context.Context, f storage.Table, w http.ResponseWriter, put *types.Put, change string, response any) {
	body, _ := json.Marshal(response)
	audit := storage.Key("AUDIT#" + auth.Owner(ctx) + "#" + m.id)
	audit["actor"] = storage.String(auth.Owner(ctx))
	audit["action"] = storage.String(m.action)
	audit["target"] = storage.String(m.target)
	audit["change"] = storage.String(change)
	audit["fingerprint"] = storage.String(m.fingerprint)
	audit["at"] = storage.Number(time.Now().UnixMilli())
	audit["response"] = storage.String(string(body))
	_, err := f.DB.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: put}, {Put: &types.Put{TableName: &f.Name, Item: audit, ConditionExpression: aws.String("attribute_not_exists(pk)")}},
	}})
	dashboard.Changed(ctx, m.target, storage.Value(audit, "pk"))
	if err == nil {
		httpapi.Respond(w, 200, response)
		return
	}
	if m.replay(ctx, f, w) {
		return
	}
	var canceled *types.TransactionCanceledException
	if errors.As(err, &canceled) && len(canceled.CancellationReasons) == 2 && aws.ToString(canceled.CancellationReasons[0].Code) == "ConditionalCheckFailed" {
		menuError(w, 409, "STALE_REVISION")
		return
	}
	menuError(w, 503, "RETRY_SAME_ACTION")
}

func Edit(ctx context.Context, f storage.Table, w http.ResponseWriter, r *http.Request, id string) {
	var in MenuEdit
	if !httpapi.Parse(w, r, &in) {
		return
	}
	create := r.Method == "POST"
	if in.Name == nil && in.Description == nil && in.Image == nil && in.Price == nil && in.Diet == nil && in.Limit == nil && in.Manual == nil && in.Archived == nil {
		menuError(w, 400, "INVALID_ITEM")
		return
	}
	if !httpapi.UUID.MatchString(in.ActionID) || (!create && (!inventory.ID.MatchString(id) || in.Revision == nil)) ||
		create && (in.Revision != nil || in.Name == nil || in.Price == nil || in.Diet == nil || in.Limit == nil) {
		menuError(w, 400, "INVALID_ITEM")
		return
	}
	action := "menu.edit"
	if create {
		id = in.ActionID
		action = "menu.create"
	}
	payload, _ := json.Marshal(in)
	m := mutation{in.ActionID, action, inventory.Key(id), action + "/" + id + "/" + string(payload)}
	if m.replay(ctx, f, w) {
		return
	}
	if (schedule.Calendar.Rolling || in.ServiceDate != "") && in.ServiceDate != schedule.ServiceDate() {
		menuError(w, 409, "SERVICE_DATE_CHANGED")
		return
	}
	d := inventory.Dish{ID: id, Inventory: &inventory.Inventory{Manual: true}}
	put := &types.Put{TableName: &f.Name, ConditionExpression: aws.String("attribute_not_exists(pk)")}
	if !create {
		row, err := f.Read(ctx, m.target)
		if err != nil {
			menuError(w, 503, "RETRY_SAME_ACTION")
			return
		}
		if row == nil {
			menuError(w, 404, "ITEM_NOT_FOUND")
			return
		}
		var ok bool
		d, ok = inventory.Decode(row)
		if !ok {
			menuError(w, 503, "INVALID_MENU_DATA")
			return
		}
		if d.Revision != *in.Revision {
			if !m.replay(ctx, f, w) {
				menuError(w, 409, "STALE_REVISION")
			}
			return
		}
		put.ConditionExpression = aws.String("revision = :rev")
		put.ExpressionAttributeValues = storage.Item{":rev": storage.Number(d.Revision)}
	}
	before, _ := json.Marshal(d)
	previous := d.Details
	if in.Name != nil {
		d.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		d.Description = strings.TrimSpace(*in.Description)
	}
	if in.Diet != nil {
		d.Diet = strings.TrimSpace(*in.Diet)
	}
	if in.Price != nil {
		d.Price = *in.Price
	}
	if in.Limit != nil {
		d.Limit = *in.Limit
	}
	if in.Manual != nil {
		d.Manual = *in.Manual
	}
	if in.Archived != nil {
		d.Archived = *in.Archived
	}
	if in.Image != nil {
		d.Image = *in.Image
	}
	if d.Name == "" || len(d.Name) > 120 || len(d.Description) > 600 || d.Diet == "" || len(d.Diet) > 60 || d.Price < 0 || d.Price > 10000000 || d.Limit < 0 || d.Limit > 1000000 {
		menuError(w, 400, "INVALID_ITEM")
		return
	}
	if d.Limit < d.Accepted {
		menuError(w, 409, "LIMIT_BELOW_ACCEPTED")
		return
	}
	if d.Image != "" && in.Image != nil {
		if !ImagePath.MatchString(d.Image) {
			menuError(w, 400, "INVALID_IMAGE")
			return
		}
		row, err := f.Read(ctx, "IMAGE#"+d.Image)
		if err != nil {
			menuError(w, 503, "RETRY_SAME_ACTION")
			return
		}
		if row == nil {
			menuError(w, 400, "INVALID_IMAGE")
			return
		}
	}
	if d.Details != previous {
		d.Version++
	}
	d.Revision++
	put.Item = d.Row()
	d, _ = inventory.Decode(put.Item)
	after, _ := json.Marshal(d)
	if create {
		before = []byte("null")
	}
	m.save(ctx, f, w, put, fmt.Sprintf("%s -> %s", before, after), d)
}
